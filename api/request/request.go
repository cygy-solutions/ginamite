// Package request reads and validates the parameters, the body and the files of an HTTP request.
package request

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/log"

	"github.com/gin-gonic/gin"
)

// DecodeBody reads the body of a request to its end and decodes it, one JSON value which only spaces may surround, to
// v, a pointer to a struct. An empty body leaves v as is.
// It reports false after sending the error response if the body is not valid JSON (400), or is larger than the limit
// of the request body (413, see request.LimitBodySize): the handler must then return.
func DecodeBody(c *gin.Context, v any) bool {
	body, err := io.ReadAll(c.Request.Body)
	if err == nil {
		if len(bytes.Trim(body, " \t\r\n")) == 0 {
			return true
		}
		err = json.Unmarshal(body, v)
	}
	if err == nil {
		return true
	}

	log.Warn("unable to decode the request body", "error", err)

	if maxBytesErr := (*http.MaxBytesError)(nil); errors.As(err, &maxBytesErr) {
		c.AbortWithStatus(http.StatusRequestEntityTooLarge)
		return false
	}

	response.InvalidRequestParameter(c, ctxLocale.Get(c))

	return false
}

// Unescape unescapes a string.
func Unescape(s string) string {
	return strings.ReplaceAll(s, "\\\\", "\\")
}

// GetOffsetAndLimit extracts the offset and limit from the GET parameters. A limit that is given must be a whole number
// from 1 to maxLimit: a handler reads 0 as no limit, which would list a whole collection.
func GetOffsetAndLimit(c *gin.Context, defaultOffset, defaultLimit, maxLimit int) (bool, int, int) {
	offset, err := strconv.Atoi(c.Query(OffsetParameterName))
	if err != nil {
		offset = defaultOffset
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	if offset < 0 {
		message := t("error.request.parameter.offset.negative.message")
		reason := t("error.request.parameter.offset.negative.reason")
		recovery := t("error.request.parameter.offset.negative.recovery")

		response.InvalidParameterValue(c, OffsetParameterName, message, reason, recovery)
		return false, 0, 0
	}

	limit := defaultLimit
	if value, given := c.GetQuery(LimitParameterName); given {
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 {
			h := localization.H{"LimitMax": maxLimit}
			message := t("error.request.parameter.limit.invalid.message")
			reason := t("error.request.parameter.limit.invalid.reason", h)
			recovery := t("error.request.parameter.limit.invalid.recovery", h)

			response.InvalidParameterValue(c, LimitParameterName, message, reason, recovery)
			return false, 0, 0
		}
	}

	if limit > maxLimit {
		message := t("error.request.parameter.limit.max.message")
		reason := t("error.request.parameter.limit.max.reason", localization.H{"LimitMax": maxLimit})
		recovery := t("error.request.parameter.limit.max.recovery", localization.H{"LimitMax": maxLimit})

		response.InvalidParameterValue(c, LimitParameterName, message, reason, recovery)
		return false, 0, 0
	}

	return true, offset, limit
}

// GetLocaleValue extracts the locale from the URL.
func GetLocaleValue(c *gin.Context, parameterName, errorMessageKey string) (string, bool) {
	locale := ctxLocale.Get(c)
	localeParameterValue := c.Param(parameterName)

	// Locale is mandatory.
	if len(localeParameterValue) == 0 {
		response.NotFoundParameterLocale(c, locale, parameterName, errorMessageKey)
		return "", false
	}

	// The locale must be supported by the application.
	if !ctxkey.Config.Get(c).SupportsLocale(localeParameterValue) {
		response.UnsupportedRequestLocale(c, locale, localeParameterValue, ctxkey.Config.Get(c).SupportedLocales, errorMessageKey)
		return "", false
	}

	return strings.ToLower(localeParameterValue), true
}

// GetOffset returns the value of the request parameter "offset".
func GetOffset(c *gin.Context) int64 {
	value, ok := c.Get(storedOffsetRequestParameterName)
	if !ok {
		return 0
	}

	return value.(int64)
}

// GetLimit returns the value of the request parameter "limit".
func GetLimit(c *gin.Context) int64 {
	value, ok := c.Get(storedLimitRequestParameterName)
	if !ok {
		return 0
	}

	return value.(int64)
}
