package account

import (
	"strings"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common/authentication"
	registrationError "github.com/cygy-solutions/ginamite/common/errors/registration"
	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/common/random"
	res "github.com/cygy-solutions/ginamite/common/response"

	"github.com/gin-gonic/gin"
)

// ResendRegistration sends the confirmation email of an account not confirmed again, with a new key: the keys sent
// before stop working. The account is the one of the identifier (its username or its email address) and the password
// of the body, so a wrong identifier or password gets the same error as a login. It is only available if the setting
// account.email_address_must_be_confirmed is set, else it answers like an unknown route.
func ResendRegistration(c *gin.Context) {
	if StorageOf(c).Accounts == nil {
		c.Error(errNoAccounts)
		response.InternalServerError(c)
		return
	}

	if !mustBeConfirmed(c) {
		response.NotFound(c)
		return
	}

	var jsonBody struct {
		Identifier string `json:"identifier"` // can be the username or the email address
		Password   string `json:"password"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	// The identifiers are stored trimmed (see -trim-identifiers for the older accounts): a spaces-only one is missing.
	identifier := strings.TrimSpace(jsonBody.Identifier)
	if identifier == "" {
		response.NotFoundParameterValue(c, "identifier",
			t("error.login.unable.message"),
			t("error.login.identifier.not_found.reason"),
			t("error.login.identifier.not_found.recovery"),
		)
		return
	}

	if len(jsonBody.Password) == 0 {
		response.NotFoundParameterValue(c, "password",
			t("error.login.unable.message"),
			t("error.login.password.not_found.reason"),
			t("error.login.password.not_found.recovery"),
		)
		return
	}

	user, encryptedPassword, err := StorageOf(c).Accounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser(c, identifier)
	if err != nil {
		// Spend the time of a comparison: the answer must not be faster when the account does not exist.
		if busy := authentication.DummyCompareContext(c, jsonBody.Password); busy != nil {
			err = busy
		}
		canNotLoginError(c, err)
		return
	}
	if matches, err := authentication.ComparePasswordContext(c, jsonBody.Password, encryptedPassword); err != nil || !matches {
		canNotLoginError(c, err)
		return
	}

	if user.Confirmed {
		response.PreconditionFailedWithError(c, res.Error{
			Domain:   registrationError.Domain,
			Code:     registrationError.AccountAlreadyConfirmed,
			Message:  t("error.registration.resend.message"),
			Reason:   t("error.registration.resend.already_confirmed.reason"),
			Recovery: t("error.registration.resend.already_confirmed.recovery"),
		})
		return
	}

	registrationCode := random.String(authentication.RegisterCodeLength)
	if err := StorageOf(c).Accounts.RenewRegistrationCode(c, user.ID, user.EmailAddress, registrationCode); err != nil {
		_ = c.Error(err)
		response.InternalServerError(c)
		return
	}

	r := response.H{"status": t("status.registration.email_sent_again")}

	// In Env test, the key and the user ID are returned instead of being sent.
	if ctxkey.Config.Get(c).IsTestEnvironment() {
		r["key"] = registrationCode
		r["id"] = user.ID
	} else {
		ctxkey.Queue.Get(c).SendMail(queue.MessageMailRegistrationConfirmation, queue.MailRegistrationConfirmation{
			EmailAddress:     user.EmailAddress,
			UserID:           user.ID,
			Username:         user.Username,
			Locale:           user.Locale,
			RegistrationCode: registrationCode,
		})
	}

	response.Ok(c, r)
}
