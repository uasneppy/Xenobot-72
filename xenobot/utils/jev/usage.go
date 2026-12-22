package jev

// UsageError is a billed answer that carried no usable decision.
type UsageError struct {
	Err           error
	input, output int
}

func (e *UsageError) Error() string { return e.Err.Error() }

// Unwrap keeps errors.Is and errors.As working on the cause.
func (e *UsageError) Unwrap() error { return e.Err }

// TokenUsage is the input and output the answer reports; TypeSafe reports no cache counts.
func (e *UsageError) TokenUsage() (input, output, cacheRead, cacheWrite int) {
	return e.input, e.output, 0, 0
}
