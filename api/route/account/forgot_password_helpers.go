package account

import (
	"fmt"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/api/route/audit"
	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/queue"

	"github.com/gin-gonic/gin"
)

// forgotPasswordEmailsKey is the key, in the Gin context, of the limiter of the forgot password emails.
const forgotPasswordEmailsKey = "_account_forgot_password_emails"

// LimitForgotPasswordEmails returns a middleware giving to ForgotPassword the limiter of the emails sent to each
// account. A nil limiter allows everything.
func LimitForgotPasswordEmails(limiter request.RateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(forgotPasswordEmailsKey, limiter)
	}
}

// canSendForgotPasswordEmail reports whether a forgot password email can be sent to the account of the user now, and
// counts it, see LimitForgotPasswordEmails. A failure of the limiter is saved in the errors of the context and allows
// the email.
func canSendForgotPasswordEmail(c *gin.Context, userID string) bool {
	limiter, ok := c.Value(forgotPasswordEmailsKey).(request.RateLimiter)
	if !ok {
		return true
	}

	allowed, _, err := limiter.Allow(c, userID)
	if err != nil {
		_ = c.Error(fmt.Errorf("unable to limit the forgot password emails: %w", err))
		return true
	}

	return allowed
}

func validateOrCancelForgotPassword(c *gin.Context, validate bool) {
	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	// Here is a local function that returns an error. This route does only return a single error.
	sendError := func() {
		var message string
		if validate {
			message = t("error.forgot_password.validate.message")
		} else {
			message = t("error.forgot_password.cancel.message")
		}

		response.InvalidRequestParameterWithDetails(c,
			message,
			t("error.forgot_password.validate_or_cancel.reason"),
			t("error.forgot_password.validate_or_cancel.recovery"),
		)
	}

	if StorageOf(c).Accounts == nil {
		c.Error(errNoAccounts)
		sendError()
		return
	}

	if StorageOf(c).Processes == nil {
		c.Error(errNoProcesses)
		sendError()
		return
	}

	if StorageOf(c).Accounts == nil {
		c.Error(errNoAccounts)
		sendError()
		return
	}

	// The sessions of the account end once the new password is set.
	if validate && StorageOf(c).Tokens == nil {
		c.Error(errNoTokens)
		sendError()
		return
	}

	// ID and key are mandatory.
	processID := c.Param("id")
	key := c.Param("key")
	if len(processID) == 0 || len(key) == 0 {
		sendError()
		return
	}

	// New password mmust be provided if the processed is validated.
	var password string
	if validate {
		var jsonBody struct {
			Password string `json:"password"`
		}
		if !request.DecodeBody(c, &jsonBody) {
			return
		}

		password = jsonBody.Password
		if !validatePassword(c, password, "error.forgot_password.validate.message") {
			return
		}
	}

	userID, processPrivateKey, err := StorageOf(c).Processes.GetForgotPasswordProcessDetailsByID(c, processID)
	if err != nil {
		sendError()
		return
	}

	if processPrivateKey != key {
		StorageOf(c).Processes.WrongAccessToForgotPasswordProcess(c, processID)
		sendError()
		return
	}

	user, err := StorageOf(c).Accounts.GetUserDetailsByID(c, userID)
	if err != nil {
		sendError()
		return
	}

	if validate {
		encryptedPassword, err := authentication.EncryptPasswordContext(c, password)
		if err != nil {
			passwordHashError(c, err)
			return
		}
		if err := StorageOf(c).Accounts.UpdateUserPassword(c, userID, encryptedPassword, true); err != nil {
			sendError()
			return
		}

		// The password is saved, whatever comes next.
		audit.ByKey(c, keyAction("forgot_password", true), audit.User(userID), nil)
		ctxkey.Queue.Get(c).SendMail(queue.MessageMailForgotPasswordConfirmed, queue.MailForgotPasswordConfirmed{
			EmailAddress: user.EmailAddress,
			Username:     user.Username,
			Locale:       user.Locale,
		})

		// The new password ends the sessions of the account, then deletes its other pending requests. The process is kept
		// if one fails, so the same link can be tried again.
		if err := EndSessions(c, userID, ""); err != nil {
			_ = c.Error(err)
			sendError()
			return
		}
		if err := StorageOf(c).Processes.DeleteUpdateProcessesByUserID(c, userID); err != nil {
			_ = c.Error(err)
			sendError()
			return
		}
	}

	// A request already deleted is not an error for the new password.
	if err := StorageOf(c).Processes.DeleteForgotPasswordProcess(c, processID); err != nil && (!validate || !commonErrors.IsNotFound(err)) {
		_ = c.Error(err)
		sendError()
		return
	}

	if validate {
		response.OkWithStatus(c, t("status.forgot_password.confirmed"))
	} else {
		audit.ByKey(c, keyAction("forgot_password", false), audit.User(userID), nil)
		ctxkey.Queue.Get(c).SendMail(queue.MessageMailForgotPasswordCancelled, queue.MailForgotPasswordCancelled{
			EmailAddress: user.EmailAddress,
			Username:     user.Username,
			Locale:       user.Locale,
		})
		response.OkWithStatus(c, t("status.forgot_password.cancelled"))
	}
}
