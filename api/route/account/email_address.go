package account

import (
	"strings"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	ctxUser "github.com/cygy-solutions/ginamite/api/context/user"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common/authentication"
	accountErrors "github.com/cygy-solutions/ginamite/common/errors/account"
	registrationError "github.com/cygy-solutions/ginamite/common/errors/registration"
	"github.com/cygy-solutions/ginamite/common/queue"
	res "github.com/cygy-solutions/ginamite/common/response"
	"github.com/cygy-solutions/ginamite/common/texts"

	"github.com/gin-gonic/gin"
)

// UpdateEmailAddress starts the update of the email address: the account keeps its current one until the link sent to
// the new one is opened, see ValidateNewEmailAddress. If the current address is valid, a mail is sent to it first, to
// accept the update. If it is not, the password of the account is needed and the link is sent to the new address.
func UpdateEmailAddress(c *gin.Context) {
	if StorageOf(c).Accounts == nil {
		c.Error(errNoAccounts)
		response.InternalServerError(c)
		return
	}

	if StorageOf(c).Processes == nil {
		c.Error(errNoProcesses)
		response.InternalServerError(c)
		return
	}

	var jsonBody struct {
		EmailAddress string `json:"email_address"`
		Password     string `json:"password"` // only needed if the current email address is not valid
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	emailAddress := texts.Clean(jsonBody.EmailAddress)

	// Email address is mandatory.
	if !validateEmailAddress(c, emailAddress, "error.update_email_address.message") {
		return
	}

	userID := ctxUser.GetID(c)
	user, err := StorageOf(c).Accounts.GetUserDetailsByID(c, userID)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	// No link can be sent to an address which is not valid: the password accepts the update instead.
	if !user.IsEmailValid && !checkPasswordToUpdateEmailAddress(c, userID, jsonBody.Password) {
		return
	}

	// The same email address can not be used.
	if strings.EqualFold(emailAddress, user.EmailAddress) {
		message := t("error.update_email_address.message")
		reason := t("error.update_email_address.same_email_address.reason")
		recovery := t("error.update_email_address.same_email_address.recovery")
		response.InvalidParameterValue(c, "email_address", message, reason, recovery)
		return
	}

	// The email address of another account can not be used.
	exists, err := StorageOf(c).Accounts.DoesAccountWithEmailAddressExist(c, emailAddress)
	if err != nil {
		response.InternalServerError(c)
		return
	}
	if exists {
		sendEmailAddressUsedError(c, "error.update_email_address.message")
		return
	}

	if !user.IsEmailValid {
		processID, processKey, err := startProcessApplyEmailAddress(c, user, emailAddress)
		if err != nil {
			response.InternalServerError(c)
			return
		}
		sendLinkSentToNewEmailAddress(c, processID, processKey)
		return
	}

	processID, processKey, err := StorageOf(c).Processes.CreateNewUpdateEmailAddressProcess(c, userID, user.EmailAddress, emailAddress)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	// The email address must be validated by the user.
	// In Env test, we return the code and the user ID.
	if ctxkey.Config.Get(c).IsTestEnvironment() {
		response.Ok(c, response.H{
			"status": t("status.update_email_address.email_sent"),
			"id":     processID,
			"key":    processKey,
		})
		return
	}

	ctxkey.Queue.Get(c).SendMail(queue.MessageMailUpdateEmailAddressConfirmation, queue.MailUpdateEmailAddressConfirmation{
		EmailAddress: user.EmailAddress,
		Username:     user.Username,
		Locale:       user.Locale,
		Data:         emailAddress,
		ProcessID:    processID,
		ProcessCode:  processKey,
	})
	response.OkWithStatus(c, t("status.update_email_address.email_sent"))
}

// sendEmailAddressUsedError answers that another account, confirmed or not, has the new email address, with the error
// of the registration and the message of the key: two accounts never share an address, a login by email address
// would be ambiguous.
func sendEmailAddressUsedError(c *gin.Context, messageKey string) {
	t := ctxkey.Localization.Get(c).Translate(ctxLocale.Get(c))
	response.PreconditionFailedWithError(c, res.Error{
		Domain:   registrationError.Domain,
		Code:     registrationError.AccountAlreadyExists,
		Message:  t(messageKey),
		Reason:   t("error.registration.account.already_exists.reason"),
		Recovery: t("error.registration.account.already_exists.recovery"),
	})
}

// ValidateUpdateEmailAddress accepts the email address update, by the link sent to the current address, and sends the
// link applying it to the new address.
func ValidateUpdateEmailAddress(c *gin.Context) {
	validateOrCancelUpdateProperty(c, authentication.ProcessUpdateEmailAddress, true)
}

// CancelUpdateEmailAddress cancels the email address update, accepted or not, as long as it is not applied.
func CancelUpdateEmailAddress(c *gin.Context) {
	validateOrCancelUpdateProperty(c, authentication.ProcessUpdateEmailAddress, false)
}

// ValidateNewEmailAddress validates an email address, by the link sent to it: the new address of an update replaces the
// current one of the account, and the current one is marked as valid.
func ValidateNewEmailAddress(c *gin.Context) {
	validateOrCancelUpdateProperty(c, authentication.ProcessVerifyEmailAddress, true)
}

// ConfirmEmailAddress validates the new email address.
func ConfirmEmailAddress(c *gin.Context) {
	if StorageOf(c).Accounts == nil {
		c.Error(errNoAccounts)
		response.InternalServerError(c)
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	userID := ctxUser.GetID(c)
	user, err := StorageOf(c).Accounts.GetUserDetailsByID(c, userID)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	// Do not confirm an email address already confirmed.
	if user.IsEmailValid {
		response.PreconditionFailedWithError(c, res.Error{
			Domain:   accountErrors.Domain,
			Code:     accountErrors.EmailAddressAlreadyConfirmed,
			Message:  t("error.confirm_email_address.already_confirmed.message"),
			Reason:   t("error.confirm_email_address.already_confirmed.reason"),
			Recovery: t("error.confirm_email_address.already_confirmed.recovery"),
		})
		return
	}

	if processID, processKey, err := startProcessValidateNewEmailAddress(c, user.ID, user.EmailAddress, user.Username, user.Locale); err != nil {
		response.InternalServerError(c)
		return

		// The email address must be validated by the user.
		// In Env test, we return the code and the user ID.
	} else if ctxkey.Config.Get(c).IsTestEnvironment() {
		response.Ok(c, response.H{
			"status": t("status.update_email_address.email_sent"),
			"id":     processID,
			"key":    processKey,
		})
		return
	}

	response.OkWithStatus(c, t("status.update_email_address.email_sent"))
}
