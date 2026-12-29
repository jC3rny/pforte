// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/rules"
	"github.com/jC3rny/pforte/internal/ui/privileged"
	"github.com/jC3rny/pforte/internal/ui/text"
)

const (
	oneRule = `{"version": 1, "rules": [
		{"id": "web", "direction": "out", "action": "block", "protocol": "tcp", "remote": ["web.example.com"], "ports": ["443"]}]}`
	threeRules = `{"version": 1, "rules": [
		{"id": "web", "direction": "out", "action": "block", "protocol": "tcp", "remote": ["web.example.com"], "ports": ["443", "80"]},
		{"id": "ssh", "direction": "in", "action": "pass", "protocol": "tcp", "remote": ["192.0.2.0/24"], "ports": ["22"], "interface": "en0"},
		{"id": "ping", "direction": "in", "action": "block", "state": "disabled", "protocol": "icmp", "note": "日本 Černý"}]}`
)

// user drives a Model as Bubble Tea would, on real files in a directory of the test and with a script in
// place of sudo. After every step it checks that the frame fills the window exactly and holds no control
// character.
type user struct {
	*testing.T
	dir    string
	m      *Model
	runs   int    // how often the terminal was handed over
	typed  string // what the user types while it is
	shown  string // what was printed meanwhile
	quit   bool
	width  int
	height int

	msgs    chan tea.Msg
	pending int           // commands that have not answered yet
	clock   time.Duration // how far the user has moved the clock
	ticks   []func() tea.Msg
}

// newUser starts the UI. An empty draft or confirmed means that the file is missing.
func newUser(t *testing.T, draft, confirmed string) *user {
	t.Helper()
	t.Parallel()
	u := &user{T: t, dir: t.TempDir(), typed: "\n", msgs: make(chan tea.Msg, 100)}
	for name, content := range map[string]string{"draft/rules.json": draft, "confirmed.json": confirmed} {
		if content != "" {
			u.write(name, content)
		}
	}
	u.restart()
	// Nobody may write into the directory any more when it is removed.
	t.Cleanup(func() {
		if u.m.apply.running() {
			u.m.apply.undo()
		}
		for u.pending > 0 && !t.Failed() {
			u.next(patience)
		}
	})
	return u
}

// restart starts the UI again on the same files.
func (u *user) restart() {
	u.program("sudo", fakeSudo)
	u.m = New(Options{
		Draft:     u.path("draft/rules.json"),
		Confirmed: u.path("confirmed.json"),
		Runner:    privileged.Runner{Sudo: u.path("sudo"), Helper: u.path("pfortectl")},
	})
	start := time.Now() // only the user moves the clock, or a slow machine loses seconds of the countdown
	u.m.now = func() time.Time { return start.Add(u.clock) }
	u.m.tick = func(_ time.Duration, then func(time.Time) tea.Msg) tea.Cmd {
		u.ticks = append(u.ticks, func() tea.Msg { return then(time.Time{}) })
		return nil
	}
	u.m.exec = func(c tea.ExecCommand, done tea.ExecCallback) tea.Cmd {
		return func() tea.Msg {
			u.runs++
			var out strings.Builder
			c.SetStdin(strings.NewReader(u.typed))
			c.SetStdout(&out)
			c.SetStderr(io.Discard)
			err := c.Run()
			u.shown = out.String()
			return done(err)
		}
	}
	u.resize(minWidth, minHeight)
}

// fakeSudo writes down its calls. The files "refuses" and "forgets" beside it make it say no and not
// remember a password, "remembered" says that it needs none.
const fakeSudo = `cd "$(dirname "$0")" || exit 9
echo "$*" >>calls
quiet=no
if [ "$1" = -n ]; then quiet=yes; shift; fi
if [ $quiet = yes ] && [ ! -e remembered ]; then echo "sudo: a password is required" >&2; exit 1; fi
if [ -e refuses ]; then printf 'sudo: 3 incorrect password attempts\033[2J\n' >&2; exit 1; fi
if [ "$1" = -v ]; then [ -e forgets ] || : >remembered; exit 0; fi
exec "$@"
`

// program writes a script that can be started.
func (u *user) program(name, script string) {
	u.Helper()
	// No fork while the file is open for writing: a child would hold it open too, and then it cannot be
	// started ("text file busy").
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	u.write(name, "#!/bin/sh\n"+script)
	if err := os.Chmod(u.path(name), 0o700); err != nil { //nolint:gosec // it has to be executable
		u.Fatal(err)
	}
}

func (u *user) path(name string) string { return filepath.Join(u.dir, name) }

func (u *user) write(name, content string) {
	u.Helper()
	if err := os.MkdirAll(filepath.Dir(u.path(name)), 0o700); err != nil {
		u.Fatal(err)
	}
	if err := os.WriteFile(u.path(name), []byte(content), 0o600); err != nil {
		u.Fatal(err)
	}
}

func (u *user) read(name string) string {
	u.Helper()
	data, err := os.ReadFile(u.path(name))
	if err != nil {
		u.Fatal(err)
	}
	return string(data)
}

// helper installs a pfortectl that knows --json. script gets the arguments of apply and status.
func (u *user) helper(script string) {
	u.Helper()
	u.program("pfortectl", `case "$1" in
version) exit 0 ;;
help) echo "  pfortectl apply <draft> [--sha256 <hex>] [--json]"; echo "`+fieldsLine()+`"; exit 0 ;;
esac
printf '%s\n' "$@" >'`+u.path("args")+`'
`+script+"\n")
}

// fieldsLine is what the help of a pfortectl of the same version says about its rules.
func fieldsLine() string {
	line := report.FieldsPrefix
	for _, f := range rules.RuleFields() {
		line += " " + string(f)
	}
	return line
}

func (u *user) calls() string {
	data, _ := os.ReadFile(u.path("calls"))
	return string(data)
}

// send passes a message on and starts the command that follows from it.
func (u *user) send(msg tea.Msg) {
	u.Helper()
	switch msg := msg.(type) {
	case nil:
	case tea.QuitMsg:
		u.quit = true
	case tea.BatchMsg:
		for _, cmd := range msg {
			u.start(cmd)
		}
	default:
		_, cmd := u.m.Update(msg)
		u.start(cmd)
	}
	u.check()
}

func (u *user) start(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	u.pending++
	go func() { u.msgs <- cmd() }()
}

// settle waits for the commands, but not for a pfortectl that waits for the user.
func (u *user) settle() {
	u.Helper()
	for u.pending > 0 && !u.m.apply.running() {
		u.next(patience)
	}
}

const patience = 20 * time.Second

func (u *user) next(wait time.Duration) {
	u.Helper()
	select {
	case msg := <-u.msgs:
		u.pending--
		u.send(msg)
	case <-time.After(wait):
	}
}

// pass moves the clock and lets the ticks happen that wait for it.
func (u *user) pass(d time.Duration) {
	u.Helper()
	u.clock += d
	ticks := u.ticks
	u.ticks = nil
	for _, tick := range ticks {
		u.send(tick())
	}
}

func (u *user) resize(width, height int) {
	u.Helper()
	u.width, u.height = width, height
	u.send(tea.WindowSizeMsg{Width: width, Height: height})
}

var keys = map[string]tea.KeyPressMsg{
	"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "tab": {Code: tea.KeyTab},
	"shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift}, "space": {Code: tea.KeySpace, Text: " "},
	"up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown}, "left": {Code: tea.KeyLeft}, "right": {Code: tea.KeyRight},
	"home": {Code: tea.KeyHome}, "end": {Code: tea.KeyEnd}, "pgup": {Code: tea.KeyPgUp}, "pgdown": {Code: tea.KeyPgDown},
	"backspace": {Code: tea.KeyBackspace}, "delete": {Code: tea.KeyDelete},
	"ctrl+c": {Code: 'c', Mod: tea.ModCtrl}, "ctrl+u": {Code: 'u', Mod: tea.ModCtrl}, "ctrl+s": {Code: 's', Mod: tea.ModCtrl},
	"ctrl+d": {Code: 'd', Mod: tea.ModCtrl},
}

// press presses keys by name and waits for what they start. Anything that is not a name is typed
// character by character.
func (u *user) press(names ...string) {
	u.Helper()
	for _, name := range names {
		if key, ok := keys[name]; ok {
			u.send(key)
		} else {
			for _, r := range name {
				u.send(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		}
		u.settle()
	}
}

func (u *user) screen() string { return u.m.View().Content }

// painted is text with a background.
var painted = regexp.MustCompile("\x1b\\[[0-9;]*48;2;[0-9]+;[0-9]+;[0-9]+m[^\x1b]*\x1b\\[0m")

func (u *user) check() {
	u.Helper()
	frame := strings.Split(u.screen(), "\n")
	if big := u.width >= minWidth && u.height >= minHeight; big && len(frame) != u.height || len(frame) > max(u.height, 1) {
		u.Errorf("%d lines in a window of %d", len(frame), u.height)
	}
	for _, l := range frame {
		if left := painted.ReplaceAllString(l, ""); u.m.options.Palette == Colours && left != "" {
			u.Errorf("the terminal shows through at %q in %q", left, l)
		}
		l = withoutStyle(l)
		if l != text.Clean(l) {
			u.Errorf("not clean: %q", l)
		}
		if text.Width(l) != u.width && u.height > 0 {
			u.Errorf("%d cells in a window of %d: %q", text.Width(l), u.width, l)
		}
	}
}

// withoutStyle removes only the sequences that render adds.
func withoutStyle(s string) string {
	s = strings.ReplaceAll(s, "\x1b[0m", "")
	for _, codes := range []map[style]string{looks(stockColours), withoutColours} {
		for _, c := range codes {
			s = strings.ReplaceAll(s, "\x1b["+c+"m", "")
		}
	}
	return s
}

// flat is what a reader sees: wrapped text is one text, and borders are no part of it.
func flat(screen string) string {
	return strings.Join(strings.FieldsFunc(screen, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("│─┌┐└┘", r)
	}), " ")
}

// front is the text in the window that has the keys, without the table beside it.
func (u *user) front() string {
	w := u.m.top()
	if w == nil || !u.m.fits() {
		return ""
	}
	p := u.m.place(w)
	var out []string
	for i, l := range strings.Split(withoutStyle(u.screen()), "\n") {
		if i >= p.y && i < p.y+p.shown+len(p.foot)+2 {
			out = append(out, text.Slice(l, p.x, p.x+p.width))
		}
	}
	return flat(strings.Join(out, "\n"))
}

func (u *user) sees(wanted ...string) {
	u.Helper()
	for _, w := range wanted {
		shown := func() bool {
			return strings.Contains(flat(withoutStyle(u.screen())), w) || strings.Contains(u.front(), w)
		}
		for end := time.Now().Add(patience); !shown(); {
			if u.pending == 0 || time.Now().After(end) {
				u.Fatalf("%q is not on the screen:\n%s", w, withoutStyle(u.screen()))
			}
			u.next(100 * time.Millisecond)
		}
	}
}

func (u *user) seesNot(unwanted ...string) {
	u.Helper()
	for _, w := range unwanted {
		if strings.Contains(flat(withoutStyle(u.screen())), w) {
			u.Errorf("%q is on the screen:\n%s", w, withoutStyle(u.screen()))
		}
	}
}

func (u *user) seesNoWindow() {
	u.Helper()
	if w := u.m.top(); w != nil {
		u.Errorf("the window %s is open:\n%s", w.title, withoutStyle(u.screen()))
	}
}

// titles are the rules in the draft file, with a minus before a disabled one.
func (u *user) titles() string {
	u.Helper()
	set, err := New(u.m.options).draft.Load()
	if err != nil {
		u.Fatal(err)
	}
	var titles []string
	for _, r := range set.Rules {
		title := r.Title()
		if r.State != 0 {
			title = "-" + title
		}
		titles = append(titles, title)
	}
	return strings.Join(titles, " ")
}

func (u *user) wantRules(want string) {
	u.Helper()
	if got := u.titles(); got != want {
		u.Fatalf("the draft has %q, want %q", got, want)
	}
}
