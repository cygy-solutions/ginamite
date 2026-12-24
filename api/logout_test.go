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
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/queue"

	"github.com/gin-gonic/gin"
)

// logoutTokens is the storage of the auth tokens of a logout.
type logoutTokens struct {
	deletingTokens
}

func (logoutTokens) GetTokenExpirationDate(context.Context, string) (time.Time, error) {
	return time.Now().Add(time.Hour), nil
}

// A logout revokes its token in its own instance before the answer, whatever the queue delivers.
func TestServer_injectQueue_Logout(t *testing.T) {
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
		name      string
		noQueue   bool
		consumers int // the number of times the message is delivered to the instance
		deleteErr error
		want      int
	}{
		{name: "message not delivered", want: http.StatusNoContent},
		{name: "message delivered twice", consumers: 2, want: http.StatusNoContent},
		{name: "deletion failed", deleteErr: errors.New("boom"), want: http.StatusInternalServerError},
		{name: "no queue", noQueue: true, want: http.StatusNoContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var deleted []string
			memory := broker.NewMemory()
			s := NewServer()
			s.Queue = queue.New(memory)
			if tt.noQueue {
				s.Queue = nil
			}
			s.Account.Tokens = logoutTokens{deletingTokens{deleted: &deleted, err: tt.deleteErr}}
			for range tt.consumers {
				memory.Start(s.CreateConsumers())
			}

			router := gin.New()
			router.Use(ctxkey.Config.Inject(s.Config), s.injectQueue(), ctxkey.Localization.Inject(engine), ctxLocale.Inject("en", []string{"en"}))
			router.Use(ctxAuthToken.InjectRevoked(s.RevokedTokens.IsRevoked), account.Inject(&s.Account), ctxAuthToken.Parse("secret", nil, true))
			router.DELETE("/", account.Logout)

			token := apitest.SignToken(t, "secret", "user-1", "token-1", false)
			logout := func() int {
				req := httptest.NewRequest(http.MethodDelete, "/", nil)
				req.Header.Set("Authorization", "Bearer "+token)

				return apitest.Serve(router, req).Code
			}

			if got := logout(); got != tt.want {
				t.Errorf("status = %d, want %d", got, tt.want)
			}
			if !s.RevokedTokens.IsRevoked("token-1") {
				t.Error("the token is not revoked in the instance of the logout")
			}
			if got := logout(); got != http.StatusUnauthorized {
				t.Errorf("status of the next request = %d, want %d", got, http.StatusUnauthorized)
			}

			sent, wantSent := memory.Sent(), 1
			if tt.noQueue {
				wantSent = 0
			}
			if len(sent) != wantSent || (wantSent == 1 && sent[0].Topic != queue.TopicCache) {
				t.Errorf("messages sent = %+v, want %d for the other instances", sent, wantSent)
			}
			if errs := memory.Errors(); len(errs) != 0 {
				t.Errorf("errors of the consumers = %v", errs)
			}
		})
	}
}
