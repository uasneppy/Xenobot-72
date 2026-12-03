package lexguard

import "strings"

type hit struct {
	Category  Category
	Tier      Tier
	RuleIndex int
}

// Check evaluates text against all 12 lexical categories and bypass defenses,
// fast-failing on the first unexcused violation with a zero-PII Result.
func Check(text string) Result {
	if strings.TrimSpace(text) == "" {
		return Result{}
	}
	sc := getScratch()
	defer putScratch(sc)
	views := buildViewsWithScratch(text, sc)
	if res, ok := engine.matchViews(&views); ok {
		return res
	}
	return Result{}
}

// CheckAny evaluates each string in texts and returns the first blocked Result,
// or a zero Result if none are blocked.
func CheckAny(texts ...string) Result {
	for _, text := range texts {
		if res := Check(text); res.Blocked {
			return res
		}
	}
	return Result{}
}

// inspectAll is a package-internal diagnostic helper that collects every hit
// without fast-failing, used by tests to verify rule attribution.
func inspectAll(text string) []hit {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	views := buildViews(text)
	return engine.inspectViews(&views)
}
