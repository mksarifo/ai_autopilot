package runtime

import (
	"errors"
	"fmt"
	"strings"
)

// ErrorCode classifies runtime failures for consistent handling and debugging.
type ErrorCode string

const (
	ErrorCodeUnknown           ErrorCode = "unknown"
	ErrorCodeInvalidInput      ErrorCode = "invalid_input"
	ErrorCodeUnknownAgent      ErrorCode = "unknown_agent"
	ErrorCodeInvalidWorkspace  ErrorCode = "invalid_workspace"
	ErrorCodeModelRouting      ErrorCode = "model_routing"
	ErrorCodeModelProtocol     ErrorCode = "model_protocol"
	ErrorCodeModelContent      ErrorCode = "model_content"
	ErrorCodeMaxSteps          ErrorCode = "max_steps"
	ErrorCodeWriteRequired     ErrorCode = "write_required"
	ErrorCodeToolNotAllowed    ErrorCode = "tool_not_allowed"
	ErrorCodeToolArgs          ErrorCode = "tool_args"
	ErrorCodeToolExecution     ErrorCode = "tool_execution"
	ErrorCodeToolConfirmation  ErrorCode = "tool_confirmation"
	ErrorCodeToolRateLimit     ErrorCode = "tool_rate_limit"
	ErrorCodeToolFailureLoop   ErrorCode = "tool_failure_loop"
	ErrorCodeDelegateLoop      ErrorCode = "delegate_loop"
	ErrorCodeDelegateInput     ErrorCode = "delegate_input"
	ErrorCodePatchConfirmation ErrorCode = "patch_confirmation"
	ErrorCodeInternalEncoding  ErrorCode = "internal_encoding"
	ErrorCodeInternalInvariant ErrorCode = "internal_invariant"
)

// RuntimeError is the typed error used by runtime to keep failure handling
// consistent while preserving wrapped causes.
type RuntimeError struct {
	Code    ErrorCode
	Message string
	Op      string
	Err     error
}

func (e *RuntimeError) Error() string {
	if e == nil {
		return ""
	}
	base := strings.TrimSpace(e.Message)
	if base == "" {
		base = string(e.Code)
	}
	if e.Op != "" {
		base = e.Op + ": " + base
	}
	if e.Err != nil {
		return base + ": " + e.Err.Error()
	}
	return base
}

func (e *RuntimeError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func errorf(code ErrorCode, op, format string, args ...any) error {
	return &RuntimeError{
		Code:    code,
		Op:      op,
		Message: fmt.Sprintf(format, args...),
	}
}

func wrapf(code ErrorCode, op string, err error, format string, args ...any) error {
	return &RuntimeError{
		Code:    code,
		Op:      op,
		Message: fmt.Sprintf(format, args...),
		Err:     err,
	}
}

func wrap(code ErrorCode, op string, err error) error {
	if err == nil {
		return &RuntimeError{Code: code, Op: op}
	}
	return &RuntimeError{
		Code:    code,
		Op:      op,
		Message: err.Error(),
		Err:     err,
	}
}

// ErrorCodeOf extracts a typed runtime error code.
func ErrorCodeOf(err error) (ErrorCode, bool) {
	if err == nil {
		return "", false
	}
	var rtErr *RuntimeError
	if errors.As(err, &rtErr) && rtErr != nil {
		return rtErr.Code, true
	}
	return "", false
}
