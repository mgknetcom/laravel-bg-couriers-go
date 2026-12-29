package bgcouriers

import (
	"errors"
	"fmt"
)

// Sentinel errors. Every *Error matches exactly one of the first five with errors.Is.
var (
	// ErrAuthentication: wrong credentials, an expired or a disabled account.
	ErrAuthentication = errors.New("authentication failed")
	// ErrValidation: the courier rejected the data; Error.Fields holds the field messages.
	ErrValidation = errors.New("validation failed")
	// ErrUnavailable: timeout, network error, 5xx after retries or an answer that is not JSON.
	ErrUnavailable = errors.New("courier unavailable")
	// ErrUnsupported: the courier cannot do this operation. Check Courier.Supports first.
	ErrUnsupported = errors.New("unsupported operation")
	// ErrMissingConfig: a needed setting is empty.
	ErrMissingConfig = errors.New("missing configuration")
	// ErrInvalidRequest: a request failed its own validation before anything was sent.
	ErrInvalidRequest = errors.New("invalid request")
	// ErrUnknownCourier: no courier is registered under the name.
	ErrUnknownCourier = errors.New("unknown courier")
)

// FieldError is one message of a validation error. Field is the courier's field path when the
// courier gives one, otherwise empty.
type FieldError struct {
	Field   string
	Message string
}

// Error is every error a courier returns. The message and the field errors pass through
// [RedactText], so phone numbers, email addresses and configured secrets do not end up in logs.
// The underlying HTTP error is never wrapped, because its message can hold the URL and the body.
type Error struct {
	// Courier is the courier name, such as "econt".
	Courier string
	// Kind is one of the sentinel errors, such as ErrValidation.
	Kind error
	// Message is the redacted message without the courier prefix.
	Message string
	// Status is the HTTP status, 0 when there was no answer.
	Status int
	// Code is the courier's own error code, when it gives one.
	Code string
	// Fields holds the courier's messages, in the courier's order.
	Fields []FieldError
	// OutcomeUnknown is true when a write (create, cancel, pickup) failed without a clear answer:
	// the courier may have done it anyway, so check before sending it again.
	OutcomeUnknown bool

	cause error
}

// NewError returns an error of the given kind with a redacted message. Custom couriers use it
// so their errors behave like the built-in ones.
func NewError(courier string, kind error, message string) *Error {
	return &Error{Courier: courier, Kind: kind, Message: RedactText(message)}
}

// Unsupported is the error for an operation the courier cannot do. Reason is optional.
func Unsupported(courier string, capability Capability, reason string) *Error {
	message := fmt.Sprintf("The %s courier does not support %q.", courier, string(capability))
	if reason != "" {
		message += " " + reason
	}

	return NewError(courier, ErrUnsupported, message+" Check Supports first.")
}

// Error returns "[courier] message".
func (e *Error) Error() string { return "[" + e.Courier + "] " + e.Message }

// Unwrap returns the kind, and the context error when the call was cancelled or timed out.
func (e *Error) Unwrap() []error {
	if e.cause != nil {
		return []error{e.Kind, e.cause}
	}

	return []error{e.Kind}
}

// WithCause adds a context error (context.Canceled or context.DeadlineExceeded) so callers can
// match it with errors.Is. Other errors are ignored, because they can hold URLs.
func (e *Error) WithCause(err error) *Error {
	if errors.Is(err, errContextCanceled) || errors.Is(err, errContextDeadline) {
		e.cause = err
	}

	return e
}

// Field returns the message for a field path and whether there is one.
func (e *Error) Field(name string) (string, bool) {
	for _, f := range e.Fields {
		if f.Field == name {
			return f.Message, true
		}
	}

	return "", false
}

func invalid(message string) error {
	return fmt.Errorf("%w: %s", ErrInvalidRequest, message)
}
