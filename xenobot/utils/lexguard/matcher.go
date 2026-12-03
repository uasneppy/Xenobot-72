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
	masterAC     *ahocorasick.Matcher
	hardcoreAC   *ahocorasick.Matcher
	ruleMeta     []ruleEntry
	hardcoreMeta []ruleEntry
	masked       []*maskedSpec
	safeWords    map[string]struct{}
	safePrefixes []string
}

var engine matcherEngine

func init() {
	engine = compileEngine(
		tracerRules(),
		nil,
		nil,
		nil,
	)
}

// tracerRules seeds a minimal end-to-end rule set for the leaf tracer slice.
// Plan 02 replaces these with the full 12-category lexicon in lexicon_data.go.
func tracerRules() []ruleEntry {
	return []ruleEntry{
		{Pattern: " хуй", Category: CategoryProfanity, Tier: TierA, HardcoreRepeat: true},
		{Pattern: " пизд", Category: CategoryProfanity, Tier: TierA, HardcoreRepeat: true},
		{Pattern: " shit ", Category: CategoryEnglishProfanity, Tier: TierB},
		{Pattern: " hui ", Category: CategoryEvasionEuphemism, Tier: TierB},
		{Pattern: " suka blyat ", Category: CategoryEvasionEuphemism, Tier: TierC},
	}
}

func compileEngine(rules []ruleEntry, masked []*maskedSpec, safeWords map[string]struct{}, safePrefixes []string) matcherEngine {
	eng := matcherEngine{
		masked:       masked,
		safeWords:    safeWords,
		safePrefixes: safePrefixes,
	}

	if len(rules) > 0 {
		masterPatterns := make([]string, 0, len(rules))
		eng.ruleMeta = make([]ruleEntry, 0, len(rules))

		var hardcorePatterns []string
		for _, r := range rules {
			if r.Pattern == "" {
				continue
			}
			masterPatterns = append(masterPatterns, r.Pattern)
			eng.ruleMeta = append(eng.ruleMeta, r)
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
func (e *matcherEngine) matchViews(views normalizedViews) (Result, bool) {
	if res, ok := e.matchBuffer(e.masterAC, e.ruleMeta, views.viewA, true); ok {
		return res, true
	}
	if res, ok := e.matchBuffer(e.masterAC, e.ruleMeta, views.viewB, true); ok {
		return res, true
	}
	if res, ok := e.matchBuffer(e.masterAC, e.ruleMeta, views.viewC, true); ok {
		return res, true
	}
	if res, ok := e.matchBuffer(e.masterAC, e.ruleMeta, views.viewCDouble, true); ok {
		return res, true
	}
	if res, ok := e.matchBuffer(e.hardcoreAC, e.hardcoreMeta, views.viewCHardcore, true); ok {
		return res, true
	}
	return e.matchMaskedTokens(views.suspicious)
}

func (e *matcherEngine) inspectViews(views normalizedViews) []hit {
	var out []hit
	out = e.inspectBuffer(e.masterAC, e.ruleMeta, views.viewA, true, out)
	out = e.inspectBuffer(e.masterAC, e.ruleMeta, views.viewB, true, out)
	out = e.inspectBuffer(e.masterAC, e.ruleMeta, views.viewC, true, out)
	out = e.inspectBuffer(e.masterAC, e.ruleMeta, views.viewCDouble, true, out)
	out = e.inspectBuffer(e.hardcoreAC, e.hardcoreMeta, views.viewCHardcore, true, out)
	out = e.inspectMaskedTokens(views.suspicious, out)
	return out
}

// matchBuffer runs Stage-1 zero-alloc Contains before Stage-2 MatchThreadSafe
// metadata lookup and safe-word verification. Never calls (*Matcher).Match.
func (e *matcherEngine) matchBuffer(ac *ahocorasick.Matcher, meta []ruleEntry, buf []byte, verifySafe bool) (Result, bool) {
	if ac == nil || len(meta) == 0 || len(buf) == 0 {
		return Result{}, false
	}
	if !ac.Contains(buf) {
		return Result{}, false
	}

	hits := ac.MatchThreadSafe(buf)
	for _, idx := range hits {
		if idx < 0 || idx >= len(meta) {
			continue
		}
		entry := meta[idx]
		if !verifySafe || !entry.SafeCheck || e.hasUnsafeOccurrence(buf, entry.Pattern) {
			return Result{
				Blocked:  true,
				Category: entry.Category,
				Tier:     entry.Tier,
			}, true
		}
	}
	return Result{}, false
}

func (e *matcherEngine) inspectBuffer(ac *ahocorasick.Matcher, meta []ruleEntry, buf []byte, verifySafe bool, out []hit) []hit {
	if ac == nil || len(meta) == 0 || len(buf) == 0 {
		return out
	}
	if !ac.Contains(buf) {
		return out
	}

	hits := ac.MatchThreadSafe(buf)
	for _, idx := range hits {
		if idx < 0 || idx >= len(meta) {
			continue
		}
		entry := meta[idx]
		if !verifySafe || !entry.SafeCheck || e.hasUnsafeOccurrence(buf, entry.Pattern) {
			out = append(out, hit{
				Category:  entry.Category,
				Tier:      entry.Tier,
				RuleIndex: idx,
			})
		}
	}
	return out
}

func (e *matcherEngine) matchMaskedTokens(tokens []string) (Result, bool) {
	if len(tokens) == 0 || len(e.masked) == 0 {
		return Result{}, false
	}
	for _, tok := range tokens {
		if e.isSafeToken([]byte(tok)) {
			continue
		}
		for _, spec := range e.masked {
			if spec.Pattern.MatchString(tok) {
				return Result{
					Blocked:  true,
					Category: spec.Category,
					Tier:     spec.Tier,
				}, true
			}
		}
	}
	return Result{}, false
}

func (e *matcherEngine) inspectMaskedTokens(tokens []string, out []hit) []hit {
	if len(tokens) == 0 || len(e.masked) == 0 {
		return out
	}
	for _, tok := range tokens {
		if e.isSafeToken([]byte(tok)) {
			continue
		}
		for i, spec := range e.masked {
			if spec.Pattern.MatchString(tok) {
				out = append(out, hit{
					Category:  spec.Category,
					Tier:      spec.Tier,
					RuleIndex: -1 - i,
				})
			}
		}
	}
	return out
}

// hasUnsafeOccurrence scans every match of pattern in space-padded buf and
// returns true if at least one matching token is not excused by safeWords/safePrefixes.
func (e *matcherEngine) hasUnsafeOccurrence(buf []byte, pattern string) bool {
	pat := []byte(pattern)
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
		if tokStart < tokEnd && !e.isSafeToken(buf[tokStart:tokEnd]) {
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
	for _, prefix := range e.safePrefixes {
		if strings.HasPrefix(string(tok), prefix) {
			return true
		}
	}
	return false
}
