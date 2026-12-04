package authtoken

import (
	"context"
	"time"

	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common/authentication"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// confirmationContextKey is the key of the confirmation of the accounts in the gin context.
const confirmationContextKey = "_authtoken_confirmation"

// Confirmation makes Parse refuse the auth tokens of the accounts which are not confirmed.
type Confirmation struct {
	// IsConfirmed reports whether the account of the user is confirmed. It is called for each request with an auth
	// token, so it must be a cheap lookup. The request fails if it returns an error.
	IsConfirmed func(ctx context.Context, userID string) (bool, error)

	// Revoke revokes the auth token, which expires at the date, so that the next requests with it are refused.
	Revoke func(ctx context.Context, tokenID string, expirationDate time.Time)
}

// InjectConfirmation returns a middleware saving the confirmation in the gin context, which Parse uses. Without it, or
// with a nil IsConfirmed, every account is considered confirmed.
func InjectConfirmation(confirmation Confirmation) gin.HandlerFunc {
	return func(c *gin.Context) {
		SetConfirmation(c, confirmation)
		c.Next()
	}
}

// SetConfirmation saves the confirmation in the gin context, like InjectConfirmation does. It is meant for the tests.
func SetConfirmation(c *gin.Context, confirmation Confirmation) {
	c.Set(confirmationContextKey, confirmation)
}

// confirmationOf returns the confirmation of the gin context, if any.
func confirmationOf(c *gin.Context) (Confirmation, bool) {
	value, ok := c.Get(confirmationContextKey)
	if !ok {
		return Confirmation{}, false
	}

	confirmation, ok := value.(Confirmation)

	return confirmation, ok && confirmation.IsConfirmed != nil
}

// checkConfirmed reports whether the request can go on: the account of the token is confirmed, or the context has no
// confirmation. Otherwise the request is aborted: with a 403 and the token revoked if the account is not confirmed,
// with a 500 if the lookup failed.
func checkConfirmed(c *gin.Context, token *jwt.Token, locale string) bool {
	confirmation, ok := confirmationOf(c)
	if !ok {
		return true
	}

	confirmed, err := confirmation.IsConfirmed(c, authentication.GetUserID(token))
	if err != nil {
		_ = c.Error(err)
		response.InternalServerError(c)

		return false
	}
	if confirmed {
		return true
	}

	if confirmation.Revoke != nil {
		var expirationDate time.Time
		if date, err := token.Claims.GetExpirationTime(); err == nil && date != nil {
			expirationDate = date.Time
		}
		confirmation.Revoke(c, authentication.GetTokenID(token), expirationDate)
	}
	response.ForbiddenWithEmailAddressNotConfirmed(c, locale)

	return false
}
