package engine

// PipelineError locates a validation failure without including query text,
// document values, or provider error messages in the public diagnostics.
type PipelineError struct {
	Reason string
	Stage  int
	cause  error
}

func (e *PipelineError) Error() string { return e.cause.Error() }
func (e *PipelineError) Unwrap() error { return e.cause }
