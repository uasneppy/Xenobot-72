package gemini

import "encoding/json"

// UsageError is an answer that was billed but gave no text.
type UsageError struct {
	Err                      error
	input, output, cacheRead int
}

func (e *UsageError) Error() string { return e.Err.Error() }

// Unwrap keeps errors.Is and errors.As working on the cause.
func (e *UsageError) Unwrap() error { return e.Err }

// TokenUsage is the whole prompt (cached part included), the output (thinking included), the
// cached part, and no cache writes.
func (e *UsageError) TokenUsage() (input, output, cacheRead, cacheWrite int) {
	return e.input, e.output, e.cacheRead, 0
}

// withUsage attaches the usage the answer body reports to err, if it reports any.
func withUsage(body []byte, err error) error {
	var raw responseBody
	if err == nil || json.Unmarshal(body, &raw) != nil || raw.UsageMetadata == nil {
		return err
	}
	u := raw.UsageMetadata
	output := u.CandidatesTokenCount + u.ThoughtsTokenCount
	if u.PromptTokenCount+output == 0 {
		return err
	}
	return &UsageError{Err: err, input: u.PromptTokenCount, output: output, cacheRead: u.CachedContentTokenCount}
}
