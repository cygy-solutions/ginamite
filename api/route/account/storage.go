package account

import (
	"context"
	"time"

	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common/authentication"
)

// NotificationsStorage is the storage of the notifications of the users, provided by the application, such as the one
// of the storage plugin. The context is the one of the request.
type NotificationsStorage interface {
	// NotificationsReceivedByUser returns the latest notifications received by the user, with the texts in the locale.
	NotificationsReceivedByUser(ctx context.Context, userID, locale string) (any, error)
	// NotificationReceivedByUser returns a notification received by the user, with the texts in the locale.
	NotificationReceivedByUser(ctx context.Context, userID, notificationID, locale string) (any, error)
	// UpdateUserNotificationRead marks a notification received by the user as read.
	UpdateUserNotificationRead(ctx context.Context, userID, notificationID string) error
	// UpdateUserNotificationNotified marks a notification received by the user as notified.
	UpdateUserNotificationNotified(ctx context.Context, userID, notificationID string) error
	// DeleteUserNotification deletes a notification received by the user.
	DeleteUserNotification(ctx context.Context, userID, notificationID string) error
	// NotificationsSubscribedByUser returns the notifications subscribed by the user.
	NotificationsSubscribedByUser(ctx context.Context, userID string) ([]string, error)
	// SubscribeNotificationsToUser replaces the notifications subscribed by the user.
	SubscribeNotificationsToUser(ctx context.Context, userID string, notifications []string) error
	// UnsubscribeNotificationFromUser unsubscribes the user from a notification, if the unsubscribe key is valid.
	UnsubscribeNotificationFromUser(ctx context.Context, userID, notification, unsubscribeKey string) error
}

// TokensStorage is the storage of the auth tokens, provided by the application, such as the one of the storage plugin.
// The context is the one of the request.
type TokensStorage interface {
	// SaveAuthenticationToken saves an auth token and returns its ID, and whether the IP address is already known.
	SaveAuthenticationToken(ctx context.Context, details authentication.Details) (tokenID string, knownIPAddress bool, err error)
	// GetTokenExpirationDate returns the expiration date of an auth token.
	GetTokenExpirationDate(ctx context.Context, tokenID string) (time.Time, error)
	// DeleteTokenByID deletes an auth token. The token is revoked in every instance, even with an error.
	DeleteTokenByID(ctx context.Context, tokenID string) error
	// DeleteTokensByUserID deletes the auth tokens of the user and returns the expiration date of each, by token ID, even
	// with the error of their deletion: the tokens returned are revoked in every instance. A user without any is not an
	// error.
	DeleteTokensByUserID(ctx context.Context, userID string) (deletedTokens map[string]time.Time, err error)
	// DeleteOtherTokensByUserID deletes the auth tokens of the user except keptTokenID, and returns the ones deleted as
	// DeleteTokensByUserID does: the token kept is never one of them. If keptTokenID is not a token of the user, all of
	// them are deleted.
	DeleteOtherTokensByUserID(ctx context.Context, userID, keptTokenID string) (deletedTokens map[string]time.Time, err error)
	// GetTokenDetailsByID returns the details of an auth token.
	GetTokenDetailsByID(ctx context.Context, tokenID string) (authentication.Token, error)
	// GetOwnedTokens returns the auth tokens of the user, to display them to the user.
	GetOwnedTokens(ctx context.Context, userID string) (any, error)
	// GetOwnedTokenByID returns an auth token, to display it to its owner, and the ID of its owner.
	GetOwnedTokenByID(ctx context.Context, tokenID string) (token any, ownerID string, err error)
	// UpdateTokenByID updates the name and the notifications of an auth token.
	UpdateTokenByID(ctx context.Context, tokenID, name string, enableNotifications bool, notifications []string) error
}

// ProcessesStorage is the storage of the processes bound to a user, such as the forgot password ones or the ones
// confirming the update of the account, provided by the application, such as the one of the storage plugin.
// The context is the one of the request.
type ProcessesStorage interface {
	// NewForgotPasswordProcessForUser creates a forgot password process for the user, replacing the existing one, and
	// returns its ID. The private key is the code to give to the user.
	NewForgotPasswordProcessForUser(ctx context.Context, userID, processPrivateKey string) (processID string, err error)
	// GetForgotPasswordProcessDetailsByID returns the ID of the user and the private key of a forgot password process.
	GetForgotPasswordProcessDetailsByID(ctx context.Context, processID string) (userID, processPrivateKey string, err error)
	// WrongAccessToForgotPasswordProcess records a wrong access to a forgot password process, to avoid brute force:
	// it increments the tries or deletes the process.
	WrongAccessToForgotPasswordProcess(ctx context.Context, processID string)
	// DeleteForgotPasswordProcess deletes a forgot password process. It returns a "not found" error if the process does
	// not exist.
	DeleteForgotPasswordProcess(ctx context.Context, processID string) error
	// DeleteUpdateProcessesByUserID deletes the pending processes of the user which update, delete or disable the
	// account, whatever their type. A user without any is not an error. The process which updates the password is deleted
	// last, once the others are: it is kept when an error is returned, so that its link can be opened again.
	DeleteUpdateProcessesByUserID(ctx context.Context, userID string) error
	// DeleteForgotPasswordProcessByUserID deletes the forgot password process of the user. A user without any is not an
	// error.
	DeleteForgotPasswordProcessByUserID(ctx context.Context, userID string) error
	// CreateNewDeleteAccountProcess starts a process to delete the account of the user, replacing the existing one.
	CreateNewDeleteAccountProcess(ctx context.Context, userID string) (processID, processKey string, err error)
	// CreateNewDisableAccountProcess starts a process to disable the account of the user, replacing the existing one.
	CreateNewDisableAccountProcess(ctx context.Context, userID string) (processID, processKey string, err error)
	// CreateNewUpdatePasswordProcess starts a process to update the password of the user to the encrypted one,
	// replacing the existing one.
	CreateNewUpdatePasswordProcess(ctx context.Context, userID, encryptedPassword string) (processID, processKey string, err error)
	// CreateNewUpdateEmailAddressProcess starts a process (authentication.ProcessUpdateEmailAddress) to accept, from the
	// current email address of the user, its update to the new one. It replaces the existing update, whatever its step,
	// see DeleteUpdateEmailAddressProcessesByUserID.
	CreateNewUpdateEmailAddressProcess(ctx context.Context, userID, currentEmailAddress, emailAddress string) (processID, processKey string, err error)
	// CreateNewApplyEmailAddressProcess starts a process (authentication.ProcessApplyEmailAddress) to apply the new email
	// address of the user, from this address. It replaces the existing update, whatever its step, as
	// CreateNewUpdateEmailAddressProcess does.
	CreateNewApplyEmailAddressProcess(ctx context.Context, userID, currentEmailAddress, emailAddress string) (processID, processKey string, err error)
	// AcceptUpdateEmailAddressProcess accepts the update of a process of CreateNewUpdateEmailAddressProcess and returns
	// the ID and the key of a new process (authentication.ProcessApplyEmailAddress), which applies it. The process
	// accepted keeps its ID and its key, gets the type authentication.ProcessCancelEmailAddress and expires with the new
	// one. It returns a "not found" error, and accepts nothing, if the process is not waiting to be accepted.
	AcceptUpdateEmailAddressProcess(ctx context.Context, processID string) (applyProcessID, applyProcessKey string, err error)
	// DeleteUpdateEmailAddressProcessesByUserID deletes the update of the email address of the user, whatever its step:
	// the processes of CreateNewUpdateEmailAddressProcess, CreateNewApplyEmailAddressProcess and
	// AcceptUpdateEmailAddressProcess. A user without any is not an error.
	DeleteUpdateEmailAddressProcessesByUserID(ctx context.Context, userID string) error
	// CreateNewVerifyEmailAddressProcess starts a process to verify the email address of the user, replacing the
	// existing one. The value of the process is the email address.
	CreateNewVerifyEmailAddressProcess(ctx context.Context, userID, emailAddress string) (processID, processKey string, err error)
	// VerifyProcess verifies the key of a process and returns the process. The former value of an update of the email
	// address is the current address given at its creation. It returns a "not found" error if the process does not exist
	// or if the key is wrong.
	VerifyProcess(ctx context.Context, processID, key string) (authentication.Process, error)
	// DeleteProcessByID deletes a process.
	DeleteProcessByID(ctx context.Context, processID string) error
}

// AccountsStorage is the storage of the accounts of the users, provided by the application, such as the one of the
// storage plugin. The context is the one of the request.
type AccountsStorage interface {
	// GetUserDetailsByIdentifier returns the details of a user by its identifier: an identifier with "@" is looked
	// up by email address only, any other by username only.
	GetUserDetailsByIdentifier(ctx context.Context, identifier string) (authentication.User, error)
	// GetUserDetailsByID returns the details of a user by its ID.
	GetUserDetailsByID(ctx context.Context, userID string) (authentication.User, error)
	// GetUserDetailsByFacebookUserID returns the details of a user by its Facebook ID. An unknown ID returns an empty
	// user, without ID, and a "not found" error (errors.IsNotFound): the login then looks the user up by email address.
	GetUserDetailsByFacebookUserID(ctx context.Context, facebookUserID string) (authentication.User, error)
	// GetUserDetailsByGoogleUserID returns the details of a user by its Google ID. An unknown ID returns an empty user,
	// without ID, and a "not found" error (errors.IsNotFound): the login then looks the user up by email address.
	GetUserDetailsByGoogleUserID(ctx context.Context, googleUserID string) (authentication.User, error)
	// GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser returns the details and the encrypted password of
	// an enabled user, by the identifier typed at the login, at the forgot password or at the resend of the confirmation
	// email. An identifier with "@" is looked up by email address first, then by username; any other by username first,
	// then by email address.
	GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser(ctx context.Context, identifier string) (authentication.User, string, error)
	// GetEncryptedPasswordByUserID returns the encrypted password of an enabled user, empty if the account has none.
	GetEncryptedPasswordByUserID(ctx context.Context, userID string) (string, error)
	// UpdateEncryptedPasswordByUserID replaces the encrypted password of a user by the same password encrypted with
	// stronger parameters. The write must apply only if the encrypted password stored is still the former one: it
	// changes nothing and returns a "not found" error (errors.IsNotFound) if it is not.
	UpdateEncryptedPasswordByUserID(ctx context.Context, userID, formerEncryptedPassword, encryptedPassword string) error

	// UpdateUserPassword updates the password of a user.
	UpdateUserPassword(ctx context.Context, userID, password string, isPasswordEncrypted bool) error
	// UpdateUserEmailAddress replaces the email address of a user by a new one, whose link was opened: the new address
	// is valid. The write must apply only if the address stored is still the former one: it changes nothing and returns a
	// "not found" error (errors.IsNotFound) if it is not.
	UpdateUserEmailAddress(ctx context.Context, userID, formerEmailAddress, emailAddress string) error
	// UserEmailAddressIsVerified flags the email address of a user as valid if it is still the one given. It changes
	// nothing and returns a "not found" error (errors.IsNotFound) if it is not.
	UserEmailAddressIsVerified(ctx context.Context, userID, emailAddress string) error
	// UpdateUserSocialNetworks updates the social network accounts of a user.
	UpdateUserSocialNetworks(ctx context.Context, userID, facebook, twitter, instagram string) error

	// DoesAccountWithUsernameExist returns true if an account with this username does exist already.
	DoesAccountWithUsernameExist(ctx context.Context, username string) (bool, error)
	// DoesAccountWithEmailAddressExist returns true if an account with this email address does exist already.
	DoesAccountWithEmailAddressExist(ctx context.Context, emailAddress string) (bool, error)
	// DoesUserWithFacebookUserIDExist returns true if a user with this Facebook ID is registered already.
	DoesUserWithFacebookUserIDExist(ctx context.Context, facebookUserID string) (bool, error)
	// DoesUserWithGoogleUserIDExist returns true if a user with this Google ID is registered already.
	DoesUserWithGoogleUserIDExist(ctx context.Context, googleUserID string) (bool, error)

	// RegisterByEmailAddress saves a newly registered user. The email address is saved with the registration code too, as
	// the one it is sent to, see GetRegistrationDetails.
	RegisterByEmailAddress(ctx context.Context, username, encryptedPassword, emailAddress, locale, termsVersion, registrationCode, privateKey, source, ip string, device authentication.Device) error
	// RegisterByThirdPartyToken saves a newly registered user.
	RegisterByThirdPartyToken(ctx context.Context, username string, tokenInfos validator.TokenInfos, tokenSource, locale, termsVersion, registrationCode, privateKey, source, ip string, device authentication.Device) error
	// ValidateUserRegistration validates the registration of a user, by the link sent to the email address. The write must
	// apply only if the address stored is still this one: it changes nothing and returns a "not found" error
	// (errors.IsNotFound) if it is not.
	ValidateUserRegistration(ctx context.Context, userID, emailAddress, registrationKey string) error
	// CancelUserRegistration cancels the registration of a user, by the link sent to the email address. It applies on the
	// same condition as ValidateUserRegistration.
	CancelUserRegistration(ctx context.Context, userID, emailAddress, registrationKey string) error
	// RenewRegistrationCode replaces the registration code of a user not confirmed, which stops the codes sent before
	// from working, and gives back its tries. The email address is the one the new code is sent to: it is saved with the
	// code, see GetRegistrationDetails.
	RenewRegistrationCode(ctx context.Context, userID, emailAddress, registrationCode string) error
	// ConfirmUserByThirdParty confirms the account of a user, and its email address, by a login with the third party of
	// the method (authentication.MethodGoogle or authentication.MethodFacebook), which becomes its only login: it clears
	// the password and the other third parties, deletes the auth tokens, then the pending processes of the user, and at
	// last links the third party and confirms the account. The account is not confirmed if a step fails. An account
	// confirmed since the lookup, by another request, keeps everything: the third party is only linked to it. It returns
	// the expiration date of each auth token deleted, by token ID, even with an error.
	ConfirmUserByThirdParty(ctx context.Context, userID, method string, tokenInfos validator.TokenInfos) (revokedTokens map[string]time.Time, err error)
	// IsUserConfirmed reports whether the account of a user is confirmed. It is called for each request with an auth
	// token if the setting account.email_address_must_be_confirmed is set, so it must be a cheap lookup.
	IsUserConfirmed(ctx context.Context, userID string) (bool, error)
	// GetRegistrationDetails returns the details of the registration of a user. Their email address is the one the
	// registration code was sent to, which may no longer be the one of the user, or empty if it is unknown.
	GetRegistrationDetails(ctx context.Context, userID string) (*authentication.Details, error)
	// SaveFacebookUserTokenDetailsToUser saves the details of the token of Facebook to the account of a user.
	SaveFacebookUserTokenDetailsToUser(ctx context.Context, userID string, tokenInfos validator.TokenInfos) error
	// SaveGoogleUserTokenDetailsToUser saves the details of the token of Google to the account of a user.
	SaveGoogleUserTokenDetailsToUser(ctx context.Context, userID string, tokenInfos validator.TokenInfos) error

	// GetOwnedAccountDetails returns the details of the account of a user, to display them to its owner.
	GetOwnedAccountDetails(ctx context.Context, userID string) (any, error)
	// UpdatedAccountInfos updates the first name and the last name of a user.
	UpdatedAccountInfos(ctx context.Context, userID, firstName, lastName string) error
	// UpdatedAccountSettings updates the locale and the timezone of a user.
	UpdatedAccountSettings(ctx context.Context, userID, locale, timezone string) error
	// DeleteUserByID deletes a user.
	DeleteUserByID(ctx context.Context, userID string) error
	// DisableUserByID disables a user and returns its details.
	DisableUserByID(ctx context.Context, userID string) (authentication.User, error)
	// EnableUserByID enables a disabled user and returns its details.
	EnableUserByID(ctx context.Context, userID string) (authentication.User, error)
}
