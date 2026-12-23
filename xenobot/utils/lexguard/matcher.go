package lexguard

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/cloudflare/ahocorasick"
)

type ruleEntry struct {
	Pattern        string
	Category       Category
	Tier           Tier
	SafeCheck      bool
	HardcoreRepeat bool
}

type maskedSpec struct {
	Pattern  *regexp.Regexp
	Category Category
	Tier     Tier
}

type matcherEngine struct {
	masterAC        *ahocorasick.Matcher
	hardcoreAC      *ahocorasick.Matcher
	ruleMeta        []ruleEntry
	hardcoreMeta    []ruleEntry
	masked          []*maskedSpec
	safeWords       map[string]struct{}
	safePrefixBytes [][]byte
	ordinary        ordinaryEngine
}

var engine matcherEngine

func init() {
	engine = compileEngine(
		buildLexiconRules(),
		buildMaskedSpecs(),
		buildSafeWords(),
		safePrefixes,
	)
	engine.ordinary = buildOrdinary()
}

func compileEngine(rules []ruleEntry, masked []*maskedSpec, safeWords map[string]struct{}, safePrefixes []string) matcherEngine {
	prefixBytes := make([][]byte, len(safePrefixes))
	for i, p := range safePrefixes {
		prefixBytes[i] = []byte(p)
	}
	eng := matcherEngine{
		masked:          masked,
		safeWords:       safeWords,
		safePrefixBytes: prefixBytes,
	}

	if len(rules) > 0 {
		seen := make(map[string]int, len(rules))
		eng.ruleMeta = make([]ruleEntry, 0, len(rules))
		for _, r := range rules {
			pat := normalizePattern(r.Pattern)
			if pat == "" {
				continue
			}
			if idx, ok := seen[pat]; ok {
				if r.HardcoreRepeat {
					eng.ruleMeta[idx].HardcoreRepeat = true
				}
				if r.SafeCheck {
					eng.ruleMeta[idx].SafeCheck = true
				}
				continue
			}
			r.Pattern = pat
			seen[pat] = len(eng.ruleMeta)
			eng.ruleMeta = append(eng.ruleMeta, r)
		}

		masterPatterns := make([]string, len(eng.ruleMeta))
		var hardcorePatterns []string
		for i, r := range eng.ruleMeta {
			masterPatterns[i] = r.Pattern
			if r.HardcoreRepeat {
				hardcorePatterns = append(hardcorePatterns, r.Pattern)
				eng.hardcoreMeta = append(eng.hardcoreMeta, r)
			}
		}

		if len(masterPatterns) > 0 {
			eng.masterAC = ahocorasick.NewStringMatcher(masterPatterns)
		}
		if len(hardcorePatterns) > 0 {
			eng.hardcoreAC = ahocorasick.NewStringMatcher(hardcorePatterns)
		}
	}

	return eng
}

// matchViews checks all normalized views and suspicious tokens in priority order,
// fast-failing on the first unexcused violation.
func (e *matcherEngine) matchViews(views *normalizedViews) (Result, bool) {
	res, _, ok := e.evalViews(views, false)
	return res, ok
}

func (e *matcherEngine) inspectViews(views *normalizedViews) []hit {
	_, hits, _ := e.evalViews(views, true)
	return hits
}

func (e *matcherEngine) evalViews(views *normalizedViews, collectAll bool) (Result, []hit, bool) {
	stages := [...]struct {
		ac   *ahocorasick.Matcher
		meta []ruleEntry
		buf  []byte
	}{
		{e.masterAC, e.ruleMeta, views.viewA},
		{e.masterAC, e.ruleMeta, views.viewB},
		{e.masterAC, e.ruleMeta, views.viewC},
		{e.masterAC, e.ruleMeta, views.viewCDouble},
		{e.hardcoreAC, e.hardcoreMeta, views.viewCHardcore},
	}

	var out []hit
	for _, st := range stages {
		var res Result
		var ok bool
		res, out, ok = e.scanBuffer(st.ac, st.meta, st.buf, collectAll, out)
		if ok {
			return res, nil, true
		}
	}
	return e.scanMaskedTokens(views.suspicious, collectAll, out)
}

// scanBuffer runs Stage-1 zero-alloc Contains before Stage-2 MatchThreadSafe
// metadata lookup and the check for safe and ordinary words. Never calls (*Matcher).Match.
func (e *matcherEngine) scanBuffer(ac *ahocorasick.Matcher, meta []ruleEntry, buf []byte, collectAll bool, out []hit) (Result, []hit, bool) {
	if ac == nil || len(meta) == 0 || len(buf) == 0 {
		return Result{}, out, false
	}
	if !ac.Contains(buf) {
		return Result{}, out, false
	}

	hits := ac.MatchThreadSafe(buf)
	for _, idx := range hits {
		if idx < 0 || idx >= len(meta) {
			continue
		}
		entry := meta[idx]
		if !e.hasUnsafeMatchingToken(buf, entry) {
			continue
		}
		if !collectAll {
			return Result{
				Blocked:  true,
				Category: entry.Category,
				Tier:     entry.Tier,
			}, nil, true
		}
		out = append(out, hit{
			Category:  entry.Category,
			Tier:      entry.Tier,
			RuleIndex: idx,
		})
	}
	return Result{}, out, false
}

func (e *matcherEngine) scanMaskedTokens(tokens []string, collectAll bool, out []hit) (Result, []hit, bool) {
	if len(tokens) == 0 || len(e.masked) == 0 {
		return Result{}, out, false
	}
	for _, tok := range tokens {
		cand := strings.TrimLeft(tok, "@")
		if cand == "" || isGluedPlace(cand) || e.isSafeToken([]byte(cand)) {
			continue
		}
		for i, spec := range e.masked {
			if !spec.Pattern.MatchString(cand) {
				continue
			}
			if !collectAll {
				return Result{
					Blocked:  true,
					Category: spec.Category,
					Tier:     spec.Tier,
				}, nil, true
			}
			out = append(out, hit{
				Category:  spec.Category,
				Tier:      spec.Tier,
				RuleIndex: -1 - i,
			})
		}
	}
	return Result{}, out, false
}

// hasUnsafeMatchingToken scans every match of meta.Pattern in space-padded buf and
// returns true if at least one matching token is excused neither by safeWords/safePrefixes
// (for a rule with SafeCheck) nor by the ordinary words of ordinary.go.
func (e *matcherEngine) hasUnsafeMatchingToken(buf []byte, meta ruleEntry) bool {
	pat := []byte(meta.Pattern)
	if len(pat) == 0 {
		return false
	}

	leadSpaces := 0
	for leadSpaces < len(pat) && pat[leadSpaces] == ' ' {
		leadSpaces++
	}
	trailSpaces := 0
	for trailSpaces < len(pat)-leadSpaces && pat[len(pat)-1-trailSpaces] == ' ' {
		trailSpaces++
	}

	offset := 0
	for offset <= len(buf)-len(pat) {
		rel := bytes.Index(buf[offset:], pat)
		if rel < 0 {
			break
		}
		pos := offset + rel
		tokStart := pos + leadSpaces
		for tokStart > 0 && buf[tokStart-1] != ' ' {
			tokStart--
		}
		tokEnd := pos + len(pat) - trailSpaces
		for tokEnd < len(buf) && buf[tokEnd] != ' ' {
			tokEnd++
		}
		if tokStart < tokEnd && (!meta.SafeCheck || !e.isSafeToken(buf[tokStart:tokEnd])) && !e.ordinary.excuses(buf, tokStart, tokEnd) {
			return true
		}
		offset = pos + 1
	}
	return false
}

func (e *matcherEngine) isSafeToken(tok []byte) bool {
	if len(tok) == 0 {
		return false
	}
	if len(e.safeWords) > 0 {
		if _, ok := e.safeWords[string(tok)]; ok {
			return true
		}
	}
	for _, prefix := range e.safePrefixBytes {
		if bytes.HasPrefix(tok, prefix) {
			return true
		}
	}
	return false
}
