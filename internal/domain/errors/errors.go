// Package errors defines framework-independent domain error types and codes.
package errors

import (
	stderrors "errors"
	"fmt"
)

// Code classifies a domain error independent of transport protocols.
type Code string

const (
	CodeInvalidArgument    Code = "INVALID_ARGUMENT"
	CodeNotFound           Code = "NOT_FOUND"
	CodeAlreadyExists      Code = "ALREADY_EXISTS"
	CodeAborted            Code = "ABORTED"
	CodeFailedPrecondition Code = "FAILED_PRECONDITION"
	CodeResourceExhausted  Code = "RESOURCE_EXHAUSTED"
	CodeDataLoss           Code = "DATA_LOSS"
	CodeUnavailable        Code = "UNAVAILABLE"
	CodeInternal           Code = "INTERNAL"
)

// Machine-readable error reasons mapped 1-to-1 by transport layers.
const (
	ReasonInvalidArgument    = "INVALID_ARGUMENT"
	ReasonInvalidAgentID     = "INVALID_AGENT_ID"
	ReasonInvalidSystemName  = "INVALID_SYSTEM_NAME"
	ReasonInvalidModel       = "INVALID_MODEL"
	ReasonInvalidPageLimit   = "INVALID_PAGE_LIMIT"
	ReasonConfigInvalid      = "CONFIG_INVALID"
	ReasonModelUnavailable   = "MODEL_UNAVAILABLE"
	ReasonInvalidPatch       = "INVALID_PATCH"
	ReasonAgentNotFound      = "AGENT_NOT_FOUND"
	ReasonNotFound           = "NOT_FOUND"
	ReasonAgentExists        = "AGENT_EXISTS"
	ReasonStaleVersion       = "STALE_VERSION"
	ReasonVersionLimit       = "VERSION_LIMIT"
	ReasonFailedPrecondition = "FAILED_PRECONDITION"
	ReasonDataCorrupt        = "DATA_CORRUPT"
	ReasonStorageUnavailable = "STORAGE_UNAVAILABLE"
	ReasonInternal           = "INTERNAL"
)

// Error represents a domain error with a canonical code, machine-readable reason,
// safe client-facing message, and optional wrapped cause.
type Error struct {
	Code    Code
	Reason  string
	Message string
	err     error
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	code := e.Code
	if code == "" {
		code = CodeInternal
	}
	if e.Reason != "" && e.err != nil {
		return fmt.Sprintf("%s (%s): %s: %v", code, e.Reason, e.Message, e.err)
	}
	if e.Reason != "" {
		return fmt.Sprintf("%s (%s): %s", code, e.Reason, e.Message)
	}
	if e.err != nil {
		return fmt.Sprintf("%s: %s: %v", code, e.Message, e.err)
	}
	return fmt.Sprintf("%s: %s", code, e.Message)
}

// Unwrap returns the underlying wrapped error, if any.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

// Wrap constructs a domain error wrapping an underlying cause.
func Wrap(code Code, reason, message string, err error) *Error {
	if code == "" {
		code = CodeInternal
	}
	return &Error{
		Code:    code,
		Reason:  reason,
		Message: message,
		err:     err,
	}
}

// InvalidArgument returns a CodeInvalidArgument domain error.
func InvalidArgument(reason, message string) *Error {
	return &Error{Code: CodeInvalidArgument, Reason: reason, Message: message}
}

// NotFound returns a CodeNotFound domain error.
func NotFound(reason, message string) *Error {
	return &Error{Code: CodeNotFound, Reason: reason, Message: message}
}

// AlreadyExists returns a CodeAlreadyExists domain error.
func AlreadyExists(reason, message string) *Error {
	return &Error{Code: CodeAlreadyExists, Reason: reason, Message: message}
}

// Aborted returns a CodeAborted domain error.
func Aborted(reason, message string) *Error {
	return &Error{Code: CodeAborted, Reason: reason, Message: message}
}

// FailedPrecondition returns a CodeFailedPrecondition domain error.
func FailedPrecondition(reason, message string) *Error {
	return &Error{Code: CodeFailedPrecondition, Reason: reason, Message: message}
}

// ResourceExhausted returns a CodeResourceExhausted domain error.
func ResourceExhausted(reason, message string) *Error {
	return &Error{Code: CodeResourceExhausted, Reason: reason, Message: message}
}

// DataLoss returns a CodeDataLoss domain error.
func DataLoss(reason, message string) *Error {
	return &Error{Code: CodeDataLoss, Reason: reason, Message: message}
}

// Unavailable returns a CodeUnavailable domain error.
func Unavailable(reason, message string) *Error {
	return &Error{Code: CodeUnavailable, Reason: reason, Message: message}
}

// Internal returns a CodeInternal domain error.
func Internal(reason, message string) *Error {
	return &Error{Code: CodeInternal, Reason: reason, Message: message}
}

// CodeOf extracts the domain Code from err. It returns "" for nil errors and
// CodeInternal for non-nil errors that are not domain *Error values.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	var domErr *Error
	if stderrors.As(err, &domErr) && domErr.Code != "" {
		return domErr.Code
	}
	return CodeInternal
}

// IsCode reports whether err carries the specified domain Code.
func IsCode(err error, code Code) bool {
	if err == nil {
		return false
	}
	return CodeOf(err) == code
}

// ReasonOf extracts the machine-readable Reason from err. It returns "" for nil
// errors and ReasonInternal for non-domain errors or errors with an empty reason.
func ReasonOf(err error) string {
	if err == nil {
		return ""
	}
	var domErr *Error
	if stderrors.As(err, &domErr) && domErr.Reason != "" {
		return domErr.Reason
	}
	return ReasonInternal
}
