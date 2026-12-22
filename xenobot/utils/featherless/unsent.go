package featherless

// notSentError marks an error returned before any request left the client.
type notSentError struct{ error }

// NotSent reports that nothing was sent.
func (notSentError) NotSent() bool { return true }

// Unwrap keeps errors.Is and errors.As working on the cause.
func (e notSentError) Unwrap() error { return e.error }

func notSent(err error) error { return notSentError{err} }
