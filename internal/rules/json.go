// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Jan Černý

package rules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// The model needs four levels: the file, the rule list, a rule, a list in a rule.
const maxDepth = 8

type kind string

const (
	kindObject kind = "an object"
	kindArray  kind = "a list"
	kindString kind = "a string"
	kindNumber kind = "a number"
	kindOther  kind = "true, false or null"
)

// node is a JSON value as it stands in the file. json.Unmarshal is not strict enough: it accepts
// duplicate keys and keys in another case, and it turns null into a default.
type node struct {
	kind    kind
	text    string // of a string or number
	items   []node
	members []member
}

type member struct {
	key   string
	line  int
	value node
}

type parser struct {
	data   []byte
	dec    *json.Decoder
	offset int64 // up to where lines are counted
	line   int
}

// parseJSON reads exactly one JSON value.
func parseJSON(data []byte) (node, error) {
	if !utf8.Valid(data) {
		return node{}, errors.New("not valid UTF-8 text")
	}
	p := &parser{data: data, dec: json.NewDecoder(bytes.NewReader(data)), line: 1}
	p.dec.UseNumber()
	root, err := p.value(0)
	if err != nil {
		return node{}, err
	}
	if _, err := p.dec.Token(); !errors.Is(err, io.EOF) {
		return node{}, fmt.Errorf("line %d: unexpected data after the end", p.currentLine())
	}
	return root, nil
}

func (p *parser) currentLine() int {
	end := min(p.dec.InputOffset(), int64(len(p.data)))
	if end > p.offset {
		p.line += bytes.Count(p.data[p.offset:end], []byte{'\n'})
		p.offset = end
	}
	return p.line
}

// token hides the message of the decoder, which quotes the input.
func (p *parser) token() (json.Token, error) {
	token, err := p.dec.Token()
	if err != nil {
		// The decoder stops after the last good token, the bad one may be some lines below.
		rest := p.data[min(p.dec.InputOffset(), int64(len(p.data))):]
		blank := rest[:len(rest)-len(bytes.TrimLeft(rest, " \t\r\n,:"))]
		return nil, fmt.Errorf("line %d: not valid JSON", p.currentLine()+bytes.Count(blank, []byte{'\n'}))
	}
	return token, nil
}

func (p *parser) value(depth int) (node, error) {
	if depth > maxDepth {
		return node{}, fmt.Errorf("line %d: nested too deeply", p.currentLine())
	}
	token, err := p.token()
	if err != nil {
		return node{}, err
	}
	switch token := token.(type) {
	case string:
		return node{kind: kindString, text: token}, nil
	case json.Number:
		return node{kind: kindNumber, text: token.String()}, nil
	case json.Delim:
		if token == '{' {
			return p.object(depth)
		}
		return p.array(depth)
	default:
		return node{kind: kindOther}, nil
	}
}

func (p *parser) object(depth int) (node, error) {
	object := node{kind: kindObject}
	for p.dec.More() {
		token, err := p.token()
		if err != nil {
			return node{}, err
		}
		key, ok := token.(string)
		if !ok {
			return node{}, fmt.Errorf("line %d: not valid JSON", p.currentLine())
		}
		line := p.currentLine()
		value, err := p.value(depth + 1)
		if err != nil {
			return node{}, err
		}
		object.members = append(object.members, member{key, line, value})
	}
	_, err := p.token() // the closing brace
	return object, err
}

func (p *parser) array(depth int) (node, error) {
	array := node{kind: kindArray}
	for p.dec.More() {
		value, err := p.value(depth + 1)
		if err != nil {
			return node{}, err
		}
		array.items = append(array.items, value)
	}
	_, err := p.token() // the closing bracket
	return array, err
}
