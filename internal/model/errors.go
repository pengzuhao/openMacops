package model

import "errors"

var (
	// ErrNotAvailable indicates a required tool or local daemon is missing or stopped.
	ErrNotAvailable = errors.New("resource or runtime not available")
	// ErrPermissionDenied indicates the operation requires elevated privileges.
	ErrPermissionDenied = errors.New("permission denied")
	// ErrProtectedProcess indicates a target PID or process is protected by the safety denylist.
	ErrProtectedProcess = errors.New("protected system process")
	// ErrNotFound indicates the requested port, process, tunnel, container, or service was not found.
	ErrNotFound = errors.New("target not found")
	// ErrInvalidInput indicates invalid user-supplied arguments or options.
	ErrInvalidInput = errors.New("invalid input")
	// ErrConflict indicates a local port or resource conflict.
	ErrConflict = errors.New("resource conflict")
	// ErrConfirmationRequired indicates a destructive action (such as SIGKILL) requires explicit confirmation.
	ErrConfirmationRequired = errors.New("explicit confirmation required")
)

// ErrorCode returns a stable machine-readable error code for JSON CLI responses.
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNotAvailable):
		return "not_available"
	case errors.Is(err, ErrPermissionDenied):
		return "permission_denied"
	case errors.Is(err, ErrProtectedProcess):
		return "protected_process"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrInvalidInput):
		return "invalid_input"
	case errors.Is(err, ErrConflict):
		return "conflict"
	case errors.Is(err, ErrConfirmationRequired):
		return "confirmation_required"
	default:
		return "internal_error"
	}
}
