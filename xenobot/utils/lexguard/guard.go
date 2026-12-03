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
	buf := tracerPadBuffer(text)
	if res, ok := engine.matchBuffer(engine.masterAC, engine.ruleMeta, buf, true); ok {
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
	buf := tracerPadBuffer(text)
	return engine.inspectBuffer(engine.masterAC, engine.ruleMeta, buf, true, nil)
}

func tracerPadBuffer(text string) []byte {
	lower := strings.ToLower(strings.TrimSpace(text))
	buf := make([]byte, 0, len(lower)+2)
	buf = append(buf, ' ')
	buf = append(buf, lower...)
	buf = append(buf, ' ')
	return buf
}
