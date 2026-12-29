// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jC3rny/pforte/internal/notice"
)

// The user checks the size of the frame after every key, here on every screen and in every window.
func TestEveryScreenInEveryWindow(t *testing.T) {
	u := newUser(t, threeRules, changedRules)
	u.write("status.json", statusJSON)
	u.helper("cat '" + u.path("status.json") + "'")
	u.press("2", "r")
	for _, screen := range [][]string{{"1"}, {"2"}, {"3"}, {"?"}, {"1", "A"}, {"d"}, {"ctrl+d"}, {"e"}, {"a"}, {"/"}, {"2", ":"}} {
		u.resize(minWidth, minHeight)
		u.press("esc")
		u.press(screen...)
		if n := strings.Count(u.screen(), "\n") + 1; n != minHeight {
			t.Errorf("%v has %d lines", screen, n)
		}
		for _, size := range [][2]int{{200, 60}, {110, 24}, {79, 24}, {80, 23}, {20, 5}, {1, 1}, {0, 0}} {
			u.resize(size[0], size[1])
		}
	}
}

func TestSmallWindow(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.resize(60, 20)
	u.sees("pforte needs 80x24, this terminal has 60x20", "ctrl-c quits")
	u.press("space", "ctrl+d", "tab", "enter", "q")
	if u.quit {
		t.Error("a key worked without a screen")
	}
	u.wantRules("web")
	u.resize(minWidth, minHeight)
	u.sees("rules[1]", "> 1 web enabled")
	u.resize(10, 3)
	u.press("ctrl+c")
	if !u.quit {
		t.Error("still running")
	}
}

func TestNoColour(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.press("a", "enter")
	if !strings.Contains(u.screen(), "\x1b["+looks(stockColours)[bad]+"m") {
		t.Error("no colour for an error")
	}
	u.m.options.Palette = NoColours
	for _, press := range [][]string{{}, {"esc", "enter"}, {"esc", "ctrl+d"}, {"esc", "d"}, {"esc", "/", "w"}} {
		u.press(press...)
		for _, code := range regexp.MustCompile("\x1b\\[([0-9;]*)m").FindAllStringSubmatch(u.screen(), -1) {
			if !slices.Contains([]string{"0", "1", "7"}, code[1]) {
				t.Errorf("%v: the colour %q without permission", press, code[1])
			}
		}
	}
	u.press("esc")
	if !strings.Contains(u.screen(), "\x1b[7m> 1 ") {
		t.Errorf("the selected row does not stand out:\n%q", u.screen())
	}
	u.press("a", "enter")
	u.sees("Error: ")
}

// Every style is painted with exact colours and a background, or the theme of the terminal shows.
func TestStockColours(t *testing.T) {
	code := regexp.MustCompile(`^(1;)?38;2;\d+;\d+;\d+;48;2;\d+;\d+;\d+$`)
	stock := looks(stockColours)
	for s := range bad + 1 {
		if !code.MatchString(stock[s]) {
			t.Errorf("style %d: %q", s, stock[s])
		}
	}
	for s, want := range map[style]string{logo: "38;2;255;165;0;48;2;0;0;0", label: "38;2;255;165;0;48;2;0;0;0",
		border: "38;2;135;206;250;48;2;0;0;0", selected: "1;38;2;0;0;0;48;2;135;206;250", dimmed: "1;38;2;0;0;0;48;2;119;136;153"} {
		if stock[s] != want {
			t.Errorf("style %d: %q, want %q", s, stock[s], want)
		}
	}
}

func TestColoursFromTheConfigFile(t *testing.T) {
	got, err := decodeColours([]byte(`{"colors": {"border": "#CC4643", "background": "default", "cursor": "#010203"}}`))
	if err != nil {
		t.Fatal(err)
	}
	for s, want := range map[style]string{border: "38;2;204;70;67;49", logo: "38;2;255;165;0;49",
		selected: "1;38;2;0;0;0;48;2;1;2;3", dimmed: "1;38;2;0;0;0;48;2;1;2;3"} {
		if code := looks(got)[s]; code != want {
			t.Errorf("style %d: %q, want %q", s, code, want)
		}
	}
	for _, c := range [][2]string{
		{`{"colors": {"border": "red"}}`, `color "border": "red" is not of the form #rrggbb`},
		{`{"colors": {"border": "row"}}`, `color "border": "row" is not`},
		{`{"colors": {"border": "#fff"}}`, `color "border": "#fff" is not`},
		{`{"colors": {"border": "#0000001"}}`, `is not of the form`},
		{`{"colors": {"border": "\u001b[31m"}}`, `is not of the form`},
		{`{"colors": {"border": null}}`, `is not of the form`},
		{`{"colors": {"frame": "#000000"}}`, `there is no color "frame"`},
		{`{"colours": {}}`, `unknown field "colours"`},
		{`{} {}`, `behind the end`},
		{``, `EOF`},
	} {
		if got, err := decodeColours([]byte(c[0])); err == nil || got != nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s: %v, want %q", c[0], err, c[1])
		}
	}
}

func TestConfigFile(t *testing.T) {
	const orange, darker = "38;2;255;165;0;48;2;0;0;0", "38;2;255;140;0;48;2;0;0;0"
	for name, c := range map[string]struct{ content, logo, warning string }{
		"missing":   {logo: orange},
		"good":      {content: `{"colors": {"logo": "#ff8c00"}}`, logo: darker},
		"mistake":   {content: `{"colors": {"logo": "blue"}}`, logo: orange, warning: `the stock colours are used, config.json has a mistake: color "logo": "blue"`},
		"too large": {content: strings.Repeat(" ", maxConfigBytes+1), logo: orange, warning: "is larger than"},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUser(t, oneRule, "")
			if c.content != "" {
				u.write("config.json", c.content)
			}
			options := u.m.options
			options.Config = u.path("config.json")
			u.m = New(options)
			u.resize(130, 30)
			u.sees("rules[1]")
			if c.warning != "" {
				u.sees("Warning: ", c.warning)
			} else {
				u.seesNot("Warning")
			}
			if !strings.Contains(u.screen(), "\x1b["+c.logo+"m| _ ") {
				t.Error("the logo has another colour")
			}
		})
	}
}

func TestLogo(t *testing.T) {
	u := newUser(t, threeRules, "")
	for _, view := range []string{"1", "2"} {
		u.resize(minWidth, minHeight)
		u.press(view)
		u.seesNot(`| _ \ __|`)
		u.resize(130, 40)
		header := strings.Split(withoutStyle(u.screen()), "\n")
		for i, want := range logoLines {
			if !strings.HasSuffix(header[i], "   "+want+" ") {
				t.Errorf("view %s, line %d: %q", view, i, header[i])
			}
		}
		u.sees("<:q> Quit")
	}
	u.resize(105, 40) // the keys go first
	u.press("1")
	u.sees("<:q> Quit")
	u.seesNot(`| _ \ __|`)
}

func TestQuit(t *testing.T) {
	for name, c := range map[string]struct{ draft, confirmed, window string }{
		"the table":    {threeRules, "", ""},
		"no draft yet": {"", oneRule, "<No draft yet>"},
		"broken draft": {"{", "", "<The draft cannot be used>"},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUser(t, c.draft, c.confirmed)
			for _, view := range []string{"1", "2", "3"} {
				u.press(view, "q")
				u.sees("Type :q to quit.", c.window)
			}
			if c.window != "" {
				u.press(":")
				if x, y, ok := u.m.cursor(); !ok || x != 3 || y != headerHeight+1 {
					t.Errorf("the cursor is at %d, %d", x, y)
				}
				u.press("status", "enter")
				u.sees("only :q works here", c.window)
				u.press(":", "esc")
				u.sees(c.window)
			}
			if u.quit {
				t.Fatal("ended")
			}
			u.press(":")
			u.send(tea.PasteMsg{Content: "qui"})
			u.press("t", "enter")
			if !u.quit {
				t.Error("still running")
			}
		})
	}
	t.Run("ctrl-c", func(t *testing.T) {
		u := newUser(t, oneRule, "")
		u.press("ctrl+c")
		if !u.quit {
			t.Error("still running")
		}
	})
	t.Run("a conflict", func(t *testing.T) {
		u := newUser(t, threeRules, "")
		u.write("draft/rules.json", oneRule)
		u.press("space", "q")
		u.sees("<The draft has changed>", "Type :q to quit.", ":q quit")
		u.press(":", "q", "enter")
		if !u.quit {
			t.Error("still running")
		}
	})
}

func TestHelp(t *testing.T) {
	u := newUser(t, oneRule, "")
	u.resize(minWidth, 60)
	u.press("?")
	u.sees("<Help>", "Everywhere", "enable or disable the rule", "ctrl-d delete the rule", "bring the previous rules back at once")
	u.press("end")
	u.sees(notice.Copyright, notice.License, notice.Warranty, notice.SourceURL)
	u.resize(minWidth, minHeight)
	u.press("end")
	u.sees(notice.SourceURL)
	u.press("esc")
	u.seesNot("<Help>")
}

func TestColoursOfTheRules(t *testing.T) {
	u := newUser(t, threeRules+"", "")
	u.press("end", "up", "up") // web, the first one, is selected
	rows := map[string]string{}
	for _, l := range strings.Split(u.screen(), "\n") {
		for _, id := range []string{" web ", " ssh ", " ping "} {
			if strings.Contains(withoutStyle(l), id) {
				rows[id] = l
			}
		}
	}
	on := func(s style) string { return "\x1b[" + looks(stockColours)[s] + "m" }
	if !strings.Contains(rows[" web "], on(selected)+"> 1") || strings.Count(rows[" web "], "\x1b[0m") != 3 {
		t.Errorf("the selected row is not one piece between the borders: %q", rows[" web "])
	}
	if !strings.Contains(rows[" ssh "], on(enabled)) || !strings.Contains(rows[" ssh "], on(pass)+"pass") {
		t.Errorf("an enabled rule: %q", rows[" ssh "])
	}
	if !strings.Contains(rows[" ping "], on(disabled)) || strings.Contains(rows[" ping "], on(block)) {
		t.Errorf("a disabled rule: %q", rows[" ping "])
	}
	u.press("down")
	if !strings.Contains(u.screen(), on(block)+"block") {
		t.Error("block has no colour of its own")
	}
}

func TestFitKeepsTheLookOnlyOfASelectedRow(t *testing.T) {
	for s, want := range map[style]string{
		focused:  "\x1b[7mab\x1b[0m   ", // a button at the end of a line does not grow to the border
		selected: "\x1b[7mab   \x1b[0m",
		dimmed:   "\x1b[7mab   \x1b[0m",
	} {
		if got := render([]line{styled(s, "ab")}, 5, 1, withoutColours); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestCover(t *testing.T) {
	behind := line{{"日本語", good}, {"abcdef", bad}}
	for x := range 10 {
		got := behind.cover(x, line{{"##", strong}})
		if got.width() != 12 {
			t.Errorf("at %d: %d cells: %v", x, got.width(), got)
		}
		text := render([]line{got}, 12, 1, withoutColours)
		if !strings.Contains(text, "##") {
			t.Errorf("at %d: %q", x, text)
		}
	}
}
