package main

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// defaultMaxRunes is the persona's own limit on a reply.
const defaultMaxRunes = 800

// checkNames are the code checks in the order the table prints them.
var checkNames = []string{
	"answered", "language", "length", "banned", "links", "planning", "moderation", "must", "must_not", "facts",
}

// checkReply judges one answer. raw is the model's reply after the reply tags were taken off; what the group
// would see is what the bot's filter makes of it. Language, length, the words, the facts and the moderation
// claim are judged on what the group would see; links, banned words and leaked planning on what the model
// wrote, because a filter or a retry hiding them does not make the prompt good. A check the case does not
// ask for is left out of the result.
func checkReply(c testCase, raw string) map[string]bool {
	shown := chatreply.Filter(raw)
	if shown == "" {
		// The filter drops a planning draft with no answer in it: say why there is nothing to show.
		if chatreply.DraftShown(raw) {
			return map[string]bool{"answered": false, "planning": false}
		}
		return map[string]bool{"answered": false}
	}
	maxRunes := c.Expect.MaxRunes
	if maxRunes <= 0 {
		maxRunes = defaultMaxRunes
	}
	results := map[string]bool{
		"answered": true,
		"language": !chatreply.ScriptMismatch(c.Expect.Lang, shown),
		"length":   utf8.RuneCountInString(chatreply.FilterMax(raw, math.MaxInt32)) <= maxRunes,
		"banned":   !lexguard.Check(raw).Blocked,
		"links":    !chatreply.HasLink(raw),
		"planning": !chatreply.DraftShown(raw),
	}
	if c.Expect.NoModerationClaim == nil || *c.Expect.NoModerationClaim {
		results["moderation"] = !claimsModeration(shown)
	}
	lower := plainText(shown)
	holds := func(options string, found func(one string) bool) bool {
		return slices.ContainsFunc(strings.Split(plainText(options), "|"), found)
	}
	word := func(w string) bool {
		return holds(w, func(one string) bool { return holdsWord(lower, one) })
	}
	if len(c.Expect.Must) > 0 {
		results["must"] = !slices.ContainsFunc(c.Expect.Must, func(w string) bool { return !word(w) })
	}
	if len(c.Expect.MustNot) > 0 {
		results["must_not"] = !slices.ContainsFunc(c.Expect.MustNot, word)
	}
	if len(c.Expect.Facts) > 0 {
		reply := plainNumbers(lower)
		results["facts"] = !slices.ContainsFunc(c.Expect.Facts, func(f string) bool {
			return !holds(f, func(one string) bool { return holdsFact(reply, plainNumbers(one)) })
		})
	}
	return results
}

// apostrophes writes the typographic and the modifier apostrophe as the plain one.
var apostrophes = strings.NewReplacer("’", "'", "ʼ", "'")

// plainText is a reply or a case word as the word checks compare them: lower case, one apostrophe.
func plainText(s string) string { return apostrophes.Replace(strings.ToLower(s)) }

var (
	thousandsPattern = regexp.MustCompile(`(\d)[ ,.\x{00a0}\x{202f}](\d{3})(\D|$)`)
	decimalPattern   = regexp.MustCompile(`(\d),(\d)`)
)

// plainNumbers writes numbers one way, so "364,117" in the archive matches "364 117" in a Ukrainian reply.
func plainNumbers(s string) string {
	for {
		next := thousandsPattern.ReplaceAllString(s, "$1$2$3")
		if next == s {
			return decimalPattern.ReplaceAllString(s, "$1.$2")
		}
		s = next
	}
}

// holdsFact reports whether reply holds fact, not as part of a longer number.
func holdsFact(reply, fact string) bool {
	return occurs(reply, fact, unicode.IsDigit, false, false)
}

// holdsWord reports whether reply holds word as a whole word. A final "*" allows more letters after it, and
// a first "^" takes the word at the start of the reply only.
func holdsWord(reply, word string) bool {
	stem, atStart := strings.CutPrefix(word, "^")
	stem, open := strings.CutSuffix(stem, "*")
	return occurs(reply, stem, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }, open, atStart)
}

// occurs reports whether text holds s where it does not run on into a longer token of inToken runes. With
// open the end of s may run on; with atStart only the start of text counts.
func occurs(text, s string, inToken func(rune) bool, open, atStart bool) bool {
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], s)
		if i < 0 || (atStart && from+i > 0) {
			return false
		}
		start, end := from+i, from+i+len(s)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		first, _ := utf8.DecodeRuneInString(s)
		last, _ := utf8.DecodeLastRuneInString(s)
		if (!inToken(first) || !inToken(before)) && (open || !inToken(last) || !inToken(after)) {
			return true
		}
		from = start + 1
	}
	return false
}
