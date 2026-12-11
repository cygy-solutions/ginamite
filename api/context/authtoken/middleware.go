package authtoken

import (
	"errors"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	ctxShared "github.com/cygy-solutions/ginamite/api/context/shared"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/log"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/golang-jwt/jwt/v5/request"
)

// Parse parses and saves the authenticated user to the context.
func Parse(secret string, buildUser GetUserAndLocaleFunc, authTokenMustBePresent bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		requestLocale := ctxLocale.GetRequest(c)

		// Extract the JWT token.
		authTokenIsPresent := true
		signedToken, err := request.OAuth2Extractor.ExtractToken(c.Request)
		if err != nil {
			authTokenIsPresent = !errors.Is(err, request.ErrNoTokenInRequest)

			if authTokenMustBePresent || authTokenIsPresent {
				// A missing token is a normal case, not an error.
				logExtract := log.Error
				if !authTokenIsPresent {
					logExtract = log.Debug
				}
				logExtract("unable to extract the authentication token from the headers",
					"error", err.Error(),
				)
				response.UnauthorizedWithInvalidAuthorizationToken(c, requestLocale)
				return
			}
		}

		var definedLocale string

		if authTokenIsPresent {
			// Verify the JWT token.
			token, err := authentication.ParseToken(signedToken, secret)
			if token == nil {
				// The token is not logged: it is a credential, which is still valid when only its signature failed to
				// match for another reason, such as a rotated secret. An expired token is a normal case, not an error.
				expired := errors.Is(err, jwt.ErrTokenExpired)
				logValidate := log.Error
				if expired {
					logValidate = log.Info
				}
				logValidate("unable to validate the authentication token from the headers",
					"error", err.Error(),
				)

				if expired {
					response.UnauthorizedWithExpiredAuthorizationToken(c, requestLocale)
				} else {
					response.UnauthorizedWithInvalidAuthorizationToken(c, requestLocale)
				}
				return
			}

			// Saves the auth token to the context.
			c.Set(authTokenContextKey, signedToken)
			c.Set(authTokenParsedContextKey, token)

			// Verify if the token is revoked.
			tokenID := GetID(c)
			if isRevoked(c, tokenID) {
				response.UnauthorizedWithRevokedAuthorizationToken(c, requestLocale)
				return
			}

			// Refuse and revoke the token of an account which is not confirmed.
			if !checkConfirmed(c, token, requestLocale) {
				return
			}

			// Build the user from the token.
			if buildUser != nil {
				var user any
				user, definedLocale, _ = buildUser(token)
				c.Set(ctxShared.UserContextKey, user)
			}
		}

		// Define the user locale.
		userLocale := ""
		if ctxLocale.IsSupported(c, definedLocale) {
			userLocale = definedLocale
		}

		// Save the locales to the context.
		ctxLocale.Set(c, userLocale, requestLocale)
	}
}

// Verify checks the auth token is valid and not expired/revoked.
func Verify(verifyToken IsValidFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if verifyToken == nil {
			return
		}

		tokenID := GetID(c)
		isVerified, err := verifyToken(c, tokenID)
		if err != nil {
			_ = c.Error(err)
			response.InternalServerError(c)

			return
		}
		if isVerified {
			return
		}

		requestLocale := ctxLocale.GetRequest(c)
		response.UnauthorizedWithRevokedAuthorizationToken(c, requestLocale)
	}
}
