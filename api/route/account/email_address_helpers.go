package account

import (
	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common/authentication"
	accountErrors "github.com/cygy-solutions/ginamite/common/errors/account"
	"github.com/cygy-solutions/ginamite/common/queue"
	res "github.com/cygy-solutions/ginamite/common/response"

	"github.com/gin-gonic/gin"
)

// passwordLimitKey is the key, in the Gin context, of the middleware limiting the tries of a password.
const passwordLimitKey = "_account_password_limit"

// LimitPasswordTries returns a middleware giving the limit of the logins to the handlers which check the password of
// the authenticated user: it applies to the requests whose password is checked only. A nil limit allows everything.
func LimitPasswordTries(limit gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(passwordLimitKey, limit)
	}
}

// checkPasswordToUpdateEmailAddress reports whether the password is the one of the user, and answers the error if it is
// not. Each check counts as a login, see LimitPasswordTries.
func checkPasswordToUpdateEmailAddress(c *gin.Context, userID, password string) bool {
	t := ctxkey.Localization.Get(c).Translate(ctxLocale.Get(c))
	message := t("error.update_email_address.message")

	encryptedPassword, err := StorageOf(c).Accounts.GetEncryptedPasswordByUserID(c, userID)
	if err != nil {
		c.Error(err)
		response.InternalServerError(c)
		return false
	}

	// An account which logs in with a third party only has no password.
	if encryptedPassword == "" {
		response.PreconditionFailedWithError(c, res.Error{
			Domain:   accountErrors.Domain,
			Code:     accountErrors.NoPassword,
			Message:  message,
			Reason:   t("error.update_email_address.no_password.reason"),
			Recovery: t("error.update_email_address.no_password.recovery"),
		})
		return false
	}

	if password == "" {
		response.NotFoundParameterValue(c, "password",
			message,
			t("error.login.password.not_found.reason"),
			t("error.login.password.not_found.recovery"),
		)
		return false
	}

	if limit, ok := c.Value(passwordLimitKey).(gin.HandlerFunc); ok && limit != nil {
		if limit(c); c.IsAborted() {
			return false
		}
	}

	matches, err := authentication.ComparePasswordContext(c, password, encryptedPassword)
	if err != nil {
		passwordHashError(c, err)
		return false
	}
	if !matches {
		response.InvalidParameterValue(c, "password",
			message,
			t("error.update_email_address.wrong_password.reason"),
			t("error.update_email_address.wrong_password.recovery"),
		)
		return false
	}

	return true
}

// startProcessApplyEmailAddress starts the process applying the new email address of the user and sends its link to
// this address.
func startProcessApplyEmailAddress(c *gin.Context, user authentication.User, emailAddress string) (string, string, error) {
	processID, processKey, err := StorageOf(c).Processes.CreateNewApplyEmailAddressProcess(c, user.ID, user.EmailAddress, emailAddress)
	if err != nil {
		return "", "", err
	}
	sendMailToNewEmailAddress(c, user, emailAddress, processID, processKey)

	return processID, processKey, nil
}

// sendMailToNewEmailAddress sends the link applying the new email address of the user to this address.
func sendMailToNewEmailAddress(c *gin.Context, user authentication.User, emailAddress, processID, processKey string) {
	ctxkey.Queue.Get(c).SendMail(queue.MessageMailValidateNewEmailAddress, queue.MailValidateNewEmailAddress{
		EmailAddress: emailAddress,
		Username:     user.Username,
		Locale:       user.Locale,
		ProcessID:    processID,
		ProcessCode:  processKey,
	})
}

// sendLinkSentToNewEmailAddress answers that the link applying the new email address was sent to it. In Env test, the ID
// and the key of the process are returned.
func sendLinkSentToNewEmailAddress(c *gin.Context, processID, processKey string) {
	t := ctxkey.Localization.Get(c).Translate(ctxLocale.Get(c))

	r := response.H{"status": t("status.update_email_address.email_sent_to_new_address")}
	if ctxkey.Config.Get(c).IsTestEnvironment() {
		r["id"] = processID
		r["key"] = processKey
	}

	response.Ok(c, r)
}

func startProcessValidateNewEmailAddress(c *gin.Context, userID, emailAddress, username, locale string) (string, string, error) {
	if StorageOf(c).Processes == nil {
		return "", "", errNoProcesses
	}

	processID, processKey, err := StorageOf(c).Processes.CreateNewVerifyEmailAddressProcess(c, userID, emailAddress)
	if err != nil {
		return "", "", err
	}

	ctxkey.Queue.Get(c).SendMail(queue.MessageMailValidateNewEmailAddress, queue.MailValidateNewEmailAddress{
		EmailAddress: emailAddress,
		Username:     username,
		Locale:       locale,
		ProcessID:    processID,
		ProcessCode:  processKey,
	})

	return processID, processKey, nil
}
