package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ctxAuthToken "github.com/cygy-solutions/ginamite/api/context/authtoken"
	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/api/route/account"
	"github.com/cygy-solutions/ginamite/api/route/user"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/broker"
	"github.com/cygy-solutions/ginamite/common/ctxkey"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/queue"

	"github.com/gin-gonic/gin"
)

// sessionsStorage has the sessions "current" and "other" of the account "user-1", and the process of the link.
type sessionsStorage struct {
	account.TokensStorage
	account.ProcessesStorage
	account.AccountsStorage
	user.Storage

	process string
}

func (s sessionsStorage) DeleteTokensByUserID(context.Context, string) (map[string]time.Time, error) {
	return map[string]time.Time{"current": time.Now().Add(time.Hour), "other": time.Now().Add(time.Hour)}, nil
}

func (s sessionsStorage) DeleteOtherTokensByUserID(ctx context.Context, userID, keptTokenID string) (map[string]time.Time, error) {
	tokens, err := s.DeleteTokensByUserID(ctx, userID)
	delete(tokens, keptTokenID)

	return tokens, err
}

func (s sessionsStorage) VerifyProcess(context.Context, string, string) (authentication.Process, error) {
	return authentication.Process{UserID: "user-1", Type: s.process}, nil
}

func (s sessionsStorage) DeleteProcessByID(context.Context, string) error { return nil }

func (s sessionsStorage) DeleteForgotPasswordProcessByUserID(context.Context, string) error {
	return nil
}

func (s sessionsStorage) DeleteUpdateProcessesByUserID(context.Context, string) error { return nil }

func (s sessionsStorage) GetUserDetailsByID(context.Context, string) (authentication.User, error) {
	return authentication.User{ID: "user-1", EmailAddress: "jane@example.com"}, nil
}

func (s sessionsStorage) GetRegistrationDetails(context.Context, string) (*authentication.Details, error) {
	return &authentication.Details{EmailAddress: "jane@example.com"}, nil
}

func (s sessionsStorage) CancelUserRegistration(context.Context, string, string, string) error {
	return nil
}

func (s sessionsStorage) UpdateUserPassword(context.Context, string, string, bool) error { return nil }

func (s sessionsStorage) UpdatePasswordByAdmin(context.Context, string, string) error { return nil }

func (s sessionsStorage) DeleteUserByID(context.Context, string) error { return nil }

func (s sessionsStorage) DisableUserByID(context.Context, string) (authentication.User, error) {
	return authentication.User{ID: "user-1"}, nil
}

// The sessions of an account end in the instance before its answer, whatever the queue delivers.
func TestServer_injectQueue_Sessions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "en.all.json"), []byte(`{"placeholder":"placeholder"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	engine, err := localization.Load(dir, []string{"en"})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		handler gin.HandlerFunc
		process string
		body    string
		session string // the session of the request, if any.
		kept    bool   // the current session is kept.
	}{
		{name: "password, current session", handler: account.ValidateUpdatePassword, process: authentication.ProcessUpdatePassword, session: "current", kept: true},
		{name: "password, no session", handler: account.ValidateUpdatePassword, process: authentication.ProcessUpdatePassword},
		{name: "password by a manager", handler: user.AdminUpdatePassword, body: `{"password":"secret"}`},
		{name: "deletion", handler: account.ValidateDeleteAccount, process: authentication.ProcessDeleteAccount, session: "current"},
		{name: "deletion by a manager", handler: user.AdminDelete},
		{name: "disabling", handler: account.ValidateDisableAccount, process: authentication.ProcessDisableAccount, session: "current"},
		{name: "disabling by a manager", handler: user.AdminDisable},
		{name: "cancellation of the registration", handler: account.CancelRegistration},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			storage := sessionsStorage{process: tt.process}
			s := NewServer()
			s.Config.JWT.Secret = "secret"
			s.Queue = queue.New(broker.NewMemory())
			s.Account.Tokens, s.Account.Processes, s.Account.Accounts, s.Users = storage, storage, storage, storage

			router := gin.New()
			router.Use(ctxkey.Config.Inject(s.Config), s.injectQueue(), ctxkey.Localization.Inject(engine), ctxLocale.Inject("en", []string{"en"}))
			router.Use(ctxAuthToken.InjectRevoked(s.RevokedTokens.IsRevoked), account.Inject(&s.Account), user.Inject(s.Users))
			router.PUT("/:id/:key", tt.handler)
			router.GET("/", ctxAuthToken.Parse("secret", nil, true), func(c *gin.Context) { c.Status(http.StatusOK) })

			send := func(method, target, session, body string) int {
				req := httptest.NewRequest(method, target, strings.NewReader(body))
				if session != "" {
					req.Header.Set("Authorization", "Bearer "+apitest.SignToken(t, "secret", "user-1", session, false))
				}

				return apitest.Serve(router, req).Code
			}

			if got := send(http.MethodPut, "/id/key", tt.session, tt.body); got != http.StatusOK {
				t.Fatalf("status = %d, want %d", got, http.StatusOK)
			}

			want := http.StatusUnauthorized
			if got := send(http.MethodGet, "/", "other", ""); got != want {
				t.Errorf("status of the other session = %d, want %d", got, want)
			}
			if tt.kept {
				want = http.StatusOK
			}
			if got := send(http.MethodGet, "/", "current", ""); got != want {
				t.Errorf("status of the current session = %d, want %d", got, want)
			}
		})
	}
}
