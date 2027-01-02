// Package mail provides the endpoint of the mail check: a machine which reads the refusals of the mail server, and tells
// each application the email addresses whose mailbox does not exist.
package mail

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"strings"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/api/route/audit"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/idna"
)

// UndeliverablePath is the path of the endpoint, in the group of the version of the API. It is the same in every
// application: the mail check calls them all.
const UndeliverablePath = "/mail/undeliverable"

const (
	// UndeliverableAction is the action of the lines of the audit log written by MarkUndeliverable.
	UndeliverableAction = "user.email_address.undeliverable"
	// Origin is the value "origin" of these lines: who made the change.
	Origin = "mail_check"
)

// bearerPrefix starts the header Authorization, whose value is never logged.
const bearerPrefix = "Bearer "

// errNoStorage is logged when the endpoint is called without storage.
var errNoStorage = errors.New("undefined storage of the undeliverable email addresses")

// MustHaveSecret returns the middleware answering 401 to a request which does not give the secret in the header
// "Authorization: Bearer <secret>". It refuses every request if the secret is empty.
func MustHaveSecret(secret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !isSecretGiven(c.GetHeader("Authorization"), secret) {
			response.Unauthorized(c)
		}
	}
}

// isSecretGiven reports whether the header holds the secret. The hashes are compared, in constant time: the duration
// does not tell the length of the secret either.
func isSecretGiven(header, secret string) bool {
	given, ok := strings.CutPrefix(header, bearerPrefix)
	if !ok || secret == "" {
		return false
	}

	givenHash, secretHash := sha256.Sum256([]byte(given)), sha256.Sum256([]byte(secret))

	return subtle.ConstantTimeCompare(givenHash[:], secretHash[:]) == 1
}

// addressForms returns the email address and, if its domain is the ASCII form (IDNA) of an accented one, the address with
// the accented domain: the mails are sent to the ASCII form, the accounts keep the address as it was typed.
func addressForms(emailAddress string) []string {
	at := strings.LastIndex(emailAddress, "@")
	domain := emailAddress[at+1:]

	accented, err := idna.Lookup.ToUnicode(domain)
	if err != nil || strings.EqualFold(accented, domain) {
		return []string{emailAddress}
	}

	return []string{emailAddress, emailAddress[:at+1] + accented}
}

// MarkUndeliverable marks the email address of the body as not valid on the account which has it, enabled or disabled.
// It answers 204 whether an account changed or not, so that the caller never learns who has an account. Each change is
// written in the audit log, without the address; an address which changes nothing leaves no trace.
func MarkUndeliverable(c *gin.Context) {
	var jsonBody struct {
		EmailAddress string `json:"email_address"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	// The spaces are trimmed as the login does.
	emailAddress := strings.TrimSpace(jsonBody.EmailAddress)
	if !strings.Contains(emailAddress, "@") {
		response.InvalidRequestParameter(c, ctxLocale.Get(c))
		return
	}

	storage := StorageOf(c)
	if storage == nil {
		_ = c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	failed := false
	for _, form := range addressForms(emailAddress) {
		// The accounts changed before an error are changed: they are in the audit log too.
		userIDs, err := storage.MarkEmailAddressUndeliverable(c, form)
		for _, userID := range userIDs {
			audit.Write(c, audit.Line{
				Action: UndeliverableAction,
				Object: audit.User(userID),
				Values: map[string]any{"origin": Origin, "valid_email_address": false},
			})
		}
		failed = failed || err != nil
	}
	if failed {
		// The error is not logged here: it could hold the address. The storage logs it.
		response.InternalServerError(c)
		return
	}

	response.NoContent(c)
}
