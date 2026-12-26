package response

import (
	"strings"
	"time"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	"github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/errors/auth"
	"github.com/cygy-solutions/ginamite/common/errors/database"
	"github.com/cygy-solutions/ginamite/common/errors/file"
	"github.com/cygy-solutions/ginamite/common/errors/locale"
	"github.com/cygy-solutions/ginamite/common/errors/request"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/response"

	humanize "github.com/dustin/go-humanize"
	"github.com/gin-gonic/gin"
)

// H is a shorthand for the hashmap type.
type H gin.H

// UnsupportedRequestLocale returns a HTTP 400 error.
func UnsupportedRequestLocale(c *gin.Context, userLocale, usedLocale string, supportedLocales []string, messageKey string) {
	t := ctxkey.Localization.Get(c).Translate(userLocale)
	BadRequestWithError(c, response.Error{
		Domain:   locale.Domain,
		Code:     locale.UnsupportedLocale,
		Message:  t(messageKey),
		Reason:   t("error.request.parameter.locale.unsupported.reason", localization.H{"Locale": usedLocale}),
		Recovery: t("error.request.parameter.locale.unsupported.recovery", localization.H{"Locales": strings.Join(supportedLocales, ",")}),
	})
}

// UnsupportedParameterLocale returns a HTTP 400 error.
func UnsupportedParameterLocale(c *gin.Context, userLocale, usedLocale, parameterName string, supportedLocales []string, messageKey string) {
	t := ctxkey.Localization.Get(c).Translate(userLocale)
	InvalidParameterValue(c, parameterName,
		t(messageKey),
		t("error.request.parameter.locale.unsupported.reason", localization.H{"Locale": usedLocale}),
		t("error.request.parameter.locale.unsupported.recovery", localization.H{"Locales": strings.Join(supportedLocales, ",")}),
	)
}

// NotFoundParameterLocale returns a HTTP 404 error.
func NotFoundParameterLocale(c *gin.Context, userLocale, parameterName, messageKey string) {
	t := ctxkey.Localization.Get(c).Translate(userLocale)
	NotFoundParameterValue(c, parameterName,
		t(messageKey),
		t("error.request.parameter.locale.not_found.reason", localization.H{"ParameterName": parameterName}),
		t("error.request.parameter.locale.not_found.recovery", localization.H{"ParameterName": parameterName}),
	)
}

// UnauthorizedWithInvalidAuthorizationToken returns a HTTP 401 error.
func UnauthorizedWithInvalidAuthorizationToken(c *gin.Context, locale string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	UnauthorizedWithError(c, response.Error{
		Domain:   auth.Domain,
		Code:     auth.InvalidAuthorizationToken,
		Message:  t("error.unauthorized.message"),
		Reason:   t("error.unauthorized.invalid_token.reason"),
		Recovery: t("error.unauthorized.invalid_token.recovery"),
	})
}

// UnauthorizedWithRevokedAuthorizationToken returns a HTTP 401 error.
func UnauthorizedWithRevokedAuthorizationToken(c *gin.Context, locale string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	UnauthorizedWithError(c, response.Error{
		Domain:   auth.Domain,
		Code:     auth.RevokedAuthorizationToken,
		Message:  t("error.unauthorized.message"),
		Reason:   t("error.unauthorized.revoked_token.reason"),
		Recovery: t("error.unauthorized.revoked_token.recovery"),
	})
}

// UnauthorizedWithExpiredAuthorizationToken returns a HTTP 401 error.
func UnauthorizedWithExpiredAuthorizationToken(c *gin.Context, locale string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	UnauthorizedWithError(c, response.Error{
		Domain:   auth.Domain,
		Code:     auth.ExpiredAuthorizationToken,
		Message:  t("error.unauthorized.message"),
		Reason:   t("error.unauthorized.expired_token.reason"),
		Recovery: t("error.unauthorized.expired_token.recovery"),
	})
}

// UnauthorizedWithInsufficientRights returns a HTTP 401 error.
func UnauthorizedWithInsufficientRights(c *gin.Context, locale string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	UnauthorizedWithError(c, response.Error{
		Domain:   auth.Domain,
		Code:     auth.InsufficientRights,
		Message:  t("error.unauthorized.message"),
		Reason:   t("error.unauthorized.insufficient_rights.reason"),
		Recovery: t("error.unauthorized.insufficient_rights.recovery"),
	})
}

// ForbiddenWithEmailAddressNotConfirmed returns a HTTP 403 error: the account is not confirmed. Its message is the one
// of a failed login, so that the page of the login can show it.
func ForbiddenWithEmailAddressNotConfirmed(c *gin.Context, locale string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	ForbiddenWithError(c, response.Error{
		Domain:   auth.Domain,
		Code:     auth.EmailAddressNotConfirmed,
		Message:  t("error.login.unable.message"),
		Reason:   t("error.login.email_address_not_confirmed.reason"),
		Recovery: t("error.login.email_address_not_confirmed.recovery"),
	})
}

// InvalidRequestParameter returns a HTTP 400 error.
func InvalidRequestParameter(c *gin.Context, locale string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	InvalidRequestParameterWithDetails(c,
		t("error.request.invalid.parameter.message"),
		t("error.request.invalid.parameter.reason"),
		t("error.request.invalid.parameter.recovery"))
}

// InvalidRequestParameterWithDetails returns a HTTP 400 error.
func InvalidRequestParameterWithDetails(c *gin.Context, message, reason, recovery string) {
	BadRequestWithError(c, response.Error{
		Domain:   request.Domain,
		Code:     request.InvalidRequest,
		Message:  message,
		Reason:   reason,
		Recovery: recovery,
	})
}

// TooManyRequestsInLocale returns a HTTP 429 error translated in the locale, with the delay after which the client can
// try again, so that an async form can show its message.
func TooManyRequestsInLocale(c *gin.Context, locale string, retryAfter time.Duration) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	TooManyRequestsWithError(c, retryAfter, response.Error{
		Domain:   request.Domain,
		Code:     request.TooManyRequests,
		Message:  t("error.request.too_many_requests.message"),
		Reason:   t("error.request.too_many_requests.reason"),
		Recovery: t("error.request.too_many_requests.recovery"),
	})
}

// InvalidParameterValue returns a HTTP 400 error.
func InvalidParameterValue(c *gin.Context, parameterName, message, reason, recovery string) {
	BadRequestWithError(c, response.Error{
		Domain:   request.Domain,
		Code:     request.InvalidParameterValue,
		Field:    parameterName,
		Message:  message,
		Reason:   reason,
		Recovery: recovery,
	})
}

// NotFoundParameterValue returns a HTTP 400 error.
func NotFoundParameterValue(c *gin.Context, parameterName, message, reason, recovery string) {
	BadRequestWithError(c, response.Error{
		Domain:   request.Domain,
		Code:     request.NotFoundParameterValue,
		Field:    parameterName,
		Message:  message,
		Reason:   reason,
		Recovery: recovery,
	})
}

// TooLongParameterValue returns a HTTP 400 error: the text has more characters than its maximum length.
func TooLongParameterValue(c *gin.Context, locale, parameterName, messageKey string, maxLength int) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	InvalidParameterValue(c, parameterName,
		t(messageKey),
		t("error.request.parameter.text.too_long.reason", localization.H{"Count": maxLength}),
		t("error.request.parameter.text.too_long.recovery", localization.H{"Count": maxLength}),
	)
}

// UnableToReadFile returns a HTTP 500 error.
func UnableToReadFile(c *gin.Context, locale, messageKey string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	InternalServerErrorWithError(c, response.Error{
		Domain:   file.Domain,
		Code:     file.CanNotReadFile,
		Message:  t(messageKey),
		Reason:   t("error.file.read.reason"),
		Recovery: t("error.file.read.recovery"),
	})
}

// UnableToSaveFile returns a HTTP 500 error.
func UnableToSaveFile(c *gin.Context, locale, messageKey string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	InternalServerErrorWithError(c, response.Error{
		Domain:   file.Domain,
		Code:     file.CanNotSaveFile,
		Message:  t(messageKey),
		Reason:   t("error.file.save.reason"),
		Recovery: t("error.file.save.recovery"),
	})
}

// FileNotFound returns a HTTP 500 error.
func FileNotFound(c *gin.Context, locale, messageKey string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	InternalServerErrorWithError(c, response.Error{
		Domain:   file.Domain,
		Code:     file.FileNotFound,
		Message:  t(messageKey),
		Reason:   t("error.file.not_found.reason"),
		Recovery: t("error.file.not_found.recovery"),
	})
}

// MaxFileSizeExceeded returns a HTTP 412 error without field, see MaxFileSizeExceededForField.
func MaxFileSizeExceeded(c *gin.Context, locale, messageKey string, maxSize uint64) {
	MaxFileSizeExceededForField(c, locale, "", messageKey, maxSize)
}

// MaxFileSizeExceededForField returns a HTTP 412 error with the name of the form field of the file.
func MaxFileSizeExceededForField(c *gin.Context, locale, fieldName, messageKey string, maxSize uint64) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	PreconditionFailedWithError(c, response.Error{
		Domain:   file.Domain,
		Code:     file.MaxFileSizeExceeded,
		Field:    fieldName,
		Message:  t(messageKey),
		Reason:   t("error.file.max_file_size_exceeded.reason"),
		Recovery: t("error.file.max_file_size_exceeded.recovery", localization.H{"Size": humanize.Bytes(maxSize)}),
	})
}

// InvalidMimeType returns a HTTP 412 error without field, see InvalidMimeTypeForField.
func InvalidMimeType(c *gin.Context, locale, messageKey string) {
	InvalidMimeTypeForField(c, locale, "", messageKey)
}

// InvalidMimeTypeForField returns a HTTP 412 error with the name of the form field of the file.
func InvalidMimeTypeForField(c *gin.Context, locale, fieldName, messageKey string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	PreconditionFailedWithError(c, response.Error{
		Domain:   file.Domain,
		Code:     file.InvalidMimeType,
		Field:    fieldName,
		Message:  t(messageKey),
		Reason:   t("error.file.invalid_mime_type.reason"),
		Recovery: t("error.file.invalid_mime_type.recovery"),
	})
}

// UnableToUpdateDatabase returns a HTTP 500 error.
func UnableToUpdateDatabase(c *gin.Context, locale, messageKey string) {
	t := ctxkey.Localization.Get(c).Translate(locale)
	InternalServerErrorWithError(c, response.Error{
		Domain:   database.Domain,
		Code:     database.CanNotUpdate,
		Message:  t(messageKey),
		Reason:   t("error.database.update.reason"),
		Recovery: t("error.database.update.recovery"),
	})
}

// SendError sends response with the error.
func SendError(c *gin.Context, err error) {
	if errors.IsNotFound(err) {
		NotFound(c)
		return
	}

	InternalServerError(c)
}
