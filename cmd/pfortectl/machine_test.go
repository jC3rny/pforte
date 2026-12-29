// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/helper/host"
	"github.com/jC3rny/pforte/internal/helper/launchd"
	"github.com/jC3rny/pforte/internal/pf"
	"github.com/jC3rny/pforte/internal/pf/pftest"
	"github.com/jC3rny/pforte/internal/ui"
	"github.com/jC3rny/pforte/internal/ui/privileged"
)

// The tests start this test program again as the helper, as pfctl, as launchctl and as the UI. All are
// real processes with real descriptors and signals; only the paths and the kernel are not real.
const (
	asHelper    = "test-as-helper"
	asPfctl     = "test-as-pfctl"
	asLaunchctl = "test-as-launchctl"
	asUI        = "test-as-ui"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 {
		dir, args := os.Args[2], os.Args[3:]
		switch os.Args[1] {
		case asHelper:
			os.Exit(dispatch(context.Background(), testHost(dir), args, streams{os.Stdin, os.Stdout, os.Stderr}))
		case asPfctl:
			os.Exit(pftest.Main(dir, args, os.Stdin, os.Stdout, os.Stderr))
		case asLaunchctl:
			os.Exit(launchctl(dir, args))
		case asUI:
			os.Exit(runUI(dir))
		}
	}
	os.Exit(m.Run())
}

// runUI is cmd/pforte with the paths of a test machine.
func runUI(root string) int {
	model := ui.New(ui.Options{
		Draft:     filepath.Join(root, "draft.json"),
		Confirmed: filepath.Join(root, "etc/pforte/rules.json"),
		Runner:    privileged.Runner{Sudo: filepath.Join(root, "sudo"), Helper: filepath.Join(root, "pfortectl")},
	})
	_, err := tea.NewProgram(model).Run()
	fmt.Print(model.Farewell())
	if err != nil {
		return 1
	}
	return 0
}

// settings of a test host. They are read from a file by the test program only.
type settings struct {
	Countdown time.Duration
	Grace     time.Duration
	Timeout   time.Duration // of one pfctl
	User      int
	Owner     uint32
	Caller    []uint32
	BootID    string
	Hosts     map[string][]netip.Addr
}

func (s settings) LookupNetIP(_ context.Context, _, name string) ([]netip.Addr, error) {
	if addrs, ok := s.Hosts[name]; ok {
		return addrs, nil
	}
	return nil, errors.New("no such host\x1b[31m")
}

func testHost(root string) *host.Host {
	var s settings
	dir, err := os.OpenRoot(root)
	if err != nil {
		panic(err)
	}
	data, err := dir.ReadFile("settings.json")
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil {
		panic(err)
	}
	return &host.Host{
		Paths: host.Paths{
			Top:     root,
			Config:  filepath.Join(root, "etc/pforte"),
			Runtime: filepath.Join(root, "run/pforte"),
			Helper:  filepath.Join(root, "usr/local/libexec/pfortectl"),
			Plist:   filepath.Join(root, "LaunchDaemons/pforte.plist"),
			Log:     filepath.Join(root, "pforte.log"),
		},
		Timing: host.Timing{Countdown: s.Countdown, Tick: 20 * time.Millisecond, Grace: s.Grace,
			RestorePause: 20 * time.Millisecond, BootWait: 100 * time.Millisecond},
		User: s.User, Owner: s.Owner, Caller: s.Caller, BootID: s.BootID,
		Self:      []string{os.Args[0], asHelper, root},
		PF:        pf.New(filepath.Join(root, "pfctl"), s.Timeout),
		Launchctl: launchd.New(filepath.Join(root, "launchctl"), 10*time.Second),
		Resolver:  s,
		Now:       time.Now,
	}
}

// machine is one test Mac below a temporary directory. The user of the test stands for root. Tests
// that need files of someone else change their owner, so all of them pass only as root (make test).
type machine struct {
	t    *testing.T
	root string
	host *host.Host
	settings
	pf pftest.Machine
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	t.Parallel()
	m := &machine{t: t, root: t.TempDir(), settings: settings{
		Countdown: 30 * time.Second, Grace: 30 * time.Second, Timeout: 10 * time.Second, BootID: "boot-1",
		User:  os.Getuid(),
		Hosts: map[string][]netip.Addr{"a.example.com": {netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")}},
	}}
	program, err := os.Executable()
	m.must(err)
	info, err := os.Stat(m.root)
	m.must(err)
	m.Owner = info.Sys().(*syscall.Stat_t).Uid
	m.configure()
	for _, dir := range []string{"etc", "run", "LaunchDaemons", "usr/local/libexec", "kernel"} {
		m.must(os.MkdirAll(filepath.Join(m.root, dir), 0o750))
	}
	m.must(os.Link(program, m.path("usr/local/libexec/pfortectl")))
	// A program with the race detector starts slowly, and an apply starts pfctl about twenty times. So
	// scripts/test.sh provides a second build without it for the tools. The helper itself keeps it.
	tools := program
	if built := os.Getenv("PFORTE_TEST_TOOLS"); built != "" {
		tools = built
	}
	m.script("pfctl", tools, asPfctl, m.path("kernel"))
	m.script("launchctl", tools, asLaunchctl, m.root)
	m.pf, err = pftest.New(m.path("kernel"))
	m.must(err)
	m.host = testHost(m.root)
	t.Cleanup(m.checkCalls)
	return m
}

func (m *machine) path(name string) string { return filepath.Join(m.root, name) }

func (m *machine) must(err error) {
	m.t.Helper()
	if err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) configure() {
	data, err := json.Marshal(m.settings)
	m.must(err)
	m.must(os.WriteFile(m.path("settings.json"), data, 0o600))
}

func (m *machine) script(name string, words ...string) {
	text := "#!/bin/sh\nexec '" + strings.Join(words, "' '") + "' \"$@\"\n"
	dir, err := os.OpenRoot(m.root)
	m.must(err)
	// No fork while the file is open for writing: a child would hold it open too, and then it cannot
	// be started ("text file busy").
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	m.must(dir.WriteFile(name, []byte(text), 0o700))
	m.must(dir.Close())
}

func (m *machine) state() pftest.State {
	m.t.Helper()
	s, err := m.pf.Load()
	m.must(err)
	return s
}

func (m *machine) change(change func(*pftest.State)) {
	m.t.Helper()
	s := m.state()
	change(&s)
	m.must(m.pf.Save(s))
}

func (m *machine) plan(op string, words ...string) { m.must(m.pf.Plan(op, words...)) }

func (m *machine) calls(op string) (calls []pftest.Call) {
	m.t.Helper()
	all, err := m.pf.Calls()
	m.must(err)
	for _, call := range all {
		if call.Op == op {
			calls = append(calls, call)
		}
	}
	return calls
}

// checkCalls runs after every test: nothing outside the anchor is ever changed.
func (m *machine) checkCalls() {
	calls, err := m.pf.Calls()
	if err != nil {
		m.t.Error(err)
	}
	for _, call := range calls {
		changes := slices.Contains(call.Args, "-f") || slices.Contains(call.Args, "-F") || slices.Contains(call.Args, "-T")
		if changes && (len(call.Args) < 2 || call.Args[0] != "-a" || call.Args[1] != pf.Anchor) {
			m.t.Errorf("a change outside the anchor: %q", call.Args)
		}
		if slices.Contains(call.Args, "-e") || slices.Contains(call.Args, "-d") || slices.Contains(call.Args, "all") {
			m.t.Errorf("a forbidden option: %q", call.Args)
		}
		if call.Op == "kill" && !slices.ContainsFunc(call.Args, func(arg string) bool { return arg != "-k" && !strings.HasSuffix(arg, "/0") }) {
			m.t.Errorf("a kill without a remote: %q", call.Args)
		}
	}
}

func (m *machine) read(name string) string {
	m.t.Helper()
	data, err := os.ReadFile(m.path(name))
	m.must(err)
	return string(data)
}

func (m *machine) exists(name string) bool {
	_, err := os.Lstat(m.path(name))
	return err == nil
}

// draft writes a draft with the given rules and returns its path.
func (m *machine) draft(rules ...string) string {
	path := m.path("draft.json")
	m.must(os.WriteFile(path, []byte(`{"version":1,"rules":[`+strings.Join(rules, ",")+`]}`), 0o600))
	return path
}

const (
	blockHost = `{"id":"web","direction":"out","action":"block","remote":["a.example.com"]}`
	blockNet  = `{"id":"net","direction":"in","action":"block","remote":["198.51.100.0/24"]}`
	sshRule   = `{"id":"ssh","direction":"in","action":"pass","protocol":"tcp","ports":["22"]}`
)

// process is a running helper.
type process struct {
	m    *machine
	cmd  *exec.Cmd
	in   *os.File
	lock sync.Mutex
	out  bytes.Buffer // stdout and stderr
}

func (p *process) Write(b []byte) (int, error) {
	p.lock.Lock()
	defer p.lock.Unlock()
	return p.out.Write(b)
}

func (p *process) output() string {
	p.lock.Lock()
	defer p.lock.Unlock()
	return p.out.String()
}

// start runs the helper in a process group of its own, like a shell does.
func (m *machine) start(args ...string) *process {
	m.t.Helper()
	return m.startAs(m.path("usr/local/libexec/pfortectl"), args...)
}

func (m *machine) startAs(program string, args ...string) *process {
	m.t.Helper()
	reader, writer, err := os.Pipe()
	m.must(err)
	p := &process{m: m, in: writer}
	p.cmd = &exec.Cmd{
		Path:  program,
		Args:  append([]string{program, asHelper, m.root}, args...),
		Stdin: reader, Stdout: p, Stderr: p,
		SysProcAttr: &syscall.SysProcAttr{Setpgid: true},
	}
	m.must(p.cmd.Start())
	m.must(reader.Close())
	m.t.Cleanup(func() { _ = writer.Close(); _ = p.cmd.Process.Kill() })
	return p
}

const patience = 60 * time.Second

// eventually waits for a condition of another process.
func (m *machine) eventually(what string, ok func() bool) {
	m.t.Helper()
	for end := time.Now().Add(patience); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			m.t.Fatalf("never happened: %s", what)
		}
	}
}

func (p *process) asked() *process {
	p.m.t.Helper()
	p.m.eventually("the question", func() bool {
		return strings.Contains(p.output(), "Anything else rolls back") || p.cmd.ProcessState != nil
	})
	return p
}

func (p *process) answer(text string) *process {
	p.m.t.Helper()
	_, err := p.in.WriteString(text)
	p.m.must(err)
	return p
}

// ended waits for the end and returns the exit code.
func (p *process) ended() int {
	p.m.t.Helper()
	done := make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(patience):
		p.m.t.Fatalf("still running after:\n%s", p.output())
	}
	return p.cmd.ProcessState.ExitCode()
}

// ends waits for the end and checks the exit code and parts of the output.
func (p *process) ends(code int, wants ...string) *process {
	p.m.t.Helper()
	if got := p.ended(); got != code {
		p.m.t.Fatalf("exit code %d, want %d:\n%s", got, code, p.output())
	}
	for _, want := range wants {
		if !strings.Contains(p.output(), want) {
			p.m.t.Errorf("output lacks %q:\n%s", want, p.output())
		}
	}
	return p
}

func (m *machine) run(code int, args []string, wants ...string) *process {
	m.t.Helper()
	p := m.start(args...)
	m.must(p.in.Close())
	return p.ends(code, wants...)
}

// confirm applies rules and confirms them.
func (m *machine) confirm(rules ...string) {
	m.t.Helper()
	m.start("apply", m.draft(rules...)).asked().answer("yes\n").ends(exitOK)
}

// watchdog finds the watchdog process of this machine.
func (m *machine) watchdog() int {
	m.t.Helper()
	found := 0
	m.eventually("the watchdog", func() bool {
		list, err := exec.Command("ps", "-axww", "-o", "pid=,args=").Output()
		m.must(err)
		for line := range strings.Lines(string(list)) {
			if strings.Contains(line, m.root) && strings.HasSuffix(strings.TrimSpace(line), " apply-watchdog") {
				found, err = strconv.Atoi(strings.Fields(line)[0])
				m.must(err)
			}
		}
		return found != 0
	})
	return found
}

// idle waits until nobody holds the lock any more.
func (m *machine) idle() {
	m.t.Helper()
	m.eventually("the end of the watchdog", func() bool {
		file, err := os.Open(m.path("run/pforte/lock"))
		m.must(err)
		defer func() { _ = file.Close() }()
		return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	})
}

// launchctl remembers the calls and which daemons are registered.
func launchctl(root string, args []string) int {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return 1
	}
	log, err := dir.OpenFile("launchctl.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	_, _ = fmt.Fprintln(log, strings.Join(args, " "))
	_ = log.Close()
	switch args[0] {
	case "print":
		if _, err := dir.Stat("registered"); err != nil {
			return 113
		}
	case "bootstrap":
		if err := dir.WriteFile("registered", nil, 0o600); err != nil {
			return 1
		}
		// RunAtLoad: launchd starts the daemon at once.
		helper := filepath.Join(root, "usr/local/libexec/pfortectl")
		cmd := &exec.Cmd{Path: helper, Args: []string{helper, asHelper, root, "boot", "--startup"}}
		out, err := cmd.CombinedOutput()
		if err != nil {
			out = append(out, err.Error()...)
		}
		_ = dir.WriteFile("pforte.log", out, 0o600)
	case "bootout":
		_ = dir.Remove("registered")
	}
	return 0
}

// hold stops the next call of an operation until release.
func (m *machine) hold(op string) (release func()) {
	m.t.Helper()
	remove, err := m.pf.Hold(op)
	m.must(err)
	return func() { m.t.Helper(); m.must(remove()) }
}
