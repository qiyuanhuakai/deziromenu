package model

import "fmt"

// ErrorCode identifies stable machine-readable error categories per Spec §13.2.
type ErrorCode string

const (
	ErrBackendUnavailable   ErrorCode = "BACKEND_UNAVAILABLE"
	ErrProtocolMismatch     ErrorCode = "PROTOCOL_MISMATCH"
	ErrInvalidQuery         ErrorCode = "INVALID_QUERY"
	ErrUnsupportedFilter    ErrorCode = "UNSUPPORTED_FILTER"
	ErrQueryTooBroad        ErrorCode = "QUERY_TOO_BROAD"
	ErrSourceOffline        ErrorCode = "SOURCE_OFFLINE"
	ErrPermissionDenied     ErrorCode = "PERMISSION_DENIED"
	ErrIndexBuilding        ErrorCode = "INDEX_BUILDING"
	ErrIndexCorrupt         ErrorCode = "INDEX_CORRUPT"
	ErrCursorExpired        ErrorCode = "CURSOR_EXPIRED"
	ErrCancelled            ErrorCode = "CANCELLED"
	ErrDeadlineExceeded     ErrorCode = "DEADLINE_EXCEEDED"
	ErrContentNotConfigured ErrorCode = "CONTENT_NOT_CONFIGURED"
	ErrFormatUnsupported    ErrorCode = "FORMAT_UNSUPPORTED"
	ErrEncodingUnsupported  ErrorCode = "ENCODING_UNSUPPORTED"
	ErrContentStale         ErrorCode = "CONTENT_STALE"
	ErrContentNotLocal      ErrorCode = "CONTENT_NOT_LOCAL"
	ErrBudgetExceeded       ErrorCode = "BUDGET_EXCEEDED"
	ErrTargetMissing        ErrorCode = "TARGET_MISSING"
	ErrActionUnsupported    ErrorCode = "ACTION_UNSUPPORTED"
	ErrLaunchFailed         ErrorCode = "LAUNCH_FAILED"
	ErrQueueFull            ErrorCode = "QUEUE_FULL"
	ErrRateLimited          ErrorCode = "RATE_LIMITED"
	ErrConflict             ErrorCode = "CONFLICT"
	ErrNotFound             ErrorCode = "NOT_FOUND"
	ErrOwnerExit            ErrorCode = "OWNER_EXIT"
	ErrInternal             ErrorCode = "INTERNAL_ERROR"
)

// AppError is a structured error returned across IPC, query parsing, extraction, and AppCore.
type AppError struct {
	Code      ErrorCode      `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details,omitempty"`
	Offset    *int           `json:"offset,omitempty"`
	Retryable bool           `json:"retryable,omitempty"`
}

// Error implements the error interface.
func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	if e.Offset != nil {
		return fmt.Sprintf("%s (at offset %d): %s", e.Code, *e.Offset, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewError creates a new AppError.
func NewError(code ErrorCode, msg string) *AppError {
	return &AppError{Code: code, Message: msg}
}

// NewOffsetError creates a new AppError pointing to a character offset in user input.
func NewOffsetError(code ErrorCode, offset int, msg string) *AppError {
	o := offset
	return &AppError{Code: code, Message: msg, Offset: &o}
}
