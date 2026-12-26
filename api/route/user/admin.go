// Package user provides the administration handlers to manage the users.
package user

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/api/route/account"
	"github.com/cygy-solutions/ginamite/api/route/audit"
	"github.com/cygy-solutions/ginamite/common"
	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	registrationError "github.com/cygy-solutions/ginamite/common/errors/registration"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/queue"
	res "github.com/cygy-solutions/ginamite/common/response"
	"github.com/cygy-solutions/ginamite/common/texts"

	"github.com/gin-gonic/gin"
)

// errNoTokens is logged when a route which ends a session is called without storage of the auth tokens.
var errNoTokens = errors.New("undefined storage of the auth tokens")

// errNoProcesses is logged when the route which sets a password is called without storage of the processes.
var errNoProcesses = errors.New("undefined storage of the processes")

// errNoStorage is logged when a route of the administration is called without storage of the users.
var errNoStorage = errors.New("undefined storage of the users")

// errNoAccounts is logged when a route needing the accounts is called without storage of the accounts.
var errNoAccounts = errors.New("undefined storage of the accounts")

// GetAdminEnabledUsers returns the enabled users.
func GetAdminEnabledUsers(c *gin.Context) {
	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	users, err := storage.GetEnabledUsersForAdmin(c)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	response.Ok(c, response.H{
		"users": users,
	})
}

// GetAdminDisabledUsers returns the disabled users.
func GetAdminDisabledUsers(c *gin.Context) {
	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	users, err := storage.GetDisabledUsersForAdmin(c)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	response.Ok(c, response.H{
		"users": users,
	})
}

// AdminUpdatePassword updates the password of a user.
func AdminUpdatePassword(c *gin.Context) {
	errorMessageKey := "error.admin.user.password.update.message"

	var jsonBody struct {
		Password string `json:"password"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	// Password is mandatory.
	newPassword := jsonBody.Password
	if len(newPassword) == 0 {
		response.NotFoundParameterValue(c, "password",
			t(errorMessageKey),
			t("error.admin.user.password.update.password.not_found.reason"),
			t("error.admin.user.password.update.password.not_found.recovery"))
		return
	}

	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	// The sessions of the account end once the new password is set.
	if account.StorageOf(c).Tokens == nil {
		c.Error(errNoTokens)
		response.InternalServerError(c)
		return
	}

	// Its pending requests are deleted too.
	if account.StorageOf(c).Processes == nil {
		c.Error(errNoProcesses)
		response.InternalServerError(c)
		return
	}

	userID := getUserID(c)
	err := storage.UpdatePasswordByAdmin(c, userID, jsonBody.Password)
	if errors.Is(err, authentication.ErrBusy) {
		_ = c.Error(err)
		response.ServiceUnavailable(c)
		return
	}
	if err != nil {
		response.InternalServerError(c)
		return
	}

	audit.ByManager(c, "user.password.update", audit.User(userID), nil)

	if err := account.EndSessions(c, userID, ""); err != nil {
		c.Error(err)
		response.InternalServerError(c)
		return
	}
	if err := account.DeletePendingProcesses(c, userID); err != nil {
		c.Error(err)
		response.InternalServerError(c)
		return
	}

	response.OkWithStatus(c, t("status.admin.user.password.updated"))
}

// AdminUpdateInformations updates the informations of a user.
func AdminUpdateInformations(c *gin.Context) {
	errorMessageKey := "error.admin.user.informations.update.message"

	var jsonBody struct {
		FirstName         string `json:"first_name"`
		LastName          string `json:"last_name"`
		EmailAddress      string `json:"email_address"`
		ValidEmailAddress bool   `json:"valid_email_address"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	// EmailAddress is mandatory.
	newEmailAddress := texts.Clean(jsonBody.EmailAddress)
	if len(newEmailAddress) == 0 {
		response.NotFoundParameterValue(c, "email_address",
			t(errorMessageKey),
			t("error.admin.user.informations.update.email_address.not_found.reason"),
			t("error.admin.user.informations.update.email_address.not_found.recovery"))
		return
	}

	// The names are optional: an account has none until its user types them.
	firstName, lastName := texts.Clean(jsonBody.FirstName), texts.Clean(jsonBody.LastName)
	if !account.CheckNameParameter(c, "first_name", firstName, errorMessageKey) || !account.CheckNameParameter(c, "last_name", lastName, errorMessageKey) {
		return
	}

	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	accounts := account.StorageOf(c).Accounts
	if accounts == nil {
		c.Error(errNoAccounts)
		response.InternalServerError(c)
		return
	}

	sendEmailAddressUsedError := func() {
		response.PreconditionFailedWithError(c, res.Error{
			Domain:   registrationError.Domain,
			Code:     registrationError.AccountAlreadyExists,
			Field:    "email_address",
			Message:  t(errorMessageKey),
			Reason:   t("error.registration.account.already_exists.reason"),
			Recovery: t("error.registration.account.already_exists.recovery"),
		})
	}

	userID := getUserID(c)
	user, err := accounts.GetUserDetailsByID(c, userID)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	// A new email address must be valid. The one of the account is not checked: its other informations can be saved.
	if !strings.EqualFold(newEmailAddress, user.EmailAddress) {
		if !texts.IsEmailAddress(newEmailAddress) {
			response.InvalidParameterValue(c, "email_address",
				t(errorMessageKey),
				t("error.admin.user.informations.update.email_address.invalid.reason"),
				t("error.admin.user.informations.update.email_address.invalid.recovery"),
			)
			return
		}
		if utf8.RuneCountInString(newEmailAddress) > common.EmailAddressMaxLength {
			response.TooLongParameterValue(c, locale, "email_address", errorMessageKey, common.EmailAddressMaxLength)
			return
		}
	}

	// The email address of another account can not be used.
	used, err := isEmailAddressOfAnotherAccount(c, accounts, userID, user.EmailAddress, newEmailAddress)
	if err != nil {
		response.InternalServerError(c)
		return
	}
	if used {
		sendEmailAddressUsedError()
		return
	}

	err = storage.UpdateInformationsByAdmin(c, userID, firstName, lastName, newEmailAddress, jsonBody.ValidEmailAddress)
	if err != nil {
		// The storage refuses an address taken since the check above: the answer is the same.
		if used, checkErr := isEmailAddressOfAnotherAccount(c, accounts, userID, user.EmailAddress, newEmailAddress); checkErr == nil && used {
			sendEmailAddressUsedError()
			return
		}
		response.InternalServerError(c)
		return
	}

	audit.ByManager(c, "user.informations.update", audit.User(userID), map[string]any{
		"first_name":          firstName,
		"last_name":           lastName,
		"email_address":       newEmailAddress,
		"valid_email_address": jsonBody.ValidEmailAddress,
	})
	response.OkWithStatus(c, t("status.admin.user.informations.updated"))
}

// isEmailAddressOfAnotherAccount reports whether an account other than the one of the user, whose current email address
// is given, enabled or disabled, has the email address, compared as the registration does.
func isEmailAddressOfAnotherAccount(ctx context.Context, accounts account.AccountsStorage, userID, currentEmailAddress, emailAddress string) (bool, error) {
	if strings.EqualFold(emailAddress, currentEmailAddress) {
		return false, nil
	}

	exists, err := accounts.DoesAccountWithEmailAddressExist(ctx, emailAddress)
	if err != nil || !exists {
		return false, err
	}

	// The storage may ignore more than the case, such as the accents: the account found may be the one of the user.
	// A disabled account is not found by its address.
	owner, err := accounts.GetUserDetailsByIdentifier(ctx, emailAddress)
	if err != nil && !commonErrors.IsNotFound(err) {
		return false, err
	}

	return owner.ID != userID, nil
}

// AdminUpdateDescription updates the description of a user.
func AdminUpdateDescription(c *gin.Context) {
	errorMessageKey := "error.admin.user.description.update.message"

	var jsonBody struct {
		Description string `json:"description"`
		Locale      string `json:"locale"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	// Locale is mandatory.
	newLocale := jsonBody.Locale
	if len(newLocale) == 0 {
		response.NotFoundParameterValue(c, "locale",
			t(errorMessageKey),
			t("error.admin.user.description.update.locale.not_found.reason"),
			t("error.admin.user.description.update.locale.not_found.recovery"))
		return
	}

	// Locale not supported.
	if !ctxkey.Config.Get(c).SupportsLocale(newLocale) {
		response.UnsupportedParameterLocale(c, locale, newLocale, "locale", ctxkey.Config.Get(c).SupportedLocales, errorMessageKey)
		return
	}

	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	userID := getUserID(c)
	description := texts.Clean(jsonBody.Description)
	err := storage.UpdateDescriptionByAdmin(c, userID, newLocale, description)
	var tooLong texts.TooLongError
	if errors.As(err, &tooLong) {
		response.TooLongParameterValue(c, locale, "description", errorMessageKey, tooLong.MaxLength)
		return
	}
	if err != nil {
		response.InternalServerError(c)
		return
	}

	audit.ByManager(c, "user.description.update", audit.User(userID), map[string]any{"locale": newLocale, "description": description})
	response.OkWithStatus(c, t("status.admin.user.description.updated"))
}

// AdminUpdateSocial updates the social networks of a user.
func AdminUpdateSocial(c *gin.Context) {
	errorMessageKey := "error.admin.user.social.update.message"

	var jsonBody struct {
		Facebook  string `json:"facebook"`
		Twitter   string `json:"twitter"`
		Instagram string `json:"instagram"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	facebook, twitter, instagram := texts.Clean(jsonBody.Facebook), texts.Clean(jsonBody.Twitter), texts.Clean(jsonBody.Instagram)
	if !account.CheckSocialNetworkParameter(c, "facebook", facebook, common.FacebookPrefix, errorMessageKey, "error.admin.user.social.update.facebook.prefix") ||
		!account.CheckSocialNetworkParameter(c, "twitter", twitter, common.TwitterPrefix, errorMessageKey, "error.admin.user.social.update.twitter.prefix") ||
		!account.CheckSocialNetworkParameter(c, "instagram", instagram, common.InstagramPrefix, errorMessageKey, "error.admin.user.social.update.instagram.prefix") {
		return
	}

	userID := getUserID(c)

	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	err := storage.UpdateSocialByAdmin(c, userID, facebook, twitter, instagram)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	ctxkey.Queue.Get(c).UpdateUserSocialNetworks(queue.TaskUpdateUserSocialNetworks{
		UserID: userID,
	})

	audit.ByManager(c, "user.social.update", audit.User(userID), map[string]any{"facebook": facebook, "twitter": twitter, "instagram": instagram})
	response.OkWithStatus(c, t("status.admin.user.social.updated"))
}

// AdminUpdateSettings updates the settings of a user.
func AdminUpdateSettings(c *gin.Context) {
	errorMessageKey := "error.admin.user.settings.update.message"

	var jsonBody struct {
		Locale   string `json:"locale"`
		Timezone string `json:"timezone"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	// Locale is mandatory.
	newLocale := jsonBody.Locale
	if len(newLocale) == 0 {
		response.NotFoundParameterValue(c, "locale",
			t(errorMessageKey),
			t("error.admin.user.settings.update.locale.not_found.reason"),
			t("error.admin.user.settings.update.locale.not_found.recovery"))
		return
	}

	// Timezone is mandatory.
	newTimezone := jsonBody.Timezone
	if len(newTimezone) == 0 {
		response.NotFoundParameterValue(c, "timezone",
			t(errorMessageKey),
			t("error.admin.user.settings.update.timezone.not_found.reason"),
			t("error.admin.user.settings.update.timezone.not_found.recovery"))
		return
	}

	// Locale not supported.
	if !ctxkey.Config.Get(c).SupportsLocale(newLocale) {
		response.UnsupportedParameterLocale(c, locale, newLocale, "locale", ctxkey.Config.Get(c).SupportedLocales, errorMessageKey)
		return
	}

	// Timezone not supported.
	if !ctxkey.Timezones.Get(c).SupportsTimezone(newTimezone) {
		response.InvalidParameterValue(c, "timezone",
			t(errorMessageKey),
			t("error.admin.user.settings.update.timezone.not_supported.reason"),
			t("error.admin.user.settings.update.timezone.not_supported.recovery"),
		)
		return
	}

	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	userID := getUserID(c)
	err := storage.UpdateSettingsByAdmin(c, userID, newLocale, newTimezone)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	audit.ByManager(c, "user.settings.update", audit.User(userID), map[string]any{"locale": newLocale, "timezone": newTimezone})
	response.OkWithStatus(c, t("status.admin.user.settings.updated"))
}

// AdminUpdateNotifications updates the notifications of a user.
func AdminUpdateNotifications(c *gin.Context) {
	errorMessageKey := "error.admin.user.notifications.update.message"

	var jsonBody struct {
		Notifications []string `json:"notifications"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	notificationsToSave := jsonBody.Notifications
	for _, notification := range notificationsToSave {
		if !ctxkey.Notifications.Get(c).IsSupported(notification) {
			response.InvalidParameterValue(c, "notifications",
				t(errorMessageKey),
				t("error.admin.user.notifications.update.invalid.reason", localization.H{"Value": notification}),
				t("error.admin.user.notifications.update.invalid.recovery", localization.H{"Value": strings.Join(ctxkey.Notifications.Get(c).Supported(), ",")}))
			return
		}
	}

	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	userID := getUserID(c)
	err := storage.UpdateNotificationsByAdmin(c, userID, notificationsToSave)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	audit.ByManager(c, "user.notifications.update", audit.User(userID), map[string]any{"notifications": notificationsToSave})
	response.OkWithStatus(c, t("status.admin.user.notifications.updated"))
}

// GetAdminUserTokens returns the user's auth tokens.
func GetAdminUserTokens(c *gin.Context) {
	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	userID := getUserID(c)

	tokens, err := storage.GetTokensForAdmin(c, userID)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	response.Ok(c, response.H{
		"tokens": tokens,
	})
}

// AdminDeleteUserToken deletes a user's auth token.
func AdminDeleteUserToken(c *gin.Context) {
	storage := StorageOf(c)
	if storage == nil {
		c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	if account.StorageOf(c).Tokens == nil {
		c.Error(errNoTokens)
		response.InternalServerError(c)
		return
	}

	tokenID := getTokenID(c)

	token, err := account.StorageOf(c).Tokens.GetTokenDetailsByID(c, tokenID)
	if err != nil && !commonErrors.IsNotFound(err) {
		response.InternalServerError(c)
		return
	}

	// If the token does exist, delete it. The session ends in every instance, even if its deletion fails.
	if len(token.UserID) > 0 {
		err := storage.DeleteTokenByIDByAdmin(c, tokenID)
		ctxkey.Queue.Get(c).InvalidAuthToken(tokenID, token.ExpirationDate)
		if err != nil && !commonErrors.IsNotFound(err) {
			response.InternalServerError(c)
			return
		}

		audit.ByManager(c, "user.token.delete", audit.User(token.UserID), map[string]any{"token_id": tokenID})
	}

	locale := ctxLocale.Get(c)
	response.OkWithStatus(c, ctxkey.Localization.Get(c).Translate(locale)("status.admin.user.token.deleted"))
}

// SetAbilities set abilities to a user.
func SetAbilities(c *gin.Context) {
	updateAbilities(c, "set")
}

// AddAbilities add abilities to a user.
func AddAbilities(c *gin.Context) {
	updateAbilities(c, "add")
}

// RemoveAbilities remove abilities from a user.
func RemoveAbilities(c *gin.Context) {
	updateAbilities(c, "remove")
}

// AdminDelete deletes a user.
func AdminDelete(c *gin.Context) {
	// Get the userID from the request.
	userID := getUserID(c)

	// Get the user to delete.
	user, err := account.StorageOf(c).Accounts.GetUserDetailsByID(c, userID)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	// Delete the user.
	if err := account.StorageOf(c).Accounts.DeleteUserByID(c, userID); err != nil {
		response.InternalServerError(c)
		return
	}

	// The task is sent even if this fails: the worker ends the sessions left.
	if err := account.EndSessions(c, userID, ""); err != nil {
		c.Error(err)
	}
	ctxkey.Queue.Get(c).DeleteUser(queue.TaskDeleteUser{
		UserID: userID,
	})
	audit.ByManager(c, "user.delete", audit.User(userID), nil)

	// Send a mail to warn the user.
	ctxkey.Queue.Get(c).SendMail(queue.MessageMailDeleteAccountConfirmed, queue.MailDeleteAccountConfirmed{
		EmailAddress: user.EmailAddress,
		Username:     user.Username,
		Locale:       user.Locale,
	})

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	response.OkWithStatus(c, t("status.admin.account.deleted"))
}

// AdminDisable disables a user.
func AdminDisable(c *gin.Context) {
	// Get the userID from the request.
	userID := getUserID(c)

	// Disable the user.
	user, err := account.StorageOf(c).Accounts.DisableUserByID(c, userID)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	// The task is sent even if this fails: the worker ends the sessions left.
	if err := account.EndSessions(c, userID, ""); err != nil {
		c.Error(err)
	}
	ctxkey.Queue.Get(c).DisableUser(queue.TaskDisableUser{
		UserID: userID,
	})
	audit.ByManager(c, "user.disable", audit.User(userID), nil)

	// Send a mail to warn the user.
	ctxkey.Queue.Get(c).SendMail(queue.MessageMailDisableAccountConfirmed, queue.MailDisableAccountConfirmed{
		EmailAddress: user.EmailAddress,
		Username:     user.Username,
		Locale:       user.Locale,
	})

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	response.OkWithStatus(c, t("status.admin.account.disabled"))
}

// AdminEnable enables a user.
func AdminEnable(c *gin.Context) {
	// Get the userID from the request.
	disabledUserID := getUserID(c)

	// Enable the user.
	user, err := account.StorageOf(c).Accounts.EnableUserByID(c, disabledUserID)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	ctxkey.Queue.Get(c).EnableUser(queue.TaskEnableUser{
		UserID: user.ID,
	})
	// The ID of the path is the one of the disabled user document, not of the user.
	audit.ByManager(c, "user.enable", audit.User(user.ID), nil)

	// Send a mail to warn the user.
	ctxkey.Queue.Get(c).SendMail(queue.MessageMailEnableAccountConfirmed, queue.MailEnableAccountConfirmed{
		EmailAddress: user.EmailAddress,
		Username:     user.Username,
		Locale:       user.Locale,
	})

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	response.OkWithStatus(c, t("status.admin.account.enabled"))
}
