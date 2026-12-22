package authentication

// Process is a pending request of a user, confirmed by a link sent by email.
type Process struct {
	UserID string
	Type   string // Such as ProcessUpdatePassword.
	Value  string // The value to set, such as the new email address.
	// FormerValue is the value at the time of the request, only for the update of the email address.
	FormerValue string
}
