// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

// Package pftest is a stand-in for pfctl. Tests run it as a real process, so that killed parents,
// inherited descriptors and time limits behave as they do with the real one. It copies the traits of
// the real pfctl that the helper has to cope with, see the comments. Only tests import it.
package pftest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const anchor = "com.apple/900.pforte"

// State is everything the fake kernel knows.
type State struct {
	Enabled   bool
	Tokens    []uint64
	NextToken uint64
	Main      string              // the main ruleset
	Rules     string              // of the anchor, as pfctl prints them
	Tables    map[string][]string // of the anchor
	Others    map[string]string   // rules of other anchors by name
}

// Call is one started pfctl.
type Call struct {
	Op    string
	Args  []string
	Stdin string
}

// Machine is a directory with the state, the log and the planned faults.
type Machine struct{ Dir string }

func (m Machine) path(name string) string { return filepath.Join(m.Dir, name) }

// New prepares a Mac with an enabled or disabled pf and Apple's anchor point.
func New(dir string) (Machine, error) {
	m := Machine{dir}
	return m, m.Save(State{NextToken: 7001, Tables: map[string][]string{},
		Main: "scrub-anchor \"com.apple/*\" all fragment reassemble\nanchor \"com.apple/*\" all\n"})
}

func (m Machine) Load() (State, error) {
	var s State
	data, err := os.ReadFile(m.path("state.json"))
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(data, &s)
}

func (m Machine) Save(s State) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	temp := fmt.Sprintf("%s.%d", m.path("state.json"), os.Getpid())
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, m.path("state.json"))
}

// Plan sets what the next calls of an operation do, one word per call: ok, fail (without an effect),
// hang (without an effect, until killed), slow (half a second, then as usual), lost (works, but
// reports a failure), void (does nothing and reports success), held (see Hold). After the last word
// everything is ok.
func (m Machine) Plan(op string, words ...string) error {
	dir, err := os.OpenRoot(m.Dir)
	if err != nil {
		return err
	}
	return errors.Join(dir.WriteFile("plan-"+op, []byte(strings.Join(words, " ")), 0o600), dir.Close())
}

// Hold makes the next call of an operation wait until release, and then work as usual.
func (m Machine) Hold(op string) (release func() error, err error) {
	if err := os.WriteFile(m.path("hold"), nil, 0o600); err != nil {
		return nil, err
	}
	return func() error { return os.Remove(m.path("hold")) }, m.Plan(op, "held")
}

func (m Machine) next(op string) string {
	data, err := os.ReadFile(m.path("plan-" + op))
	words := strings.Fields(string(data))
	if err != nil || len(words) == 0 {
		return "ok"
	}
	_ = m.Plan(op, words[1:]...)
	return words[0]
}

// Calls returns the log.
func (m Machine) Calls() ([]Call, error) {
	file, err := os.Open(m.path("log"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var calls []Call
	for decoder := json.NewDecoder(file); ; {
		var call Call
		if err := decoder.Decode(&call); errors.Is(err, io.EOF) {
			return calls, nil
		} else if err != nil {
			return nil, err
		}
		calls = append(calls, call)
	}
}

// errPrinted means that the message of the real pfctl is already on stderr.
var errPrinted = errors.New("already printed")

type request struct {
	anchor, show, flush, table, tableCommand, release string
	kill                                              []string
	parseOnly, enable, load, verbose                  bool
}

func parse(args []string) (request, error) {
	var r request
	for i := 0; i < len(args); i++ {
		option := args[i]
		switch option {
		case "-n":
			r.parseOnly = true
			continue
		case "-E":
			r.enable = true
			continue
		case "-v":
			r.verbose = true
			continue
		}
		if i++; i == len(args) {
			return r, errors.New("missing value")
		}
		switch value := args[i]; option {
		case "-a":
			r.anchor = value
		case "-s":
			r.show = value
		case "-F":
			r.flush = value
		case "-t":
			r.table = value
		case "-T":
			r.tableCommand = value
		case "-X":
			r.release = value
		case "-k":
			r.kill = append(r.kill, value)
		case "-f":
			r.load = true
		case "-o":
		default:
			return r, fmt.Errorf("unknown option %s", option)
		}
	}
	return r, nil
}

func (r request) op() string {
	switch {
	case r.parseOnly:
		return "check"
	case r.tableCommand != "":
		return r.tableCommand
	case r.load:
		return "load"
	case r.flush != "":
		return "flush"
	case r.enable:
		return "enable"
	case r.release != "":
		return "release"
	case r.kill != nil:
		return "kill"
	case r.show == "rules" && r.anchor == "":
		return "main"
	default:
		return r.show
	}
}

// Main is the fake program. It returns the exit code.
func Main(dir string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	m := Machine{dir}
	fail := func(text string) int { _, _ = fmt.Fprintln(stderr, "pfctl: "+text); return 1 }
	r, err := parse(args)
	if err != nil {
		return fail(err.Error())
	}
	input, err := io.ReadAll(stdin)
	if err != nil {
		return fail(err.Error())
	}
	// apply and its watchdog ignore SIGPIPE, and a real pfctl inherits that: it goes on when they are
	// gone. The Go runtime does not inherit it and would end this program at the next write to stderr.
	signal.Ignore(syscall.SIGPIPE)
	_, _ = fmt.Fprintln(stderr, "No ALTQ support in kernel\nALTQ related functions disabled")
	word := m.next(r.op())
	// Last, so that a test that sees the call knows that its plan is in effect.
	if err := m.log(Call{r.op(), args, string(input)}); err != nil {
		return fail(err.Error())
	}
	switch word {
	case "fail":
		return fail("planned failure")
	case "void":
		return 0
	case "hang":
		time.Sleep(time.Hour)
	case "slow":
		time.Sleep(500 * time.Millisecond)
	case "held": // the file is also gone when the test is over
		for _, err := os.Stat(m.path("hold")); err == nil; _, err = os.Stat(m.path("hold")) {
			time.Sleep(5 * time.Millisecond)
		}
	}
	unlock, err := m.lock()
	if err != nil {
		return fail(err.Error())
	}
	defer unlock()
	s, err := m.Load()
	if err != nil {
		return fail(err.Error())
	}
	err = s.run(r, string(input), stdout, stderr)
	if errors.Is(err, errPrinted) {
		return 1
	}
	if err == nil && !r.parseOnly && r.show == "" {
		err = m.Save(s)
	}
	if err != nil {
		return fail(err.Error())
	}
	if word == "lost" {
		return fail("planned failure after the work was done")
	}
	return 0
}

func (m Machine) lock() (func(), error) {
	file, err := os.OpenFile(m.path("kernel"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	return func() { _ = file.Close() }, syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
}

func (m Machine) log(call Call) error {
	line, err := json.Marshal(call)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(m.path("log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(line, '\n'))
	return errors.Join(err, file.Close())
}

// exists: the kernel drops an anchor without rules and tables.
func (s *State) exists() bool { return s.Rules != "" || len(s.Tables) > 0 }

func (s *State) run(r request, input string, stdout, stderr io.Writer) error {
	switch r.op() {
	case "check", "load":
		_, _ = fmt.Fprintln(stderr, "pfctl: Use of -f option, could result in flushing of rules\n"+
			"present in the main ruleset added by the system at startup.\nSee /etc/pf.conf for further details.")
		rules, tables, err := parseRules(input)
		if err == nil && r.op() == "load" {
			s.Rules, s.Tables = rules, tables
		}
		return err
	case "flush":
		if r.flush == "rules" {
			s.Rules = ""
			return nil
		}
		if !s.exists() {
			_, _ = fmt.Fprintln(stderr, "pfctl: Anchor or Ruleset does not exist.")
			return errPrinted
		}
		s.Tables = map[string][]string{}
		return nil
	case "replace":
		if _, ok := s.Tables[r.table]; !ok {
			_, _ = fmt.Fprintln(stderr, "pfctl: Table does not exist.")
			return errPrinted
		}
		s.Tables[r.table] = strings.Fields(input)
		return nil
	case "enable":
		s.Enabled = true
		s.Tokens = append(s.Tokens, s.NextToken)
		_, _ = fmt.Fprintf(stderr, "pf enabled\nToken : %d\n", s.NextToken)
		s.NextToken++
		return nil
	case "release":
		token, err := strconv.ParseUint(r.release, 10, 64)
		if err != nil || !s.Enabled || !slices.Contains(s.Tokens, token) {
			return errors.New("pf: token invalid")
		}
		s.Tokens = slices.DeleteFunc(s.Tokens, func(t uint64) bool { return t == token })
		s.Enabled = len(s.Tokens) > 0
		return nil
	case "kill":
		_, _ = fmt.Fprintln(stderr, "killed 1 states from 1 sources and 1 destinations")
		return nil
	}
	return s.show(r, stdout, stderr)
}

func (s *State) show(r request, stdout, stderr io.Writer) error {
	out := func(format string, args ...any) { _, _ = fmt.Fprintf(stdout, format, args...) }
	switch r.op() {
	case "main":
		out("%s", s.Main)
	case "rules":
		rules, ok := s.Others[r.anchor]
		if r.anchor == anchor {
			rules, ok = s.Rules, s.exists()
		}
		if !ok { // the real one exits with 0 here
			_, _ = fmt.Fprintln(stderr, "pfctl: DIOCGETRULES: Invalid argument")
		}
		out("%s", rules)
	case "Tables":
		for _, name := range slices.Sorted(maps.Keys(s.Tables)) {
			out("%s\n", name)
		}
	case "show":
		for _, entry := range s.Tables[r.table] {
			out("   %s\n", entry)
		}
	case "Anchors":
		names := slices.Collect(maps.Keys(s.Others))
		if s.exists() {
			names = append(names, anchor)
		}
		slices.Sort(names)
		for _, name := range names {
			out("  %s\n", name)
		}
	case "info":
		state := "Disabled"
		if s.Enabled {
			state = "Enabled"
		}
		out("Status: %s for 0 days 00:01:02           Debug: Urgent\n\nState Table\n", state)
	case "References":
		if len(s.Tokens) == 0 {
			out("No pf_enabled references\n")
			break
		}
		out("TOKENS:\n%-8s %-28s %-24s %s\n", "PID", "Process Name", "TOKEN", "TIMESTAMP")
		for _, token := range s.Tokens {
			out("%-8d %-28s %-24d 0 days 00:00:10\n", 1, "pfctl", token)
		}
	case "labels":
		for line := range strings.Lines(s.Rules) {
			if _, after, ok := strings.Cut(line, `label "`); ok {
				out("%s 10 3 300 1 100 2 200\n", strings.TrimRight(after, "\"\n"))
			}
		}
	default:
		return fmt.Errorf("unknown request %s", r.op())
	}
	return nil
}

// parseRules prints the rules the way pfctl does and drops tables that no rule uses.
func parseRules(input string) (string, map[string][]string, error) {
	var rules strings.Builder
	tables := map[string][]string{}
	number := 0
	for line := range strings.Lines(input) {
		number++
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#':
		case strings.HasPrefix(line, "table <"):
			name, rest, _ := strings.Cut(strings.TrimPrefix(line, "table <"), ">")
			tables[name] = strings.Fields(strings.Trim(rest, " {}"))
		case strings.HasPrefix(line, "block ") || strings.HasPrefix(line, "pass "):
			if !strings.HasPrefix(line, "block drop") {
				line = strings.Replace(line, "block ", "block drop ", 1)
			}
			line = strings.Replace(line, "proto icmp6 ", "proto ipv6-icmp ", 1)
			rules.WriteString(line + "\n")
		default:
			return "", nil, fmt.Errorf("stdin:%d: syntax error", number)
		}
	}
	maps.DeleteFunc(tables, func(name string, _ []string) bool {
		return !strings.Contains(rules.String(), "<"+name+">")
	})
	return rules.String(), tables, nil
}
