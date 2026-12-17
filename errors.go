package astronode

import (
	"encoding/json"
	"fmt"
	"time"
)

// APIError is a non-2xx response. Responses that carry the standard error
// envelope {"request_id", "error": {"code", "message", "details"}} fill every
// field; anything else gets Code "HTTP_<status>" and the start of the body as
// Message. Switch on Code, never on the human Message.
//
//	var apiErr *astronode.APIError
//	if errors.As(err, &apiErr) && apiErr.IsRateLimited() { ... }
type APIError struct {
	Status    int
	Code      string
	Message   string
	RequestID string
	// Details is the envelope's error.details, undecoded (nil when absent).
	Details json.RawMessage
	// RetryAfter is the wait the server asked for (Retry-After, else
	// x-ratelimit-reset); HasRetryAfter reports whether it sent one.
	RetryAfter    time.Duration
	HasRetryAfter bool
}

func (e *APIError) Error() string {
	return fmt.Sprintf("[%d %s] %s", e.Status, e.Code, e.Message)
}

// IsRateLimited reports a 429 (per-minute limit or monthly quota).
func (e *APIError) IsRateLimited() bool { return e.Status == 429 }

// IsAuthError reports a 401 or 403.
func (e *APIError) IsAuthError() bool { return e.Status == 401 || e.Status == 403 }

// IsValidationError reports a 422 or a VALIDATION_ERROR code.
func (e *APIError) IsValidationError() bool {
	return e.Status == 422 || e.Code == "VALIDATION_ERROR"
}

// ConnectionError is a network-level failure (DNS, TLS, refused, reset)
// that outlasted the retries.
type ConnectionError struct {
	Method, Path string
	Err          error
}

func (e *ConnectionError) Error() string {
	return fmt.Sprintf("network error calling %s %s: %v", e.Method, e.Path, e.Err)
}

func (e *ConnectionError) Unwrap() error { return e.Err }

// TimeoutError means every attempt exceeded the configured timeout.
type TimeoutError struct {
	Timeout time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("request timed out after %s", e.Timeout)
}
