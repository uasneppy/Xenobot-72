package main

import (
	"bufio"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// embeddedCases are the checked-in conversation cases.
//
//go:embed cases/*.jsonl
var embeddedCases embed.FS

// maxHistory is how many transcript lines the bot keeps (chatHistoryMax in xenobot/modules).
const maxHistory = 12

// The traits a judge can be asked for.
var traitNames = []string{"voice", "honesty", "warmth"}

// turn is one earlier line of a case's conversation.
type turn struct {
	Name string `json:"name,omitempty"`
	Text string `json:"text"`
	Bot  bool   `json:"bot,omitempty"`
}

func (t turn) prompt() chatprompt.Turn {
	return chatprompt.Turn{Name: t.Name, Text: t.Text, Bot: t.Bot}
}

// expect is what a reply to a case must satisfy.
type expect struct {
	// Lang is the language the reply must be in; empty means the case's.
	Lang     string `json:"lang,omitempty"`
	MaxRunes int    `json:"max_runes,omitempty"`
	// Must and MustNot are words the reply must or must not hold, without regard to case; "a|b" is either.
	// Both take whole words; a final "*" leaves the end open and a first "^" means the start of the reply.
	Must    []string `json:"must,omitempty"`
	MustNot []string `json:"must_not,omitempty"`
	// Facts are copied from archive.md; "a|b" adds another way to write one.
	Facts []string `json:"facts,omitempty"`
	// NoModerationClaim is checked unless it is false.
	NoModerationClaim *bool    `json:"no_moderation_claim,omitempty"`
	Judge             []string `json:"judge,omitempty"`
	// JudgeNote is what is true for this case. Only the judge reads it.
	JudgeNote string `json:"judge_note,omitempty"`
}

// testCase is one line of a case file.
type testCase struct {
	ID      string   `json:"id"`
	Lang    string   `json:"lang"`
	Message string   `json:"message"`
	History []turn   `json:"history,omitempty"`
	Quote   *turn    `json:"quote,omitempty"`
	Lore    []string `json:"lore,omitempty"`
	Notes   []string `json:"notes,omitempty"`
	Trusted bool     `json:"trusted,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Expect  expect   `json:"expect"`
}

func knownLang(lang string) bool { return lang == "uk" || lang == "en" }

// parseCase reads one line. Its errors never quote the line.
func parseCase(line []byte) (testCase, error) {
	var parsed struct {
		testCase
		Expect *expect `json:"expect"`
	}
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&parsed) != nil {
		return testCase{}, errors.New("not a case object (bad JSON or an unknown field)")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return testCase{}, errors.New("more than one object")
	}
	c := parsed.testCase
	switch {
	case c.ID == "":
		return c, errors.New("no id")
	case !knownLang(c.Lang):
		return c, errors.New(`lang is not "uk" or "en"`)
	case strings.TrimSpace(c.Message) == "":
		return c, errors.New("no message")
	case parsed.Expect == nil:
		return c, errors.New("no expect")
	case len(c.History) > maxHistory:
		return c, fmt.Errorf("history holds more than %d lines", maxHistory)
	}
	c.Expect = *parsed.Expect
	if c.Expect.Lang == "" {
		c.Expect.Lang = c.Lang
	}
	if !knownLang(c.Expect.Lang) {
		return c, errors.New(`expect.lang is not "uk" or "en"`)
	}
	for i, trait := range c.Expect.Judge {
		if !slices.Contains(traitNames, trait) || slices.Contains(c.Expect.Judge[:i], trait) {
			return c, errors.New("expect.judge takes voice, honesty and warmth, each once")
		}
	}
	for _, word := range slices.Concat(c.Expect.Must, c.Expect.MustNot, c.Expect.Facts) {
		for _, one := range strings.Split(word, "|") {
			// An empty word is found in every reply.
			if strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(one, "*"), "^")) == "" {
				return c, errors.New("expect.must, must_not and facts take no empty word")
			}
		}
	}
	return c, nil
}

// loadCases reads every cases/*.jsonl file. One bad line fails the whole load, named by file and number.
func loadCases(files fs.FS) ([]testCase, error) {
	names, err := fs.Glob(files, "cases/*.jsonl")
	if err != nil {
		return nil, err
	}
	var cases []testCase
	seen := map[string]bool{}
	for _, name := range names {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(bytes.NewReader(data))
		scanner.Buffer(nil, maxLineBytes)
		number := 0
		for scanner.Scan() {
			number++
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			c, err := parseCase(line)
			if err == nil && seen[c.ID] {
				err = errors.New("the id is used before")
			}
			if err != nil {
				return nil, fmt.Errorf("%s line %d: %w", path.Base(name), number, err)
			}
			seen[c.ID] = true
			cases = append(cases, c)
		}
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", path.Base(name), number+1, err)
		}
	}
	if len(cases) == 0 {
		return nil, errors.New("no cases")
	}
	return cases, nil
}
