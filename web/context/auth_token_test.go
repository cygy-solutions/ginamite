package context

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/web/internal/webtest"

	"github.com/gin-gonic/gin"
)

const (
	testCookie = "auth"
	testSecret = "secret"
)

// serveWithToken runs SaveAuthToken then the handler on a request carrying the cookie value, if not empty.
func serveWithToken(cookie string, handler gin.HandlerFunc) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: testCookie, Value: cookie})
	}

	webtest.Serve(req, SaveAuthToken(testCookie, testSecret), handler)
}

//nolint:paralleltest // reads the shared log hook webtest.Hook
func TestSaveAuthToken(t *testing.T) {
	claims := map[string]any{"sub": "user1", "id": "token1", "up": float64(1700000000)}
	expiredClaims := map[string]any{"sub": "user1", "id": "token1", "exp": time.Now().Add(-time.Hour).Unix()}
	tests := []struct {
		name        string
		cookie      string
		wantID      string
		wantLog     bool
		wantLevel   slog.Level
		wantExpired bool
	}{
		{"valid", webtest.SignToken(t, testSecret, claims), "token1", false, 0, false},
		{"no cookie", "", "", false, 0, false},
		{"wrong secret", webtest.SignToken(t, "other", claims), "", true, slog.LevelError, false},
		{"not a token", "garbage", "", true, slog.LevelError, false},
		{"expired", webtest.SignToken(t, testSecret, expiredClaims), "", true, slog.LevelInfo, true},
		{"expired with a wrong secret", webtest.SignToken(t, "other", expiredClaims), "", true, slog.LevelError, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			webtest.Hook.Reset()

			var id, userID string
			var authenticated, expired bool
			var lastUpdate time.Time
			serveWithToken(tt.cookie, func(c *gin.Context) {
				id = GetAuthTokenID(c)
				userID = GetUserID(c)
				authenticated = IsUserAuthenticated(c)
				lastUpdate = GetAuthTokenLastUpdate(c)
				expired = IsAuthTokenExpired(c)
			})

			if id != tt.wantID {
				t.Errorf("GetAuthTokenID() = %q, want %q", id, tt.wantID)
			}
			if expired != tt.wantExpired {
				t.Errorf("IsAuthTokenExpired() = %v, want %v", expired, tt.wantExpired)
			}
			if wantAuthenticated := tt.wantID != ""; authenticated != wantAuthenticated {
				t.Errorf("IsUserAuthenticated() = %v, want %v", authenticated, wantAuthenticated)
			}
			if tt.wantID != "" {
				if userID != "user1" {
					t.Errorf("GetUserID() = %q, want user1", userID)
				}
				if lastUpdate.Unix() != 1700000000 {
					t.Errorf("GetAuthTokenLastUpdate() = %v", lastUpdate)
				}
			} else if userID != "" || lastUpdate.Unix() != 0 {
				t.Errorf("GetUserID() = %q, GetAuthTokenLastUpdate() = %v, want none", userID, lastUpdate)
			}
			entries := webtest.Hook.AllEntries()
			if logged := len(entries) > 0; logged != tt.wantLog {
				t.Errorf("logged = %v, want %v", logged, tt.wantLog)
			}
			for _, entry := range entries {
				if entry.Level != tt.wantLevel {
					t.Errorf("level of %q = %v, want %v", entry.Message, entry.Level, tt.wantLevel)
				}
			}
		})
	}
}

//nolint:paralleltest // reads the shared log hook webtest.Hook
func TestSaveAuthToken_DoesNotLogTheToken(t *testing.T) {
	tokens := map[string]string{
		"wrong secret": webtest.SignToken(t, "other", map[string]any{"sub": "user1"}),
		"expired": webtest.SignToken(t, testSecret,
			map[string]any{"sub": "user1", "exp": time.Now().Add(-time.Hour).Unix()}),
	}

	for name, token := range tokens {
		t.Run(name, func(t *testing.T) {
			webtest.Hook.Reset()

			serveWithToken(token, func(c *gin.Context) {})

			entries := webtest.Hook.AllEntries()
			if len(entries) == 0 {
				t.Fatal("nothing logged")
			}
			for _, entry := range entries {
				if strings.Contains(entry.Message, token) {
					t.Errorf("the message contains the token: %q", entry.Message)
				}
				for field, value := range entry.Data {
					if strings.Contains(fmt.Sprint(value), token) {
						t.Errorf("the field %q contains the token", field)
					}
				}
			}
		})
	}
}

func TestGetJWTToken_IgnoresOtherTypes(t *testing.T) {
	t.Parallel()

	c, _ := webtest.Context(http.MethodGet, "/", nil)
	c.Set(tokenKey, "not a token")

	if token := getJWTToken(c); token != nil {
		t.Errorf("getJWTToken() = %v, want nil", token)
	}
	if GetUserID(c) != "" || IsUserAuthenticated(c) {
		t.Error("a value which is not a token must not authenticate")
	}
}
