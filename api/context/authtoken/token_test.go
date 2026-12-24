package authtoken

import (
	"testing"

	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/common/config"
	"github.com/cygy-solutions/ginamite/common/ctxkey"

	jwt "github.com/golang-jwt/jwt/v5"
)

func TestGetters_NothingStored(t *testing.T) {
	t.Parallel()

	c, _ := apitest.NewContext("GET", "/", nil)

	if GetSigned(c) != "" || GetParsed(c) != nil || GetID(c) != "" {
		t.Error("getters must return zero values when no token is stored")
	}
}

func TestGetters_TokenStored(t *testing.T) {
	t.Parallel()

	c, _ := apitest.NewContext("GET", "/", nil)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"id": "token-1"})
	c.Set(authTokenContextKey, "signed")
	c.Set(authTokenParsedContextKey, token)

	if got := GetSigned(c); got != "signed" {
		t.Errorf("GetSigned() = %q, want signed", got)
	}
	if got := GetParsed(c); got != token {
		t.Errorf("GetParsed() = %v, want the stored token", got)
	}
	if got := GetID(c); got != "token-1" {
		t.Errorf("GetID() = %q, want token-1", got)
	}
}

func TestGetIDOfUser(t *testing.T) {
	t.Parallel()

	const secret = "secret"
	tests := []struct {
		name          string
		authorization string
		revoked       bool
		want          string
	}{
		{name: "no token"},
		{name: "token of the user", authorization: "Bearer " + apitest.SignToken(t, secret, "user-1", "token-1", false), want: "token-1"},
		{name: "revoked token", authorization: "Bearer " + apitest.SignToken(t, secret, "user-1", "token-1", false), revoked: true},
		{name: "expired token", authorization: "Bearer " + apitest.SignToken(t, secret, "user-1", "token-1", true)},
		{name: "token of another user", authorization: "Bearer " + apitest.SignToken(t, secret, "user-2", "token-1", false)},
		{name: "token of another secret", authorization: "Bearer " + apitest.SignToken(t, "other", "user-1", "token-1", false)},
		{name: "not a token", authorization: "Bearer nope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, recorder := apitest.NewContext("PUT", "/", nil)
			configuration := config.NewConfiguration()
			configuration.JWT.Secret = secret
			ctxkey.Config.Set(c, configuration)
			SetRevoked(c, func(string) bool { return tt.revoked })
			if tt.authorization != "" {
				c.Request.Header.Set("Authorization", tt.authorization)
			}

			if got := GetIDOfUser(c, "user-1"); got != tt.want {
				t.Errorf("GetIDOfUser() = %q, want %q", got, tt.want)
			}
			if c.IsAborted() || c.Writer.Written() || recorder.Body.Len() != 0 {
				t.Error("the request must not be refused")
			}
		})
	}
}
