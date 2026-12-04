package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	ctxAuthToken "github.com/cygy-solutions/ginamite/api/context/authtoken"
	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/api/route/account"
	"github.com/cygy-solutions/ginamite/common/broker"
	"github.com/cygy-solutions/ginamite/common/ctxkey"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/queue"

	"github.com/gin-gonic/gin"
)

// confirmationAccounts is the storage of the accounts of the tests: only the confirmation is defined.
type confirmationAccounts struct {
	account.AccountsStorage

	confirmed bool
	err       error
}

func (a confirmationAccounts) IsUserConfirmed(context.Context, string) (bool, error) {
	return a.confirmed, a.err
}

// deletingTokens is the storage of the auth tokens of the tests: only the deletion is defined.
type deletingTokens struct {
	account.TokensStorage

	deleted *[]string
	err     error
}

func (tokens deletingTokens) DeleteTokenByID(_ context.Context, tokenID string) error {
	*tokens.deleted = append(*tokens.deleted, tokenID)

	return tokens.err
}

func TestServer_confirmation(t *testing.T) {
	t.Parallel()

	expiration := time.Now().Add(time.Hour)

	t.Run("IsConfirmed is the one of the storage of the accounts", func(t *testing.T) {
		t.Parallel()

		boom := errors.New("boom")
		for _, accounts := range []confirmationAccounts{{confirmed: true}, {confirmed: false}, {err: boom}} {
			s := NewServer()
			s.Account.Accounts = accounts

			if got, err := s.confirmation().IsConfirmed(t.Context(), "user-1"); got != accounts.confirmed || !errors.Is(err, accounts.err) {
				t.Errorf("IsConfirmed() = %v, %v, want %v, %v", got, err, accounts.confirmed, accounts.err)
			}
		}
	})

	for name, deleteErr := range map[string]error{"revoking": nil, "revoking when the token is deleted already": commonErrors.ErrNotFound, "revoking when the deletion fails": errors.New("boom")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var deleted []string
			memory := broker.NewMemory()
			s := NewServer()
			s.Queue = queue.New(memory)
			s.Account.Accounts = confirmationAccounts{}
			s.Account.Tokens = deletingTokens{deleted: &deleted, err: deleteErr}

			s.confirmation().Revoke(t.Context(), "token-1", expiration)

			if len(deleted) != 1 || deleted[0] != "token-1" {
				t.Errorf("tokens deleted = %v, want token-1", deleted)
			}
			if !s.RevokedTokens.IsRevoked("token-1") {
				t.Error("the token is not revoked in this instance at once")
			}
			if sent := memory.Sent(); len(sent) != 1 || sent[0].Topic != queue.TopicCache {
				t.Errorf("messages sent = %+v, want one for the other instances", sent)
			}
		})
	}

	t.Run("revoking without storage of the tokens", func(t *testing.T) {
		t.Parallel()

		s := NewServer()
		s.Queue = queue.New(broker.NewMemory())
		s.Account.Accounts = confirmationAccounts{}

		s.confirmation().Revoke(t.Context(), "token-1", expiration)

		if !s.RevokedTokens.IsRevoked("token-1") {
			t.Error("the token is not revoked")
		}
	})
}

// The confirmation of the server refuses and revokes the token of an account not confirmed, end to end with Parse.
func TestServer_confirmation_Parse(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "en.all.json"), []byte(`{"placeholder":"placeholder"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	engine, err := localization.Load(dir, []string{"en"})
	if err != nil {
		t.Fatal(err)
	}

	var deleted []string
	s := NewServer()
	s.Queue = queue.New(broker.NewMemory())
	s.Account.Accounts = confirmationAccounts{}
	s.Account.Tokens = deletingTokens{deleted: &deleted}

	router := gin.New()
	router.Use(ctxkey.Localization.Inject(engine), ctxLocale.Inject("en", []string{"en"}), ctxAuthToken.InjectRevoked(s.RevokedTokens.IsRevoked), ctxAuthToken.InjectConfirmation(s.confirmation()))
	router.Use(ctxAuthToken.Parse("secret", nil, true))
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })

	token := apitest.SignToken(t, "secret", "user-1", "token-1", false)
	statuses := make([]int, 2)
	for i := range statuses {
		req, _ := http.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		statuses[i] = recorder.Code
	}

	if statuses[0] != http.StatusForbidden || statuses[1] != http.StatusUnauthorized || len(deleted) != 1 {
		t.Errorf("statuses = %v, tokens deleted = %v, want a 403 then a 401 and the token deleted", statuses, deleted)
	}
}
