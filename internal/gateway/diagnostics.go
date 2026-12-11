package gateway

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/Hexcss/mongo-looker-connector/internal/diagnostic"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
)

var pipelineMessages = map[string]string{
	"pipeline_size":   "Shorten the pipeline to at most 32 KiB.",
	"pipeline_shape":  "Enter the pipeline as a JSON array of stages.",
	"stage_count":     "Use at most 32 stages in the pipeline.",
	"stage_depth":     "Reduce nesting to at most 32 levels.",
	"stage_value":     "Check the operators, key names and values in this stage.",
	"invalid_stage":   "Use one supported read-only stage and check its arguments.",
	"reference_limit": "Use cross-database reference collections with at most 512 documents and 1 MiB in total.",
}

func pipelineFailure(w http.ResponseWriter, err error) bool {
	var e *engine.PipelineError
	if !errors.As(err, &e) {
		return false
	}
	message, ok := pipelineMessages[e.Reason]
	if !ok {
		return false
	}
	status, code := http.StatusBadRequest, "invalid_request"
	if errors.Is(err, engine.ErrLimit) {
		status, code = http.StatusRequestEntityTooLarge, "limit_exceeded"
	}
	if e.Stage > 0 {
		message = fmt.Sprintf("Stage %d. %s", e.Stage, message)
	}
	diagnostic.Fail(w, status, code, message, e.Reason, e.Stage)
	return true
}
