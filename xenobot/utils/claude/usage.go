package claude

import "encoding/json"

// UsageError is an answer that was billed but gave no text or verdict.
type UsageError struct {
	Err                                  error
	input, output, cacheRead, cacheWrite int
}

func (e *UsageError) Error() string { return e.Err.Error() }

// Unwrap keeps errors.Is and errors.As working on the cause.
func (e *UsageError) Unwrap() error { return e.Err }

// TokenUsage is the whole prompt (cached parts included), the output, and the cached parts.
func (e *UsageError) TokenUsage() (input, output, cacheRead, cacheWrite int) {
	return e.input, e.output, e.cacheRead, e.cacheWrite
}

// withUsage attaches the usage the answer body reports to err, if it reports any.
func withUsage(body []byte, err error) error {
	var raw converseResponse
	if err == nil || json.Unmarshal(body, &raw) != nil || raw.Usage == nil {
		return err
	}
	u := raw.Usage
	if u.InputTokens+u.OutputTokens+u.CacheReadInputTokens+u.CacheCreationInputTokens == 0 {
		return err
	}
	return &UsageError{
		Err: err, input: u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens,
		output: u.OutputTokens, cacheRead: u.CacheReadInputTokens, cacheWrite: u.CacheCreationInputTokens,
	}
}
