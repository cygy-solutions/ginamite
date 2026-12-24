// Package authtoken stores and reads the auth token of a request in the gin context, and provides the middlewares to parse and verify it.
package authtoken

import (
	"time"

	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/ctxkey"

	"github.com/gin-gonic/gin"
	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/golang-jwt/jwt/v5/request"
)

// GetSigned returns the signed token.
func GetSigned(c *gin.Context) string {
	if value, ok := c.Get(authTokenContextKey); ok {
		return value.(string)
	}

	return ""
}

// GetParsed returns the JWT token.
func GetParsed(c *gin.Context) *jwt.Token {
	if value, ok := c.Get(authTokenParsedContextKey); ok {
		return value.(*jwt.Token)
	}

	return nil
}

// GetID returns the auth token ID.
func GetID(c *gin.Context) string {
	jwtToken := GetParsed(c)
	if jwtToken == nil {
		return ""
	}

	return authentication.GetTokenID(jwtToken)
}

// GetIDOfUser returns the ID of the auth token sent with the request if it is a valid one of the user, not expired nor
// revoked, and an empty string otherwise. It is meant for the routes opened by the link of an email, which work without
// a session: it needs no middleware, and never refuses the request.
func GetIDOfUser(c *gin.Context, userID string) string {
	signedToken, err := request.OAuth2Extractor.ExtractToken(c.Request)
	if err != nil {
		return ""
	}

	token, err := authentication.ParseToken(signedToken, ctxkey.Config.Get(c).JWT.Secret)
	if err != nil || authentication.GetUserID(token) != userID {
		return ""
	}

	tokenID := authentication.GetTokenID(token)
	if isRevoked(c, tokenID) {
		return ""
	}

	return tokenID
}

// Refresh refreshes the auth token with the latest properties of the user.
func Refresh(c *gin.Context) {
	tokenID := GetID(c)
	signedToken, err := HooksOf(c).RefreshAuthToken(c, ctxkey.Config.Get(c).JWT.Secret, ctxkey.Config.Get(c).JWT.SigningMethod, tokenID, time.Duration(ctxkey.Config.Get(c).JWT.TTL))
	if err == nil {
		response.AddRenewedAuthToken(c, signedToken)
	}
}
