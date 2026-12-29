// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
)

// stockColours are those of the stock skin of k9s, by the names that the config file uses. They are
// exact, because the theme of a terminal changes the 16 basic colours. Bubble Tea turns them into the
// nearest of 256 when the terminal cannot do better.
var stockColours = map[string]string{
	"background":  "#000000",
	"text":        "#5f9ea0",
	"strong":      "#ffffff",
	"hint":        "#999999",
	"border":      "#87cefa",
	"window":      "#1e90ff",
	"title":       "#00ffff",
	"count":       "#ffefd5",
	"logo":        "#ffa500",
	"label":       "#ffa500",
	"key":         "#1e90ff",
	"number":      "#ff00ff",
	"enabled":     "#87cefa",
	"disabled":    "#778899",
	"cursor":      sameAsRow,
	"cursor_text": "#000000",
	"button":      "#1e90ff",
	"pass":        "#98fb98",
	"block":       "#ff4500",
	"good":        "#98fb98",
	"warning":     "#ff8c00",
	"error":       "#ff4500",
}

const (
	ofTerminal     = "default" // the colour that the terminal uses
	sameAsRow      = "row"     // only for the cursor: the colour that the row has without it
	maxConfigBytes = 64 << 10
)

var exactColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// readColours returns the stock colours with those from the config file in their place. A missing file
// is no error. With an error nothing of the file is used.
func readColours(path string) (map[string]string, error) {
	file, err := os.Open(path) //nolint:gosec // the config file of the user
	if errors.Is(err, fs.ErrNotExist) {
		return stockColours, nil
	}
	if err != nil {
		return stockColours, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxConfigBytes+1))
	if err != nil {
		return stockColours, err
	}
	if len(data) > maxConfigBytes {
		return stockColours, fmt.Errorf("is larger than %d bytes", maxConfigBytes)
	}
	colours, err := decodeColours(data)
	if err != nil {
		return stockColours, err
	}
	return colours, nil
}

func decodeColours(data []byte) (map[string]string, error) {
	var config struct {
		Colors map[string]string `json:"colors"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("there is something behind the end of the JSON object")
	}
	colours := maps.Clone(stockColours)
	for _, name := range slices.Sorted(maps.Keys(config.Colors)) {
		value := config.Colors[name]
		if _, known := stockColours[name]; !known {
			return nil, fmt.Errorf("there is no color %q", name)
		}
		if !exactColour.MatchString(value) && value != ofTerminal && (name != "cursor" || value != sameAsRow) {
			return nil, fmt.Errorf("color %q: %q is not of the form #rrggbb", name, value)
		}
		colours[name] = value
	}
	return colours, nil
}

// looks turns colours into the SGR parameters of each style. Every style has a background, so that
// nothing of the terminal shows through.
func looks(colours map[string]string) map[style]string {
	paint := func(text, background string) string {
		return sgr("38;2;", "39", colours[text]) + ";" + sgr("48;2;", "49", colours[background])
	}
	on := func(text string) string { return paint(text, "background") }
	cursor := func(row string) string {
		if colours["cursor"] != sameAsRow {
			row = "cursor"
		}
		return "1;" + paint("cursor_text", row)
	}
	return map[style]string{
		plain:    on("text"),
		strong:   "1;" + on("strong"),
		quiet:    on("hint"),
		border:   on("border"),
		front:    on("window"),
		alarm:    on("error"),
		heading:  "1;" + on("title"),
		counter:  "1;" + on("count"),
		logo:     on("logo"),
		label:    on("label"),
		shortcut: "1;" + on("key"),
		digit:    "1;" + on("number"),
		enabled:  on("enabled"),
		disabled: on("disabled"),
		selected: cursor("enabled"),
		dimmed:   cursor("disabled"),
		focused:  "1;" + paint("cursor_text", "button"),
		pass:     on("pass"),
		block:    on("block"),
		good:     on("good"),
		caution:  on("warning"),
		bad:      "1;" + on("error"),
	}
}

// withoutColours are the looks for NO_COLOR. Reverse video (7) is not a colour, so the selected row
// stands out here too.
var withoutColours = map[style]string{
	strong: "1", heading: "1", shortcut: "1", digit: "1", selected: "7", dimmed: "7", focused: "7", block: "1", bad: "1",
}

// sgr returns the parameters of one colour, exact ones behind prefix.
func sgr(prefix, terminal, colour string) string {
	if colour == ofTerminal {
		return terminal
	}
	rgb, _ := strconv.ParseUint(colour[1:], 16, 32) // checked when it was read
	return fmt.Sprintf("%s%d;%d;%d", prefix, rgb>>16, rgb>>8&0xff, rgb&0xff)
}
