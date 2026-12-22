package featherless

import "encoding/json"

// UsageError is an answer that was billed but gave no text or verdict.
type UsageError struct {
	Err                      error
	input, output, cacheRead int
}

func (e *UsageError) Error() string { return e.Err.Error() }

// Unwrap keeps errors.Is and errors.As working on the cause.
func (e *UsageError) Unwrap() error { return e.Err }

// TokenUsage is the whole prompt (cached part included), the output (reasoning included), the
// cached part, and no cache writes: the API reports none.
func (e *UsageError) TokenUsage() (input, output, cacheRead, cacheWrite int) {
	return e.input, e.output, e.cacheRead, 0
}

// withUsage attaches the usage the answer body reports to err, if it reports any.
func withUsage(body []byte, err error) error {
	var raw completionResponse
	if err == nil || json.Unmarshal(body, &raw) != nil || raw.Usage == nil {
		return err
	}
	u := raw.Usage
	if u.PromptTokens+u.CompletionTokens == 0 {
		return err
	}
	cached := u.CachedTokens
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > 0 {
		cached = u.PromptTokensDetails.CachedTokens
	}
	return &UsageError{Err: err, input: u.PromptTokens, output: u.CompletionTokens, cacheRead: cached}
}
