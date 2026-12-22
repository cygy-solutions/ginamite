package account

import (
	"errors"
	"strings"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/response"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/common/random"

	"github.com/gin-gonic/gin"
)

// errNoAccounts is logged when a route needing the accounts is called without storage of the accounts.
var errNoAccounts = errors.New("undefined storage of the accounts")

// errNoProcesses is logged when a route needing the processes is called without storage of the processes.
var errNoProcesses = errors.New("undefined storage of the processes")

// ForgotPassword sends a mail to reset the password.
func ForgotPassword(c *gin.Context) {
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
		Identifier string `json:"identifier"` // must be the username or the email address
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	// Identifier is mandatory.
	// The identifiers are stored trimmed (see -trim-identifiers for the older accounts): a spaces-only one is missing.
	identifier := strings.TrimSpace(jsonBody.Identifier)
	if identifier == "" {
		message := t("error.forgot_password.identifier.not_found.message")
		reason := t("error.forgot_password.identifier.not_found.reason")
		recovery := t("error.forgot_password.identifier.not_found.recovery")

		response.NotFoundParameterValue(c, "identifier", message, reason, recovery)
		return
	}

	// The lookup is the one of the login: the same identifier designates the same account.
	user, _, err := StorageOf(c).Accounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser(c, identifier)
	if err != nil {
		if commonErrors.IsNotFound(err) {
			// Do not reveal that the account does not exist: the response is the one of an account found, so that
			// this route can not be used to guess the identifiers of the users.
			response.OkWithStatus(c, t("status.forgot_password.email_sent"))
		} else {
			response.InternalServerError(c)
		}
		return
	}

	// Past the limit of the account, no email is sent and the link of the last one still works: the response is the same.
	if !canSendForgotPasswordEmail(c, user.ID) {
		response.OkWithStatus(c, t("status.forgot_password.email_sent"))
		return
	}

	processPrivateKey := random.String(64)
	processID, err := StorageOf(c).Processes.NewForgotPasswordProcessForUser(c, user.ID, processPrivateKey)
	if err != nil {
		response.InternalServerError(c)
		return
	}

	// The email address must be validated by the user.
	// In Env test, we return the code and the user ID.
	if ctxkey.Config.Get(c).IsTestEnvironment() {
		response.Ok(c, response.H{
			"status": t("status.forgot_password.email_sent"),
			"id":     processID,
			"key":    processPrivateKey,
		})
		return
	}

	ctxkey.Queue.Get(c).SendMail(queue.MessageMailForgotPasswordConfirmation, queue.MailForgotPasswordConfirmation{
		EmailAddress:       user.EmailAddress,
		Username:           user.Username,
		Locale:             user.Locale,
		ProcessID:          processID,
		ProcessCode:        processPrivateKey,
		AwaitsConfirmation: user.AwaitsConfirmation,
	})
	response.OkWithStatus(c, t("status.forgot_password.email_sent"))
}

// ValidateForgotPassword validates the reset password.
func ValidateForgotPassword(c *gin.Context) {
	validateOrCancelForgotPassword(c, true)
}

// CancelForgotPassword cancels the reset password.
func CancelForgotPassword(c *gin.Context) {
	validateOrCancelForgotPassword(c, false)
}
