package domain

// Error contains only safe public reason and optional field name.
type Error struct {
	Reason     string // e.g. VERSION_CONFLICT, no ERROR_REASON_ prefix
	Field      string
	DetailCode string
	RetryAfter int // positive seconds for RATE_LIMITED
}

func (e *Error) Error() string   { return e.Reason }
func Fail(reason string) error   { return &Error{Reason: reason} }
func Invalid(field string) error { return &Error{Reason: "INVALID_ARGUMENT", Field: field} }

func InvalidToken() error { return &Error{Reason: "INVALID_PASSWORD_TOKEN", Field: "token"} }
