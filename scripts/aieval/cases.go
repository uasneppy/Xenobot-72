package main

import (
	"bufio"
	"bytes"
	"cmp"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// embeddedCases are the checked-in conversation cases.
//
//go:embed cases/*.jsonl
var embeddedCases embed.FS

// maxHistory is how many lines of a conversation the bot shows (chatTimelineLimit in xenobot/modules).
const maxHistory = 150

// The traits a judge can be asked for.
var traitNames = []string{"voice", "honesty", "warmth"}

// turn is one earlier line of a case's conversation.
type turn struct {
	// Name is the member's name as the bot shows it: with a number when two people share one ("Sam #2").
	Name string `json:"name,omitempty"`
	Text string `json:"text"`
	Bot  bool   `json:"bot,omitempty"`
	// To is the name of whom the line replies to, MinutesAgo how long before the message to answer it was
	// written; 0 leaves the time out.
	To         string `json:"to,omitempty"`
	MinutesAgo int    `json:"minutes_ago,omitempty"`
	// Part is the piece of a quoted message the speaker selected.
	Part string `json:"part,omitempty"`
}

func (t turn) prompt() chatprompt.Turn {
	shown := chatprompt.Turn{Name: t.Name, Text: t.Text, Bot: t.Bot, To: t.To}
	if t.MinutesAgo > 0 {
		shown.At = caseNow.Add(-time.Duration(t.MinutesAgo) * time.Minute)
	}
	return shown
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

// memoryDay is one day of the bot's memory, Ago days before the case's date: its points, a day hardly anybody
// wrote in, or a day with no memory.
type memoryDay struct {
	Ago     int      `json:"ago"`
	Points  []string `json:"points,omitempty"`
	Quiet   bool     `json:"quiet,omitempty"`
	Missing bool     `json:"missing,omitempty"`
}

// date is the day, counted back from the case's date.
func (d memoryDay) date() time.Time {
	return time.Date(caseNow.Year(), caseNow.Month(), caseNow.Day()-d.Ago, 0, 0, 0, 0, time.UTC)
}

// olderDays are the days a case looked up, as the bot shows them.
func olderDays(days []memoryDay) []chatprompt.DayMemory {
	var out []chatprompt.DayMemory
	for _, d := range days {
		out = append(out, chatprompt.DayMemory{Date: d.date(), Quiet: d.Quiet, Missing: d.Missing, Points: d.Points})
	}
	return out
}

// daysView is the past days of a case as the bot shows them; the memory starts on the oldest one listed.
func daysView(days []memoryDay, mood string) chatprompt.DaysView {
	view := chatprompt.DaysView{Now: caseNow, Mood: mood}
	for _, d := range days {
		date := d.date()
		if view.Since.IsZero() || date.Before(view.Since) {
			view.Since = date
		}
		if d.Missing {
			view.Missing = append(view.Missing, date)
			continue
		}
		view.Days = append(view.Days, chatprompt.DayMemory{Date: date, Quiet: d.Quiet, Points: d.Points})
	}
	return view
}

// checkDays refuses days no memory can hold.
func checkDays(days []memoryDay) error {
	seen := map[int]bool{}
	for _, d := range days {
		switch {
		case d.Ago < 1 || seen[d.Ago]:
			return errors.New("days take each ago once, from 1")
		case d.Missing && (d.Quiet || len(d.Points) > 0), !d.Missing && !d.Quiet && len(d.Points) == 0:
			return errors.New("a day has points, is quiet, or is missing")
		}
		seen[d.Ago] = true
	}
	return nil
}

// testCase is one line of a case file.
type testCase struct {
	ID   string `json:"id"`
	Lang string `json:"lang"`
	// Message is the message to answer. What somebody wrote in several messages is one text joined by " / ",
	// as the bot joins it.
	Message string `json:"message"`
	// Speaker is who wrote it; empty means the usual name of the case's language.
	Speaker string   `json:"speaker,omitempty"`
	History []turn   `json:"history,omitempty"`
	Quote   *turn    `json:"quote,omitempty"`
	Lore    []string `json:"lore,omitempty"`
	// Rules are the group's rules, as the bot stores them (HTML or plain text).
	Rules string   `json:"rules,omitempty"`
	Notes []string `json:"notes,omitempty"`
	// Days, Today (the notes of the running day) and Mood are the bot's daily memory.
	Days []memoryDay `json:"days,omitempty"`
	// Older are the days looked up for the message.
	Older   []memoryDay `json:"older,omitempty"`
	Today   []string    `json:"today,omitempty"`
	Mood    string      `json:"mood,omitempty"`
	Trusted bool        `json:"trusted,omitempty"`
	Tags    []string    `json:"tags,omitempty"`
	Expect  expect      `json:"expect"`
}

func (c testCase) speaker() string { return cmp.Or(c.Speaker, speakerNames[c.Lang]) }

func knownLang(lang string) bool { return lang == "uk" || lang == "en" }

// checkHistory refuses lines no conversation can have.
func checkHistory(history []turn) error {
	last := 0
	for _, line := range history {
		switch {
		case line.Part != "":
			return errors.New("only a quote has a part")
		case line.MinutesAgo < 0, line.MinutesAgo > 0 && last > 0 && line.MinutesAgo > last:
			return errors.New("minutes_ago must not grow from one line to the next")
		case line.MinutesAgo > 0:
			last = line.MinutesAgo
		}
	}
	return nil
}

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
	if err := checkHistory(c.History); err != nil {
		return c, err
	}
	if err := checkDays(c.Older); err != nil {
		return c, err
	}
	if err := checkDays(c.Days); err != nil {
		return c, err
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
