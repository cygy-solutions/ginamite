// Package account lists the error codes of the "account" domain.
package account

// Domain is the name of the domain of the errors.
const Domain = "account"

// Error codes of the domain.
const (
	// EmailAddressAlreadyConfirmed is the code of the error raised when the email address is already confirmed.
	EmailAddressAlreadyConfirmed = 0

	// NoPassword is the code of the error raised when the account has no password to check.
	NoPassword = 1
)
