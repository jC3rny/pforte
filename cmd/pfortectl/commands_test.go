// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package main

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jC3rny/pforte/internal/helper/report"
	"github.com/jC3rny/pforte/internal/pf/pftest"
)

// restart simulates a restart of the Mac. With kept state it is one that did not clear /var/run.
func (m *machine) restart(keep bool) {
	m.t.Helper()
	m.change(func(s *pftest.State) { s.Rules, s.Tables, s.Enabled, s.Tokens = "", map[string][]string{}, false, nil })
	if !keep {
		m.must(os.RemoveAll(m.path("run/pforte")))
	}
	m.BootID += "+"
	m.configure()
}

func (m *machine) offline() {
	m.Hosts = nil
	m.configure()
}

func (m *machine) hasWeb() {
	m.t.Helper()
	s := m.state()
	if s.Rules != webRule || !slices.Equal(s.Tables["r_web"], []string{"192.0.2.10", "2001:db8::10"}) || !s.Enabled || len(s.Tokens) != 1 {
		m.t.Errorf("not the confirmed rules: %+v", s)
	}
}

func TestBootWorksOfflineAndWithoutTheDraft(t *testing.T) {
	for name, keep := range map[string]bool{"runtime state cleared": false, "runtime state kept": true} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.confirm(blockHost)
			m.draft(blockNet) // never confirmed
			m.restart(keep)
			m.offline()
			m.run(exitOK, []string{"boot", "--startup"}, "The confirmed rules are loaded.")
			m.hasWeb()
			m.must(os.Remove(m.path("draft.json")))
			m.run(exitOK, []string{"boot"})
			m.hasWeb()
		})
	}
}

// A restart during the countdown: the job of that apply must not be restored over the confirmed rules.
func TestBootAfterARestartDuringTheCountdown(t *testing.T) {
	m := newMachine(t)
	m.confirm(blockHost)
	p := m.start("apply", m.draft(blockNet)).asked()
	saved := m.read("run/pforte/apply.json")
	p.answer("no\n").ends(exitUnconfirmed)
	m.must(os.WriteFile(m.path("run/pforte/apply.json"), []byte(saved), 0o600))
	m.restart(true)
	m.run(exitOK, []string{"boot", "--startup"})
	m.hasWeb()
	m.isSettled()
}

func TestBootWithoutConfirmedRules(t *testing.T) {
	m := newMachine(t)
	m.run(exitOK, []string{"boot", "--startup"}, "nothing to load")
	m.isEmpty()
}

func TestStartupDoesNotDisturb(t *testing.T) {
	m := newMachine(t)
	m.confirm(blockHost)
	loads := len(m.calls("load"))
	m.run(exitOK, []string{"boot", "--startup"}, "nothing changed")
	m.run(exitOK, []string{"off"})
	m.run(exitOK, []string{"boot", "--startup"}, "nothing changed")
	if s := m.state(); s.Rules != "" || len(m.calls("load")) != loads {
		t.Errorf("loaded again: %+v", s)
	}
}

func TestBootFailures(t *testing.T) {
	for name, c := range map[string]struct {
		change func(m *machine)
		want   string
		loaded bool
	}{
		"load fails":        {func(m *machine) { m.plan("load", "fail") }, "planned failure", false},
		"enable fails":      {func(m *machine) { m.plan("enable", "fail") }, "pf could not be enabled", true},
		"no anchor point":   {func(m *machine) { m.change(func(s *pftest.State) { s.Main = "" }) }, "have no effect", true},
		"no addresses":      {func(m *machine) { m.must(os.Remove(m.path("etc/pforte/addresses.json"))) }, "no address known", false},
		"damaged addresses": {func(m *machine) { m.must(os.WriteFile(m.path("etc/pforte/addresses.json"), []byte("x"), 0o600)) }, "is damaged", false},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.confirm(blockHost)
			m.restart(false)
			c.change(m)
			m.run(exitFailed, []string{"boot", "--startup"}, c.want)
			if loaded := m.state().Rules != ""; loaded != c.loaded {
				t.Errorf("loaded: %v", loaded)
			}
		})
	}
}

// An interrupted commit leaves pforte.conf behind rules.json. rules.json counts, boot repairs the other.
func TestBootTrustsRulesNotTheRenderedFile(t *testing.T) {
	m := newMachine(t)
	m.confirm(blockHost)
	m.must(os.WriteFile(m.path("etc/pforte/pforte.conf"), []byte("pass quick all\n"), 0o600))
	m.restart(false)
	m.run(exitOK, []string{"boot", "--startup"})
	m.hasWeb()
	if text := m.read("etc/pforte/pforte.conf"); !strings.Contains(text, "r_web") {
		t.Errorf("not repaired: %s", text)
	}
}

func TestRefresh(t *testing.T) {
	m := newMachine(t)
	m.Hosts["b.example.com"] = []netip.Addr{netip.MustParseAddr("203.0.113.1")}
	m.configure()
	m.confirm(blockHost, `{"id":"two","direction":"out","action":"block","remote":["b.example.com","203.0.113.77"]}`)
	m.draft(blockNet)
	delete(m.Hosts, "a.example.com")
	m.Hosts["b.example.com"] = []netip.Addr{netip.MustParseAddr("203.0.113.2")}
	m.configure()
	loads := len(m.calls("load"))
	m.run(exitOK, []string{"refresh"}, "a.example.com does not resolve", "1 host names resolved, 1 kept, 1 tables changed.",
		"Rule two (b.example.com): added 203.0.113.2; removed 203.0.113.1.\n")
	s := m.state()
	if !slices.Equal(s.Tables["r_web"], []string{"192.0.2.10", "2001:db8::10"}) || !slices.Equal(s.Tables["r_two"], []string{"203.0.113.2", "203.0.113.77"}) {
		t.Errorf("tables: %v", s.Tables)
	}
	if len(m.calls("load")) != loads || strings.Contains(s.Rules, "r_net") {
		t.Error("the rules were loaded again")
	}
	if text := m.read("etc/pforte/pforte.conf"); !strings.Contains(text, "203.0.113.2 ") || strings.Contains(text, "203.0.113.1 ") {
		t.Errorf("not stored: %s", text)
	}
	m.restart(false)
	m.offline()
	m.run(exitOK, []string{"boot"})
	if got := m.state().Tables["r_two"]; !slices.Equal(got, []string{"203.0.113.2", "203.0.113.77"}) {
		t.Errorf("after the restart: %v", got)
	}
}

func TestRefreshNeedsTheConfirmedRules(t *testing.T) {
	m := newMachine(t)
	m.run(exitFailed, []string{"refresh"}, "there are no confirmed rules")
	m.confirm(blockHost)
	m.run(exitOK, []string{"off"})
	m.run(exitFailed, []string{"refresh"}, "not the loaded ones")
	m.run(exitOK, []string{"boot"})
	m.change(func(s *pftest.State) { s.Rules += "pass in quick all label \"x\"\n" })
	m.run(exitFailed, []string{"refresh"}, "not the loaded ones")
}

func TestRefreshCanBeRepeatedAfterAFailure(t *testing.T) {
	m := newMachine(t)
	m.confirm(blockHost)
	m.Hosts["a.example.com"] = []netip.Addr{netip.MustParseAddr("192.0.2.11")}
	m.configure()
	m.plan("replace", "fail")
	m.run(exitFailed, []string{"refresh"}, "try again")
	m.run(exitOK, []string{"refresh"}, "1 tables changed")
}

// pfctl did its work and failed after it. The next refresh finds nothing to change, so this is the only
// time that the change can be seen.
func TestRefreshPrintsAnUncertainChange(t *testing.T) {
	m := newMachine(t)
	m.confirm(blockHost)
	m.Hosts["a.example.com"] = []netip.Addr{netip.MustParseAddr("192.0.2.11")}
	m.configure()
	m.plan("replace", "lost")
	m.run(exitFailed, []string{"refresh"}, "UNCERTAIN",
		"may be active or not: Rule web (a.example.com): added 192.0.2.11; removed 192.0.2.10 2001:db8::10.\n", "try again")
	if got := m.state().Tables["r_web"]; !slices.Equal(got, []string{"192.0.2.11"}) {
		t.Errorf("table: %v", got)
	}
	m.run(exitOK, []string{"refresh"}, "0 tables changed")
}

func TestOff(t *testing.T) {
	m := newMachine(t)
	m.change(func(s *pftest.State) { s.Enabled, s.Tokens = true, []uint64{42} })
	m.confirm(blockHost)
	m.run(exitOK, []string{"off"}, "no longer loaded", "stays enabled", "pfortectl boot")
	if s := m.state(); s.Rules != "" || len(s.Tables) != 0 || !slices.Equal(s.Tokens, []uint64{42}) {
		t.Errorf("pf: %+v", s)
	}
	if !m.exists("etc/pforte/rules.json") || m.exists("run/pforte/token") {
		t.Error("wrong files are left")
	}
	m.run(exitOK, []string{"off"}) // nothing to do is fine
	m.run(exitOK, []string{"boot"})
	m.plan("flush", "fail")
	m.run(exitFailed, []string{"off"}, "still loaded")
	if s := m.state(); len(s.Tokens) != 2 {
		t.Errorf("the reference was given back although the rules are loaded: %v", s.Tokens)
	}
}

func (m *machine) status() report.Status {
	m.t.Helper()
	p := m.run(exitOK, []string{"status", "--json"})
	status, err := report.Decode([]byte(p.output()))
	m.must(err)
	return status
}

func TestStatus(t *testing.T) {
	m := newMachine(t)
	s := m.status()
	if s.Loaded != report.LoadedNothing || s.HasConfirmed || s.PF.Enabled || !s.PF.AnchorPoint || s.LastApply != nil {
		t.Errorf("at first: %+v", s)
	}
	m.change(func(s *pftest.State) {
		s.Others = map[string]string{"com.apple": "", "vpn/x\x1b[31m": "block all\n", "vpn/ok": "block drop all # \x1b[2J\n"}
	})
	m.confirm(blockHost, `{"id":"ping","name":"Ping \"č\"","direction":"in","action":"block","protocol":"icmp"}`)
	s = m.status()
	if s.Loaded != report.LoadedConfirmed || !s.HasConfirmed || !s.PF.Enabled || !s.PF.HoldsReference || s.LastApply.Outcome != report.OutcomeConfirmed {
		t.Errorf("confirmed: %+v", s)
	}
	if len(s.Rules) != 2 || s.Rules[0].ID != "web" || s.Rules[0].Name != "" || s.Rules[0].BytesOut != 200 ||
		s.Rules[1].ID != "ping" || s.Rules[1].Name != `Ping "č"` || s.Rules[1].Packets != 6 {
		t.Errorf("counters: %+v", s.Rules)
	}
	if len(s.Hosts) != 1 || len(s.Hosts[0].Addresses) != 2 || s.Hosts[0].ResolvedAt.IsZero() {
		t.Errorf("hosts: %+v", s.Hosts)
	}
	if len(s.OtherAnchors) != 3 || len(s.OtherAnchors[1].Rules) != 1 || s.OtherAnchors[2].Problem == "" {
		t.Errorf("anchors: %+v", s.OtherAnchors)
	}
	if text := m.run(exitOK, []string{"status"}, "the confirmed rules", "  Ping \"č\"\n", "  web\n", " ago): 192.0.2.10 2001:db8::10").output(); strings.Contains(text, "\x1b") {
		t.Errorf("control characters of other software reach the terminal: %q", text)
	}
	// As pf does while a connection of a removed rule is still open.
	m.change(func(s *pftest.State) { s.Tables["r_removed"] = []string{"192.0.2.10"} })
	if s = m.status(); s.Loaded != report.LoadedConfirmed {
		t.Errorf("with the table of a removed rule: %+v", s)
	}
	m.change(func(s *pftest.State) { s.Tables["r_web"] = []string{"192.0.2.99"}; s.Main = "" })
	if s = m.status(); s.Loaded != report.LoadedDifferent || s.PF.AnchorPoint {
		t.Errorf("changed by others: %+v", s)
	}
	m.run(exitOK, []string{"off"})
	if s = m.status(); s.Loaded != report.LoadedNothing || !s.SwitchedOff || s.PF.HoldsReference {
		t.Errorf("off: %+v", s)
	}
	p := m.start("apply", m.draft(strings.Replace(blockNet, `"direction"`, `"name":"Net","direction"`, 1))).asked()
	if s = m.status(); !s.ApplyPending || s.Loaded != report.LoadedDifferent || len(s.Rules) != 1 || s.Rules[0].Name != "Net" {
		t.Errorf("pending: %+v", s)
	}
	p.answer("no\n").ends(exitUnconfirmed)
	m.plan("Anchors", "fail")
	if s = m.status(); s.Loaded != report.LoadedUnknown || len(s.Problems) != 1 {
		t.Errorf("unreadable: %+v", s)
	}
	m.plan("info", "fail")
	m.run(exitFailed, []string{"status", "--json"}, "planned failure")
}

func TestStatusOfAnotherVersionIsRefused(t *testing.T) {
	for _, text := range []string{`{"version":2}`, `{}`, `x`} {
		if _, err := report.Decode([]byte(text)); err == nil {
			t.Errorf("accepted %s", text)
		}
	}
	if _, err := json.Marshal(report.Status{}); err != nil {
		t.Error(err)
	}
}

// files lists everything below the root, but for what belongs to the test itself.
func (m *machine) files() []string {
	m.t.Helper()
	var found []string
	m.must(filepath.WalkDir(m.root, func(path string, entry os.DirEntry, err error) error {
		name, _ := filepath.Rel(m.root, path)
		switch name {
		case ".", "settings.json", "pfctl", "launchctl", "launchctl.log", "registered", "download", "download/pfortectl", "draft.json", "etc", "run", "LaunchDaemons", "usr":
			return err
		case "kernel":
			return filepath.SkipDir
		}
		found = append(found, name)
		return err
	}))
	return found
}

// asDownloaded moves the helper to where a user has it before the installation.
func (m *machine) asDownloaded() string {
	m.t.Helper()
	m.must(os.Mkdir(m.path("download"), 0o750))
	m.must(os.Rename(m.path("usr/local/libexec/pfortectl"), m.path("download/pfortectl")))
	m.must(os.RemoveAll(m.path("usr/local")))
	return m.path("download/pfortectl")
}

func TestInstallAndUninstall(t *testing.T) {
	m := newMachine(t)
	download := m.asDownloaded()
	install := func(code int, answer string, args ...string) *process {
		p := m.startAs(download, append([]string{"install"}, args...)...).answer(answer)
		m.must(p.in.Close())
		return p.ends(code, m.path("LaunchDaemons/pforte.plist"), m.path("usr/local/libexec/pfortectl"), m.path("etc/pforte"))
	}
	for _, answer := range []string{"", "no\n", "yes"} {
		install(exitFailed, answer)
		if got := m.files(); len(got) != 0 {
			t.Fatalf("written without consent: %v", got)
		}
	}
	install(exitOK, "yes\n")
	want := []string{"LaunchDaemons/pforte.plist", "etc/pforte", "pforte.log", "run/pforte", "run/pforte/lock",
		"run/pforte/session", "usr/local", "usr/local/libexec", "usr/local/libexec/pfortectl"}
	if got := m.files(); !slices.Equal(got, want) {
		t.Fatalf("installed: %v", got)
	}
	if log := m.read("pforte.log"); !strings.Contains(log, "nothing to load") {
		t.Errorf("the daemon: %s", log)
	}
	info, err := os.Lstat(m.path("usr/local/libexec/pfortectl"))
	m.must(err)
	if info.Mode().Perm() != 0o755 || !strings.Contains(m.read("LaunchDaemons/pforte.plist"), "<string>--startup</string>") {
		t.Errorf("mode %o", info.Mode().Perm())
	}

	// Again, as an upgrade while rules are loaded and pf is as the user wants it.
	m.confirm(blockHost)
	before, loads := m.state(), len(m.calls("load"))
	// A new file: the installed one was just running, and the kernel may still refuse to write to it.
	m.must(os.Remove(m.path("usr/local/libexec/pfortectl")))
	m.must(os.WriteFile(m.path("usr/local/libexec/pfortectl"), []byte("old"), 0o600))
	m.must(os.WriteFile(m.path("LaunchDaemons/pforte.plist"), []byte("old"), 0o600))
	install(exitOK, "", "--yes")
	if after := m.state(); after.Rules != before.Rules || !slices.Equal(after.Tokens, before.Tokens) || len(m.calls("load")) != loads {
		t.Errorf("the upgrade changed pf: %+v", after)
	}
	m.hasWeb()
	log := m.read("launchctl.log")
	install(exitOK, "", "--yes")
	if got := strings.TrimPrefix(m.read("launchctl.log"), log); strings.Contains(got, "boot") {
		t.Errorf("registered again without a reason: %s", got)
	}

	p := m.start("uninstall").answer("no\n")
	p.ends(exitFailed, "nothing was changed")
	m.hasWeb()
	m.plan("flush", "fail")
	m.run(exitFailed, []string{"uninstall", "--yes"}, "nothing was removed")
	m.hasWeb()
	m.must(os.WriteFile(m.path("etc/pforte/mine"), nil, 0o600))
	m.run(exitOK, []string{"uninstall", "--yes"}, "Your draft is kept", "files that are not from pforte")
	if got := m.files(); !slices.Equal(got, []string{"etc/pforte", "etc/pforte/mine", "usr/local", "usr/local/libexec"}) {
		t.Errorf("left: %v", got)
	}
	if s := m.state(); s.Rules != "" || s.Enabled || len(s.Tokens) != 0 || m.exists("registered") || !m.exists("draft.json") {
		t.Errorf("left in the system: %+v", s)
	}
}

func TestInstallRefusesUnsafePlaces(t *testing.T) {
	m := newMachine(t)
	download := m.asDownloaded()
	m.must(os.Mkdir(m.path("usr/local"), 0o700))
	m.must(os.Chown(m.path("usr/local"), stranger, 0))
	m.startAs(download, "install", "--yes").ends(exitFailed, "nothing was changed", "sudo chown")
	if got := m.files(); !slices.Equal(got, []string{"usr/local"}) {
		t.Errorf("written: %v", got)
	}
}
