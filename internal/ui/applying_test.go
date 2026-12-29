// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/helper/report"
)

const (
	outboundAdvice = "Open a NEW connection from this machine now"
	inboundAdvice  = "a second ssh session"
)

// event writes an event as pfortectl would and returns the command that prints it.
func (u *user) event(e report.Event) string {
	u.Helper()
	data, err := json.Marshal(e)
	if err != nil {
		u.Fatal(err)
	}
	u.write(string(e.Kind)+".json", string(data)+"\n")
	return "cat '" + u.path(string(e.Kind)+".json") + "'\n"
}

// countdown installs a pfortectl that asks and writes the answer down. before runs ahead of the question.
// Its status is in status.json, if there is one.
func (u *user) countdown(before string) {
	u.Helper()
	u.write("remembered", "")
	u.helper(`if [ "$1" = status ]; then cat status.json; exit; fi` + "\n" + before + u.event(report.Event{Kind: report.EventQuestion, Ends: time.Now().Add(30 * time.Second), Seconds: 30}) + `
if read -r answer && [ "$answer" = yes ]; then echo yes >'` + u.path("answer") + `'; exit 0; fi
echo "no:$answer" >'` + u.path("answer") + `'
echo "pfortectl: rolled back, the previous rules are active again: no confirmation" >&2
exit 3`)
}

// asked brings the UI to the question, and past the moment in which it ignores keys.
func asked(t *testing.T, draft string) *user {
	u := newUser(t, draft, "")
	u.countdown("")
	u.press("A", "enter")
	u.sees("Confirm new rules", "Type yes to keep them:", "roll back now")
	u.pass(settle)
	return u
}

func (u *user) wantAnswer(want string) {
	u.Helper()
	if got := strings.TrimSpace(u.read("answer")); got != want {
		u.Errorf("pfortectl got %q, want %q", got, want)
	}
}

func TestYesConfirms(t *testing.T) {
	u := asked(t, oneRule)
	u.sees("rules[1]", "REMOTE") // the table is still there
	u.press("yes")
	u.sees("Type yes to keep them: yes")
	u.press("enter")
	u.sees("The new rules are confirmed and active.", "rules[1]")
	u.seesNot("Confirm new rules")
	u.wantAnswer("yes")
	if u.runs != 0 {
		t.Error("the terminal was handed over although sudo remembers the password")
	}
}

func TestNothingButYesConfirms(t *testing.T) {
	for name, typed := range map[string][]string{
		"enter": {"enter"}, "y": {"y", "enter"}, "no": {"no", "enter"}, "more": {"yess", "enter"}, "upper case": {"YES", "enter"},
		"other keys": {"space", "q", "1", "A", "tab", "enter"},
	} {
		t.Run(name, func(t *testing.T) {
			u := asked(t, oneRule)
			u.press(typed...)
			u.sees("Only the word yes keeps the rules.", "Confirm new rules")
			if _, err := os.Stat(u.path("answer")); err == nil {
				t.Fatal("pfortectl got an answer")
			}
			u.press("ctrl+u", "yes", "enter") // a mistake does not take the chance away
			u.sees("confirmed and active")
		})
	}
	t.Run("yes without enter", func(t *testing.T) {
		u := asked(t, oneRule)
		u.press("yes", "esc")
		u.sees("Not confirmed: the previous rules are active again")
		u.wantAnswer("no:")
	})
	t.Run("pasted", func(t *testing.T) {
		u := asked(t, oneRule)
		u.send(tea.PasteMsg{Content: "yes\n"})
		u.press("enter")
		u.sees("Only the word yes keeps the rules.")
		u.press("esc")
		u.sees("Not confirmed")
	})
}

func TestEarlyKeysAreNoAnswer(t *testing.T) {
	t.Run("before the question", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.countdown("while [ ! -e '" + u.path("go") + "' ]; do sleep 0.01; done\n")
		u.press("A", "enter")
		u.sees("checks and loads")
		u.press("yes", "enter", "yes")
		u.write("go", "")
		u.sees("Confirm new rules")
		u.pass(settle)
		u.press("enter")
		u.sees("Only the word yes keeps the rules.")
		u.press("esc")
		u.sees("Not confirmed")
		u.wantAnswer("no:")
	})
	// The rest of a word that was begun before must not be taken for a new one either.
	t.Run("across the question", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.countdown("")
		u.press("A", "enter")
		u.sees("Confirm new rules")
		for _, key := range []string{"y", "e", "s", "enter"} {
			u.pass(settle / 2)
			u.press(key)
		}
		u.sees("Type yes to keep them: enter keep")
		u.pass(settle)
		u.press("enter")
		u.sees("Only the word yes keeps the rules.")
		u.press("esc")
		u.sees("Not confirmed")
		u.wantAnswer("no:")
	})
}

func TestWaysBack(t *testing.T) {
	t.Run("esc", func(t *testing.T) {
		u := asked(t, oneRule)
		u.press("esc")
		u.sees("Not confirmed: the previous rules are active again. The draft is kept.")
		u.seesNoWindow()
		u.wantAnswer("no:")
	})
	t.Run("esc right after the question", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.countdown("")
		u.press("A", "enter")
		u.sees("Confirm new rules")
		u.press("esc")
		u.sees("Not confirmed")
	})
	t.Run("esc before the question", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.countdown("while [ ! -e '" + u.path("go") + "' ]; do sleep 0.01; done\n")
		u.press("A", "enter")
		u.sees("checks and loads")
		u.resize(minWidth-1, minHeight)
		u.sees("An apply is running, esc rolls it back.")
		u.resize(minWidth, minHeight)
		u.press("esc")
		u.sees("Bringing the previous rules back")
		u.write("go", "")
		u.sees("Not confirmed")
		u.wantAnswer("no:")
	})
	t.Run("esc in a window that is too small", func(t *testing.T) {
		u := asked(t, oneRule)
		u.pass(9 * time.Second)
		u.resize(40, 10)
		u.sees("COUNTDOWN: the new rules are active for 20 more seconds. esc rolls back now.", "needs 80x24")
		u.pass(19 * time.Second)
		u.sees("active for 1 more second. esc")
		u.press("yes", "enter")
		u.sees("COUNTDOWN")
		u.press("esc")
		u.seesNot("COUNTDOWN")
		u.resize(minWidth, minHeight)
		u.sees("Not confirmed")
	})
	t.Run("ctrl+c", func(t *testing.T) {
		u := asked(t, oneRule)
		u.press("ctrl+c")
		for !u.quit {
			u.next(patience)
		}
		u.wantAnswer("no:")
		if !strings.Contains(u.m.Farewell(), "Not confirmed") {
			t.Errorf("the farewell is %q", u.m.Farewell())
		}
	})
	t.Run("ctrl+c twice does not wait", func(t *testing.T) {
		u := asked(t, oneRule)
		u.send(keys["ctrl+c"])
		u.send(keys["ctrl+c"])
		for !u.quit {
			u.next(patience)
		}
	})
}

// Whoever ends the UI in the middle must learn that it goes on.
func TestFarewellDuringAnApply(t *testing.T) {
	u := asked(t, oneRule)
	if got := u.m.Farewell(); !strings.Contains(got, "ended during an apply") || !strings.Contains(got, u.path("pfortectl")+" status") {
		t.Errorf("the farewell is %q", got)
	}
	u.press("esc")
	u.sees("Not confirmed")
	if got := u.m.Farewell(); got != "" {
		t.Errorf("the farewell is %q", got)
	}
}

// After yes the rules are not rolled back any more, so the farewell must not say it.
func TestFarewellAfterYes(t *testing.T) {
	// answered says yes to a pfortectl that takes its time to save the rules.
	answered := func(t *testing.T) *user {
		u := newUser(t, oneRule, "")
		u.write("remembered", "")
		u.helper(`if [ "$1" = status ]; then exit 1; fi` + "\n" + u.event(report.Event{Kind: report.EventQuestion, Ends: time.Now().Add(30 * time.Second), Seconds: 30}) +
			"read -r answer\necho \"$answer\" >'" + u.path("answer") + "'\nwhile [ ! -e '" + u.path("go") + "' ]; do sleep 0.01; done")
		t.Cleanup(func() { u.write("go", "") })
		u.press("A", "enter")
		u.sees("Confirm new rules")
		u.pass(settle)
		u.press("yes", "enter")
		u.sees("Saving the new rules")
		return u
	}
	check := func(u *user) {
		u.Helper()
		got := u.m.Farewell()
		for _, want := range []string{"probably confirmed and active", u.path("pfortectl") + " status", u.path("pfortectl") + " off"} {
			if !strings.Contains(strings.ReplaceAll(got, "\n", " "), want) {
				u.Errorf("%q is not in the farewell %q", want, got)
			}
		}
		for l := range strings.Lines(got) {
			if len(l) > minWidth+1 && !strings.Contains(l, u.dir) { // the directory of the test is long
				u.Errorf("the terminal would break the line %q", l)
			}
		}
		if strings.Contains(got, "previous rules back") {
			u.Errorf("it promises a rollback: %q", got)
		}
	}
	t.Run("a signal", func(t *testing.T) { // Bubble Tea ends without asking the model
		check(answered(t))
	})
	t.Run("ctrl+c twice", func(t *testing.T) {
		u := answered(t)
		u.send(keys["ctrl+c"])
		if u.quit {
			t.Fatal("the first ctrl+c does not wait for the answer")
		}
		u.send(keys["ctrl+c"])
		for !u.quit {
			u.next(patience)
		}
		check(u)
	})
	t.Run("ctrl+c once", func(t *testing.T) {
		u := answered(t)
		u.send(keys["ctrl+c"])
		u.write("go", "")
		for !u.quit {
			u.next(patience)
		}
		u.wantAnswer("yes")
		if got := u.m.Farewell(); !strings.Contains(got, "The new rules are confirmed and active.") || strings.Contains(got, "probably") {
			t.Errorf("the farewell is %q", got)
		}
	})
}

// Nothing may come between the user and the window that keeps the rules or rolls them back.
func TestNothingCoversAnApply(t *testing.T) {
	failed := errors.New("sudo: a password is required")
	foreign := func() *window { return tell("<Something else>", plain, "text", closeChoice) }
	arrivals := map[string]func(*Model) tea.Cmd{
		"any window":               func(m *Model) tea.Cmd { m.open(foreign()); return nil },
		"a window without a key":   func(m *Model) tea.Cmd { m.interrupt(foreign()); return nil },
		"an error":                 func(m *Model) tea.Cmd { m.fail("something"); return nil },
		"a paste":                  func(m *Model) tea.Cmd { _, cmd := m.Update(tea.PasteMsg{Content: "yes\n"}); return cmd },
		"a step of an older apply": func(m *Model) tea.Cmd { _, cmd := m.Update(applyMsg{&applying{}, applyEnded{}}); return cmd },
	}
	for from, name := range map[source]string{afterApply: "after an apply", byKey: "by key", byHandover: "by handover"} {
		for _, err := range []error{nil, failed} {
			for _, before := range []int{0, 1} { // asked before the apply was started, or since
				arrivals[fmt.Sprintf("status %s, %v, %d", name, err, before)] = func(m *Model) tea.Cmd {
					_, cmd := m.Update(statusDone{source: from, applies: m.applies - before, err: err})
					return cmd
				}
			}
		}
	}
	for name, phase := range map[string]phase{
		"asking": asking, "handover": handover, "loading": loading, "question": question, "saving": saving, "undoing": undoing,
	} {
		t.Run(name, func(t *testing.T) {
			u := asked(t, oneRule)
			u.m.apply.phase = phase
			for what, arrive := range arrivals {
				deaf := u.m.deafUntil
				if cmd := arrive(u.m); cmd != nil {
					t.Errorf("%s: it starts something, maybe in the terminal", what)
				}
				if u.m.top() != u.m.apply.window || u.m.apply.phase != phase {
					t.Fatalf("%s: the apply is not in front any more:\n%s", what, withoutStyle(u.screen()))
				}
				if u.m.deafUntil != deaf {
					t.Errorf("%s: the apply ignores keys because of it", what)
				}
			}
			u.m.apply.phase = question
			u.press("yes", "enter")
			u.sees("confirmed and active")
			u.wantAnswer("yes")
			waited := len(u.m.windows)
			u.press("esc") // the windows that have waited count as opened by themselves
			if waited != 3 || len(u.m.windows) != waited {
				t.Errorf("%d windows have waited, %d after a key that was meant for the apply", waited, len(u.m.windows))
			}
			u.pass(settle)
			u.press("esc", "esc", "esc")
			u.seesNoWindow()
		})
	}
}

func TestTimeShown(t *testing.T) {
	u := asked(t, oneRule)
	u.sees("Active for 29 more seconds")
	u.pass(11 * time.Second)
	u.sees("Active for 18 more seconds", "[████████████████████████░░░░░░░░░░░░░░░░]")
	u.pass(17 * time.Second)
	u.sees("Active for 1 more second")
	u.pass(2 * time.Second)
	u.sees("The time is over")
	u.press("yes", "enter") // too late for pfortectl anyway
	u.sees("The time is over")
	u.press("esc")
	u.sees("Not confirmed")
}

func TestTimerIsNeverLongerThanTheRealOne(t *testing.T) {
	now := time.Now()
	wall := func(d time.Duration) time.Time { return now.Round(0).Add(d) }
	for name, c := range map[string]struct {
		ends    time.Time
		later   time.Time
		longest time.Duration
	}{
		"at once":                    {wall(30 * time.Second), now, 30 * time.Second},
		"later":                      {wall(30 * time.Second), now.Add(12 * time.Second), 18 * time.Second},
		"the event came late":        {wall(25 * time.Second), now.Add(5 * time.Second), 20 * time.Second},
		"the end is too far away":    {wall(time.Hour), now, 30 * time.Second},
		"the machine slept":          {wall(30 * time.Second), wall(time.Minute), 0},
		"the clock was set back":     {wall(30 * time.Second), now.Add(20 * time.Second), 10 * time.Second},
		"over before it was noticed": {wall(-time.Second), now, 0},
	} {
		timer := newTimer(report.Event{Ends: c.ends, Seconds: 30}, now)
		if name == "the clock was set back" {
			timer.ends = timer.ends.Add(time.Hour)
		}
		if got := timer.remaining(c.later); got > c.longest || got < c.longest-time.Millisecond {
			t.Errorf("%s: %s, want %s", name, got, c.longest)
		}
	}
}

func TestAdvice(t *testing.T) {
	t.Run("outbound", func(t *testing.T) {
		u := asked(t, oneRule)
		u.sees(outboundAdvice)
		u.seesNot(inboundAdvice)
	})
	t.Run("inbound", func(t *testing.T) {
		u := asked(t, `{"version": 1, "rules": [{"id": "ssh", "direction": "in", "action": "pass"}]}`)
		u.sees(inboundAdvice)
		u.seesNot(outboundAdvice)
	})
}

// The time, the advice and the question stay in sight at the smallest size, whatever pfortectl says.
func TestManyMessages(t *testing.T) {
	const noEffect = "Warning: the main pf ruleset does not evaluate com.apple/*, so these rules will have no effect. Another program may have replaced it."
	both := `{"version": 1, "rules": [{"id": "ssh", "direction": "in", "action": "pass"},
		{"id": "web", "direction": "out", "action": "block", "protocol": "tcp", "remote": ["web.example.com"], "ports": ["443"]}]}`
	for _, count := range []int{0, 1, 3, 6} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			u := newUser(t, both, "") // the longest advice
			said := func(i int) string {
				return fmt.Sprintf("host-%d.example.com does not resolve now, its last known addresses stay in use", i)
			}
			var before string
			for i := range count {
				data := said(i)
				before += `echo '{"event":"message","text":"Warning: ` + data + `"}'` + "\n"
			}
			if count > 0 {
				before += u.event(report.Event{Kind: report.EventAlert, Text: noEffect}) // pfortectl notices it last
			}
			u.countdown(before)
			u.press("A", "enter")
			u.sees("Confirm new rules")
			u.pass(settle)
			always := func() {
				t.Helper()
				u.sees("Active for ", "Open a NEW connection to this machine now", "a NEW one from it", "already open proves nothing",
					"Type yes to keep them:", "enter keep esc roll back now")
				cursor := u.m.View().Cursor
				if cursor == nil || !strings.Contains(strings.Split(withoutStyle(u.screen()), "\n")[cursor.Y], "Type yes to keep them:") {
					t.Errorf("the cursor is at %v, not in the answer", cursor)
				}
			}
			always()
			if count > 0 {
				u.sees(noEffect)
				if !strings.Contains(u.screen(), "\x1b["+looks(stockColours)[bad]+"mWarning: the main") {
					t.Error("the warning that the rules have no effect looks like the others")
				}
			}
			u.press("y")
			for i := range count {
				for range 40 {
					if strings.Contains(u.front(), said(i)) {
						break
					}
					u.press("down")
				}
				u.sees(said(i))
				always()
			}
			u.press("e", "pgup", "pgdown", "up", "down", "s")
			always()
			u.sees("Type yes to keep them: yes enter")
			u.press("enter")
			u.sees("confirmed and active")
			u.wantAnswer("yes")
		})
	}
}

func TestMessagesOfPfortectl(t *testing.T) {
	const reason = "Warning: the main pf ruleset does not evaluate com.apple/*\x1b[2J"
	u := newUser(t, `{"version": 1, "rules": [{"id": "ssh", "direction": "in", "action": "pass"}]}`, "")
	u.countdown(u.event(report.Event{Kind: report.EventMessage, Text: reason}) +
		`echo '{"event":"message","text":"Warning: rule ssh: a pass rule is final, it can bypass later rules of other software, for example a VPN kill switch"}'` + "\n" +
		`echo '{"event":"something new"}'` + "\n")
	u.press("A", "enter")
	u.sees("Confirm new rules", "does not evaluate com.apple/*?[2J")
	u.seesNot("VPN kill switch") // the window before has shown it
	u.pass(settle)
	u.press("yes", "enter")
	u.sees("confirmed and active. Warning: the main pf ruleset")
}

func TestLongSuccessGetsAWindow(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.write("remembered", "")
	u.helper(u.event(report.Event{Kind: report.EventMessage, Text: "Note: " + strings.Repeat("a long explanation ", 20) + "to its end."}))
	u.press("A", "enter")
	u.sees("<Confirmed>", "confirmed and active", "to its end.")
}

func TestFailuresStayInAWindow(t *testing.T) {
	question := func(u *user) string {
		return u.event(report.Event{Kind: report.EventQuestion, Ends: time.Now().Add(30 * time.Second), Seconds: 30})
	}
	for name, c := range map[string]struct {
		script func(*user) string
		sees   []string
		not    string
	}{
		"expired": {func(u *user) string {
			return question(u) + `echo "pfortectl: rolled back: there was no confirmation within 30s" >&2; exit 3`
		}, []string{"<Rolled back>", "Not confirmed: the previous rules are active again", "no confirmation within 30s"}, "Nothing was changed"},
		"refused after an earlier apply was rolled back": {func(u *user) string {
			return u.event(report.Event{Kind: report.EventMessage, Text: "Note: an earlier apply was interrupted, its rules were rolled back."}) +
				`echo "pfortectl: host x.example.com does not resolve` + "\x1b" + `[2J" >&2; exit 1`
		}, []string{"<Apply failed>", "The draft was not loaded", "its rules were rolled back", "does not resolve?[2J"}, "Nothing was changed"},
		"unknown code":            {func(*user) string { return "exit 77" }, []string{"The apply ended early", "Check the status"}, "Nothing was changed"},
		"killed":                  {func(*user) string { return "kill -9 $$" }, []string{"The apply ended early"}, "Nothing was changed"},
		"output is no JSON":       {func(*user) string { return "echo hello; read -r answer; exit 3" }, []string{"Not confirmed", "is not valid"}, "Confirm new rules"},
		"question without an end": {func(*user) string { return `echo '{"event":"question"}'; read -r answer; exit 3` }, []string{"Not confirmed", "how long"}, "Confirm new rules"},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUser(t, oneRule, "")
			u.write("remembered", "")
			u.helper(c.script(u))
			u.press("A", "enter")
			u.sees(c.sees...)
			u.seesNot(c.not)
			u.press("esc") // meant for the countdown
			u.sees(c.sees[0])
			u.pass(settle)
			u.press("enter", "yes", "enter")
			u.sees(c.sees[0])
			u.press("esc")
			u.seesNoWindow()
		})
	}
}

func TestStuck(t *testing.T) {
	const restore = "sudo /sbin/pfctl -a com.apple/900.pforte -f /var/run/pforte/previous.conf"
	stuck := func(t *testing.T, repair report.Repair, command string) *user {
		u := newUser(t, oneRule, "")
		u.write("remembered", "")
		u.helper(u.event(report.Event{Kind: report.EventQuestion, Ends: time.Now().Add(30 * time.Second), Seconds: 30}) + "read -r answer\n" +
			u.event(report.Event{Kind: report.EventStuck, Repair: repair, Command: command}) +
			`echo "pfortectl: THE ROLLBACK FAILED` + "\x1b" + `[2J" >&2; exit 4`)
		u.press("A", "enter")
		u.sees("Confirm new rules")
		return u
	}
	t.Run("stays until the word", func(t *testing.T) {
		u := stuck(t, report.RepairRestore, restore)
		u.press("esc")
		u.sees("<The rollback failed>", "may still be active", "FAILED?[2J", "Type ok when")
		if !strings.Contains(withoutStyle(u.screen()), restore) {
			t.Errorf("the command is not in one line:\n%s", u.screen())
		}
		u.press("ok", "enter") // too early
		u.sees("Type ok when you have done that:")
		if strings.Contains(u.front(), "that: ok") {
			t.Error("keys from before the window count")
		}
		u.pass(settle)
		u.press("esc", "enter", "yes", "enter", "space", "q", "1")
		u.sees("<The rollback failed>")
		if got := u.m.Farewell(); !strings.Contains(got, "\n"+restore+"\n") || strings.Contains(got, "\x1b") {
			t.Errorf("the farewell is %q", got)
		}
		u.press("ctrl+u", "ok", "enter")
		u.seesNot("<The rollback failed>")
	})
	// Only pfortectl knows whether the command still holds. An old one could take valid rules out of pf.
	const hint = "The rollback of an earlier apply failed. See whether something is left to repair with: sudo "
	closed := func(t *testing.T) *user {
		u := stuck(t, report.RepairRestore, restore)
		u.press("esc")
		u.sees("<The rollback failed>")
		u.pass(settle)
		u.press("ok", "enter")
		u.seesNoWindow()
		return u
	}
	hinted := func(u *user, when string, want bool) {
		u.Helper()
		got := u.m.Farewell()
		// The path in the test is longer than a line, so only the letters count.
		letters := func(s string) string { return strings.Join(strings.Fields(s), "") }
		if strings.Contains(letters(got), letters(hint+u.path("pfortectl")+" status")) != want ||
			strings.Contains(got, "earlier apply failed") != want || strings.Contains(got, "/sbin/pfctl") || strings.Contains(got, "THE ROLLBACK FAILED") {
			u.Errorf("%s: the farewell is %q", when, got)
		}
	}
	t.Run("the command is forgotten after the word", func(t *testing.T) {
		u := closed(t)
		hinted(u, "after the word", true)
		again := func(sees string) {
			t.Helper()
			u.press("A", "enter")
			u.sees(sees)
			u.pass(settle)
			u.press("esc")
			u.settle()
			hinted(u, sees, true)
		}
		if err := os.Remove(u.path("remembered")); err != nil {
			t.Fatal(err)
		}
		u.write("refuses", "")
		again("sudo was refused or cancelled")
		u.write("remembered", "")
		if err := os.Remove(u.path("refuses")); err != nil {
			t.Fatal(err)
		}
		// This one has rolled the earlier apply back, and nothing says so in a way that a program can rely on.
		u.helper(u.event(report.Event{Kind: report.EventMessage, Text: "Note: an earlier apply was interrupted, its rules were rolled back."}) +
			`echo "pfortectl: host does not resolve" >&2; exit 1`)
		again("does not resolve")
		u.countdown("while [ ! -e '" + u.path("go") + "' ]; do sleep 0.01; done\n")
		u.press("A", "enter")
		u.sees("checks and loads")
		hinted(u, "before the question", true)
		u.write("go", "")
		u.sees("Confirm new rules")
		hinted(u, "during the countdown", false)
		u.pass(settle)
		u.press("yes", "enter")
		u.sees("confirmed and active")
		if got := u.m.Farewell(); got != "" {
			t.Errorf("the farewell is %q", got)
		}
	})
	for code, sees := range map[string]string{"0": "confirmed and active", "3": "Not confirmed"} {
		t.Run("an apply in the terminal repairs it, exit code "+code, func(t *testing.T) {
			u := closed(t)
			if err := os.Remove(u.path("remembered")); err != nil {
				t.Fatal(err)
			}
			u.write("forgets", "")
			u.helper("exit " + code)
			u.press("A", "enter")
			u.sees(sees)
			hinted(u, sees, false)
		})
	}
	t.Run("a second one has its own command and no hint", func(t *testing.T) {
		u := closed(t)
		const second = "sudo /sbin/pfctl -a com.apple/900.pforte -F rules"
		u.helper(u.event(report.Event{Kind: report.EventStuck, Repair: report.RepairRestore, Command: second}) + "exit 4")
		u.press("A", "enter")
		u.sees("<The rollback failed>")
		if got := u.m.Farewell(); !strings.Contains(got, "\n"+second+"\n") || strings.Contains(got, restore) || strings.Contains(got, "earlier apply") {
			t.Errorf("the farewell is %q", got)
		}
	})
	t.Run("in a terminal that is too small", func(t *testing.T) {
		u := stuck(t, report.RepairRestore, restore)
		u.resize(60, 15)
		u.press("esc")
		u.sees("THE ROLLBACK FAILED", "enlarge the terminal, or quit with ctrl-c, which prints it")
		u.press("ok", "enter", "esc") // nobody has seen the window yet
		u.pass(settle)
		u.press("ok", "enter", "esc")
		u.resize(minWidth, minHeight)
		u.sees("<The rollback failed>")
		if strings.Contains(u.front(), "that: ok") {
			t.Error("keys from the small terminal count")
		}
		u.resize(40, 10)
		u.sees("THE ROLLBACK FAILED")
		u.press("ctrl+c")
		if !u.quit || !strings.Contains(u.m.Farewell(), "\n"+restore+"\n") {
			t.Errorf("quit %v, the farewell is %q", u.quit, u.m.Farewell())
		}
	})
	t.Run("the record is damaged", func(t *testing.T) {
		u := stuck(t, report.RepairOff, "sudo /usr/local/libexec/pfortectl off")
		u.press("esc")
		u.sees("The previous rules are lost", "sudo /usr/local/libexec/pfortectl off", "boot")
		u.seesNot("Bring the previous rules back")
	})
	t.Run("ctrl+c does not quit before it is seen", func(t *testing.T) {
		u := stuck(t, report.RepairRestore, restore)
		u.press("ctrl+c")
		u.sees("<The rollback failed>")
		if u.quit {
			t.Fatal("the UI has ended")
		}
		u.press("ctrl+c")
		if !u.quit || !strings.Contains(u.m.Farewell(), restore) {
			t.Errorf("quit %v, the farewell is %q", u.quit, u.m.Farewell())
		}
	})
}

func TestPassword(t *testing.T) {
	t.Run("sudo asks once", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.countdown("")
		if err := os.Remove(u.path("remembered")); err != nil {
			t.Fatal(err)
		}
		u.press("A", "enter")
		u.sees("Confirm new rules")
		if u.runs != 1 || !strings.Contains(u.calls(), "\n-v\n") {
			t.Errorf("the terminal was handed over %d times: %s", u.runs, u.calls())
		}
		u.press("esc")
		u.sees("Not confirmed")
	})
	t.Run("refused", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.helper("exit 0")
		u.write("refuses", "")
		u.press("A", "enter")
		u.sees("<Apply failed>", "Nothing was changed: sudo was refused or cancelled", "3 incorrect password attempts?[2J")
		if strings.Contains(u.calls(), " apply ") {
			t.Errorf("applied: %s", u.calls())
		}
	})
	t.Run("never remembered", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.helper("echo pfortectl was here; exit 0")
		u.write("forgets", "")
		u.press("A", "enter")
		u.sees("confirmed and active")
		if u.runs != 2 || !strings.Contains(u.shown, "pfortectl was here") || !strings.Contains(u.shown, "return to pforte") {
			t.Errorf("handed over %d times, the terminal showed %q", u.runs, u.shown)
		}
		if args := u.read("args"); strings.Contains(args, "--json") || !strings.Contains(args, "--sha256") {
			t.Errorf("arguments %q", args)
		}
	})
	t.Run("never remembered and stuck", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.helper("echo 'pfortectl: run sudo something' >&2; exit 4")
		u.write("forgets", "")
		u.press("A", "enter")
		u.sees("<The rollback failed>", "pfortectl: run sudo something", "Run the command above")
		if !strings.Contains(u.m.Farewell(), "sudo something") {
			t.Errorf("the farewell is %q", u.m.Farewell())
		}
	})
	// Between the decision for the terminal and its handover the UI still gets keys.
	handedOver := func(t *testing.T, end string, press string) *user {
		u := newUser(t, oneRule, "")
		u.helper(end)
		u.write("forgets", "")
		u.press("A")
		u.send(keys["enter"])
		for u.m.apply != nil && (u.m.apply.phase != handover || !u.m.apply.password) {
			u.next(patience)
		}
		u.send(keys[press])
		return u
	}
	t.Run("esc right before the handover, confirmed", func(t *testing.T) {
		u := handedOver(t, "exit 0", "esc")
		u.sees("confirmed and active")
		u.seesNot("nothing was changed")
	})
	t.Run("esc right before the handover, stuck", func(t *testing.T) {
		u := handedOver(t, "echo 'pfortectl: run sudo something' >&2; exit 4", "esc")
		u.sees("<The rollback failed>", "pfortectl: run sudo something")
	})
	t.Run("ctrl+c right before the handover", func(t *testing.T) {
		u := handedOver(t, "exit 0", "ctrl+c")
		if u.quit {
			t.Fatal("the UI does not wait for the apply in the terminal")
		}
		for !u.quit {
			u.next(patience)
		}
		if got := u.m.Farewell(); !strings.Contains(got, "confirmed and active") {
			t.Errorf("the farewell is %q", got)
		}
	})
	t.Run("ctrl+c right before the password", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.helper("exit 0")
		u.press("A")
		u.send(keys["enter"])
		for u.m.apply.phase != handover {
			u.next(patience)
		}
		u.send(keys["ctrl+c"])
		for !u.quit {
			u.next(patience)
		}
		if strings.Contains(u.calls(), " apply ") {
			t.Errorf("applied: %s", u.calls())
		}
	})
	t.Run("sudo is missing", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.helper("exit 0")
		u.m.options.Runner.Sudo = u.path("nothing")
		u.press("A", "enter")
		u.sees("Nothing was changed", "no such file")
	})
	t.Run("esc while sudo is asked", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.helper("exit 0")
		u.write("remembered", "")
		u.press("A")
		u.send(keys["enter"])
		u.sees("Asking sudo")
		u.send(keys["esc"])
		u.settle()
		u.sees("nothing was changed")
		if strings.Contains(u.calls(), " apply ") {
			t.Errorf("applied: %s", u.calls())
		}
	})
}

func TestStatusAfterApply(t *testing.T) {
	t.Run("sudo remembers", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.write("status.json", statusJSON)
		u.countdown("")
		u.sees("PF: unknown")
		u.press("A", "enter")
		u.sees("Confirm new rules")
		u.pass(settle)
		u.press("yes", "enter")
		u.sees("PF: on", "confirmed and active")
		if u.runs != 0 || !strings.HasSuffix(u.calls(), "-n "+u.path("pfortectl")+" status --json\n") {
			t.Errorf("handed over %d times: %s", u.runs, u.calls())
		}
	})
	t.Run("sudo does not", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.write("status.json", statusJSON)
		u.helper(`if [ "$1" = status ]; then cat status.json; fi`)
		u.write("forgets", "")
		u.press("A", "enter")
		u.sees("confirmed and active", "PF: unknown")
		if u.runs != 2 { // the password and the apply
			t.Errorf("handed over %d times", u.runs)
		}
	})
}
