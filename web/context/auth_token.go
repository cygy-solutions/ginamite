package context

import (
	"errors"
	"time"

	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/log"

	"github.com/gin-gonic/gin"
	jwt "github.com/golang-jwt/jwt/v5"
)

// SaveAuthToken returns a middleware saving the auth token found in the cookie cookieName to the context.
// Nothing is saved if the cookie is missing or if its token is invalid, which is logged at the error level without the
// token; an expired token is only noted, see IsAuthTokenExpired, and logged at the info level.
func SaveAuthToken(cookieName, secret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		signedToken, err := c.Cookie(cookieName)
		if err != nil || len(signedToken) == 0 {
			return
		}

		token, err := authentication.ParseToken(signedToken, secret)
		if errors.Is(err, jwt.ErrTokenExpired) {
			// A session that ended is a normal event, not an error.
			log.Info("the authentication token from the cookie is expired",
				"error", err,
			)
			c.Set(expiredTokenKey, true)
			return
		}
		if token == nil || err != nil {
			log.Error("unable to validate the authentication token from the cookie",
				"error", err,
			)
			return
		}

		c.Set(tokenKey, token)
	}
}

// GetUserID returns the ID of the user of the request, or an empty string if there is none.
func GetUserID(c *gin.Context) string {
	return authentication.GetUserID(getJWTToken(c))
}

// GetAuthTokenID returns the ID of the auth token of the request, or an empty string if there is none.
func GetAuthTokenID(c *gin.Context) string {
	return authentication.GetTokenID(getJWTToken(c))
}

// GetAuthTokenLastUpdate returns the date of the last update of the auth token of the request,
// or the Unix epoch if there is none.
func GetAuthTokenLastUpdate(c *gin.Context) time.Time {
	return authentication.GetLastUpdate(getJWTToken(c))
}

// IsUserAuthenticated reports whether the request has a token with a user ID.
func IsUserAuthenticated(c *gin.Context) bool {
	return len(GetUserID(c)) > 0
}

// IsAuthTokenExpired reports whether the cookie of the request held a well signed but expired token, which grants no
// access: the request has no auth token.
func IsAuthTokenExpired(c *gin.Context) bool {
	return c.GetBool(expiredTokenKey)
}

// getJWTToken returns the token saved by SaveAuthToken, or nil if there is none.
func getJWTToken(c *gin.Context) *jwt.Token {
	token, _ := c.Get(tokenKey)
	jwtToken, _ := token.(*jwt.Token)

	return jwtToken
}
