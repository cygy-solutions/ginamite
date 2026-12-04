package authtoken

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	tokencache "github.com/cygy-solutions/ginamite/api/cache/authtoken"
	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/common/errors/auth"

	"github.com/gin-gonic/gin"
)

// confirmationSpy records what Parse asks of the confirmation.
type confirmationSpy struct {
	lookedUp   []string // the IDs of the users whose account was looked up
	revoked    []string // the IDs of the tokens revoked
	expiration time.Time
}

// newConfirmationRouter returns a router parsing the tokens, with the revoked tokens, and the confirmation if any.
func newConfirmationRouter(revoked *tokencache.Revoked, confirmation *Confirmation, mustBeThere bool) (*gin.Engine, *bool) {
	reached := new(bool)

	router := gin.New()
	router.Use(ctxkey.Localization.Inject(apitest.Localization), ctxLocale.Inject("en", []string{"en"}), InjectRevoked(revoked.IsRevoked))
	if confirmation != nil {
		router.Use(InjectConfirmation(*confirmation))
	}
	router.Use(Parse("secret", nil, mustBeThere))
	router.GET("/", func(c *gin.Context) {
		*reached = true
		c.Status(http.StatusOK)
	})

	return router, reached
}

// serveWith sends a request with the token, or without if it is empty.
func serveWith(router *gin.Engine, token string) (int, string) {
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := apitest.Serve(router, req)

	return recorder.Code, recorder.Body.String()
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestParse_Confirmation(t *testing.T) {
	apitest.InitLocalization(t, map[string]string{"placeholder": "placeholder"})

	token := apitest.SignToken(t, "secret", "user-1", "token-1", false)
	boom := errors.New("boom")

	tests := []struct {
		name        string
		confirmed   bool
		err         error
		noRevoke    bool
		mustBeThere bool
		token       string
		wantStatus  int
		wantCode    int // the code of the error, if any
		wantLookups int
		wantRevoked int
	}{
		{name: "a confirmed account goes on", confirmed: true, mustBeThere: true, token: token, wantStatus: http.StatusOK, wantLookups: 1},
		{name: "an account not confirmed is refused and its token revoked", mustBeThere: true, token: token, wantStatus: http.StatusForbidden, wantCode: auth.EmailAddressNotConfirmed, wantLookups: 1, wantRevoked: 1},
		{name: "the token is refused even when the authentication is optional", token: token, wantStatus: http.StatusForbidden, wantCode: auth.EmailAddressNotConfirmed, wantLookups: 1, wantRevoked: 1},
		{name: "an account not confirmed is refused without a way to revoke", noRevoke: true, mustBeThere: true, token: token, wantStatus: http.StatusForbidden, wantCode: auth.EmailAddressNotConfirmed, wantLookups: 1},
		{name: "a failed lookup fails the request and revokes nothing", err: boom, mustBeThere: true, token: token, wantStatus: http.StatusInternalServerError, wantLookups: 1},
		{name: "a request without token is not looked up when the authentication is optional", token: "", wantStatus: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spy := &confirmationSpy{}
			confirmation := Confirmation{
				IsConfirmed: func(_ context.Context, userID string) (bool, error) {
					spy.lookedUp = append(spy.lookedUp, userID)
					return tt.confirmed, tt.err
				},
				Revoke: func(_ context.Context, tokenID string, expirationDate time.Time) {
					spy.revoked = append(spy.revoked, tokenID)
					spy.expiration = expirationDate
				},
			}
			if tt.noRevoke {
				confirmation.Revoke = nil
			}
			router, reached := newConfirmationRouter(tokencache.NewRevoked(), &confirmation, tt.mustBeThere)

			status, body := serveWith(router, tt.token)

			if status != tt.wantStatus || *reached != (tt.wantStatus == http.StatusOK) {
				t.Fatalf("status = %d, handler reached = %v, want %d", status, *reached, tt.wantStatus)
			}
			if want := fmt.Sprintf(`"code":%d`, tt.wantCode); tt.wantCode != 0 && !strings.Contains(body, want) {
				t.Errorf("body = %s, want %s", body, want)
			}
			if len(spy.lookedUp) != tt.wantLookups || (tt.wantLookups > 0 && spy.lookedUp[0] != "user-1") {
				t.Errorf("accounts looked up = %v, want %d lookup of user-1", spy.lookedUp, tt.wantLookups)
			}
			if len(spy.revoked) != tt.wantRevoked || (tt.wantRevoked > 0 && (spy.revoked[0] != "token-1" || !spy.expiration.After(time.Now()))) {
				t.Errorf("tokens revoked = %v until %v, want %d revocation of token-1 until its expiration", spy.revoked, spy.expiration, tt.wantRevoked)
			}
		})
	}
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestParse_ConfirmationNotConfigured(t *testing.T) {
	apitest.InitLocalization(t, map[string]string{"placeholder": "placeholder"})

	token := apitest.SignToken(t, "secret", "user-1", "token-1", false)
	noLookup := Confirmation{Revoke: func(context.Context, string, time.Time) { t.Error("a token is revoked") }}

	for name, confirmation := range map[string]*Confirmation{"no confirmation": nil, "no lookup": &noLookup} {
		t.Run(name, func(t *testing.T) {
			router, reached := newConfirmationRouter(tokencache.NewRevoked(), confirmation, true)

			if status, _ := serveWith(router, token); status != http.StatusOK || !*reached {
				t.Errorf("status = %d, handler reached = %v, want every account confirmed", status, *reached)
			}
		})
	}
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestParse_ConfirmationRevokedTokenIsNotLookedUp(t *testing.T) {
	apitest.InitLocalization(t, map[string]string{"placeholder": "placeholder"})

	revoked := tokencache.NewRevoked()
	revoked.Add(map[string]time.Time{"token-1": time.Now().Add(time.Hour)})
	confirmation := Confirmation{IsConfirmed: func(context.Context, string) (bool, error) {
		t.Error("the account of a revoked token is looked up")
		return false, nil
	}}
	router, _ := newConfirmationRouter(revoked, &confirmation, true)

	if status, _ := serveWith(router, apitest.SignToken(t, "secret", "user-1", "token-1", false)); status != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", status, http.StatusUnauthorized)
	}
}

// A token refused for an account not confirmed answers 401 revoked once the account is confirmed and the token revoked.
//
//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestParse_ConfirmationRevokesForTheNextRequests(t *testing.T) {
	apitest.InitLocalization(t, map[string]string{"placeholder": "placeholder"})

	revoked := tokencache.NewRevoked()
	confirmation := Confirmation{
		IsConfirmed: func(context.Context, string) (bool, error) { return false, nil },
		Revoke: func(_ context.Context, tokenID string, expirationDate time.Time) {
			revoked.Add(map[string]time.Time{tokenID: expirationDate})
		},
	}
	router, _ := newConfirmationRouter(revoked, &confirmation, true)
	token := apitest.SignToken(t, "secret", "user-1", "token-1", false)

	if status, _ := serveWith(router, token); status != http.StatusForbidden {
		t.Fatalf("first request: status = %d, want %d", status, http.StatusForbidden)
	}

	status, body := serveWith(router, token)
	if want := fmt.Sprintf(`"code":%d`, auth.RevokedAuthorizationToken); status != http.StatusUnauthorized || !strings.Contains(body, want) {
		t.Errorf("next request: status = %d, body = %s, want %d with %s", status, body, http.StatusUnauthorized, want)
	}
}
