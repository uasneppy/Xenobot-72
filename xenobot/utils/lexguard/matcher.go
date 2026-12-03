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
		buildLexiconRules(),
		buildMaskedSpecs(),
		buildSafeWords(),
		safePrefixes,
	)
}

func compileEngine(rules []ruleEntry, masked []*maskedSpec, safeWords map[string]struct{}, safePrefixes []string) matcherEngine {
	eng := matcherEngine{
		masked:       masked,
		safeWords:    safeWords,
		safePrefixes: safePrefixes,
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
		if !verifySafe || !entry.SafeCheck || e.hasUnsafeMatchingToken(buf, entry) {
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
		if !verifySafe || !entry.SafeCheck || e.hasUnsafeMatchingToken(buf, entry) {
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
		cand := strings.TrimLeft(tok, "@")
		if cand == "" || e.isSafeToken([]byte(cand)) {
			continue
		}
		for _, spec := range e.masked {
			if spec.Pattern.MatchString(cand) {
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
		cand := strings.TrimLeft(tok, "@")
		if cand == "" || e.isSafeToken([]byte(cand)) {
			continue
		}
		for i, spec := range e.masked {
			if spec.Pattern.MatchString(cand) {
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

// hasUnsafeMatchingToken scans every match of meta.Pattern in space-padded buf and
// returns true if at least one matching token is not excused by safeWords/safePrefixes.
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
