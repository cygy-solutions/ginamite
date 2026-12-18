package validator

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cygy-solutions/ginamite/common/log"

	resty "github.com/go-resty/resty/v2"
)

// apiClient returns the client of a token provider. Its requests are never logged, not even the failed attempts:
// their URLs hold the tokens and the secret of the application.
func apiClient(host string, timeOut, retryCount int) *resty.Client {
	client := resty.New()
	client.SetLogger(log.Discard{}).
		SetBaseURL(host).
		SetHeader("Accept", "application/json").
		SetTimeout(time.Duration(timeOut) * time.Millisecond).
		SetRetryCount(retryCount)

	return client
}

func extractClaimsFromJWTToken(token string, value any, validator TokenValidator) bool {
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		log.Error("wrong JWT token format", "source", validator.SourceName())
		return false
	}

	parsed, err := base64.RawURLEncoding.DecodeString(segments[1])
	if err != nil {
		log.Error("unable to parse JWT token",
			"source", validator.SourceName(),
			"error", err.Error(),
		)
		return false
	}

	if !logParseToken(validator, parsed, value) {
		return false
	}

	return true
}

func logResponseToken(validator TokenValidator, r *resty.Response, err error) bool {
	if err != nil || r.StatusCode() != http.StatusOK {
		attrs := []any{"source", validator.SourceName(), "statusCode", r.StatusCode()}
		if err != nil {
			// The URL of the request, in the message of a *url.Error, holds the token and the secret of the application.
			if urlErr := (*url.Error)(nil); errors.As(err, &urlErr) {
				err = urlErr.Err
			}
			attrs = append(attrs, "error", err.Error())
		}

		// A 4xx is a token sent bad or expired by the client, not an error of the server; a warning still shows a wrong
		// application ID or secret of ours, which also answers 400.
		logAt := log.Error
		if err == nil && r.StatusCode() >= http.StatusBadRequest && r.StatusCode() < http.StatusInternalServerError {
			logAt = log.Warn
		}
		logAt("unable to validate token", attrs...)

		return false
	}

	return true
}

func logParseToken(validator TokenValidator, rawToken []byte, value any) bool {
	if err := json.Unmarshal(rawToken, value); err != nil {
		log.Error("unable to parse token",
			"source", validator.SourceName(),
			"error", err.Error(),
		)

		return false
	}

	return true
}
