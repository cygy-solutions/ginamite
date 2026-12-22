package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/route/mail"
	"github.com/cygy-solutions/ginamite/common/config"
	"github.com/cygy-solutions/ginamite/common/config/environment"
	"github.com/cygy-solutions/ginamite/common/ctxkey"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/common/log/logtest"

	"github.com/gin-gonic/gin"
)

const (
	undeliverableSecret  = "a-test-secret-of-the-mail-check-32"
	undeliverableAddress = "john@example.com"
)

// noopMail is a storage of the mail check in which no account has the address.
type noopMail struct{}

func (noopMail) MarkEmailAddressUndeliverable(context.Context, string) ([]string, error) {
	return nil, nil
}

// undeliverableRouter returns the endpoint of the server, with the request logger of the server and the middlewares.
func undeliverableRouter(t *testing.T, s *Server, middlewares ...gin.HandlerFunc) *gin.Engine {
	t.Helper()

	router := gin.New()
	router.Use(s.requestLogger(), mail.Inject(s.Mail))
	router.Use(middlewares...)
	if err := s.addUndeliverableMail(router.Group("/v1")); err != nil {
		t.Fatal(err)
	}

	return router
}

// callUndeliverable sends the address with the secret and returns the status.
func callUndeliverable(router http.Handler, secret string) int {
	req := httptest.NewRequest(http.MethodPost, "/v1/mail/undeliverable", strings.NewReader(`{"email_address":"`+undeliverableAddress+`"}`))
	req.Header.Set("Authorization", "Bearer "+secret)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	return recorder.Code
}

func TestServer_addUndeliverableMail(t *testing.T) {
	t.Parallel()

	t.Run("no endpoint without secret, even with a storage", func(t *testing.T) {
		t.Parallel()

		s := NewServer()
		s.Mail = noopMail{}
		router := undeliverableRouter(t, s)

		if got := router.Routes(); len(got) != 0 {
			t.Errorf("routes = %+v, want none", got)
		}
		if got := callUndeliverable(router, ""); got != http.StatusNotFound {
			t.Errorf("status = %d, want %d", got, http.StatusNotFound)
		}
	})

	t.Run("a secret without storage is an error", func(t *testing.T) {
		t.Parallel()

		s := NewServer()
		s.Config.UndeliverableMail.Secret = undeliverableSecret

		err := s.addUndeliverableMail(gin.New().Group("/v1"))
		if err == nil || !strings.Contains(err.Error(), "undeliverable_mail.secret") || strings.Contains(err.Error(), undeliverableSecret) {
			t.Errorf("addUndeliverableMail() = %v, want an error naming the setting, without its value", err)
		}
	})

	t.Run("the secret opens the endpoint", func(t *testing.T) {
		t.Parallel()

		s := NewServer()
		s.Mail = noopMail{}
		s.Config.UndeliverableMail.Secret = undeliverableSecret
		router := undeliverableRouter(t, s)

		if got := callUndeliverable(router, undeliverableSecret); got != http.StatusNoContent {
			t.Errorf("status = %d, want %d", got, http.StatusNoContent)
		}
		if got := callUndeliverable(router, "wrong"); got != http.StatusUnauthorized {
			t.Errorf("wrong secret: status = %d, want %d", got, http.StatusUnauthorized)
		}
	})
}

// The calls are limited before the secret is checked: it can not be tried without limit.
func TestServer_addUndeliverableMail_LimitsTheWrongSecrets(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "en.all.json"), []byte(`{"placeholder":"placeholder"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	engine, err := localization.Load(dir, []string{"en"})
	if err != nil {
		t.Fatal(err)
	}

	s := NewServer()
	s.Mail = noopMail{}
	s.Config.UndeliverableMail.Secret = undeliverableSecret
	s.Config.APIRateLimiter.Limits.UndeliverableMail = config.RateLimitConfiguration{Requests: 2, Seconds: 3600}
	// The 429 is translated.
	router := undeliverableRouter(t, s, ctxkey.Localization.Inject(engine), ctxLocale.Inject("en", []string{"en"}))

	for i, want := range []int{http.StatusUnauthorized, http.StatusUnauthorized, http.StatusTooManyRequests} {
		if got := callUndeliverable(router, "wrong"); got != want {
			t.Errorf("call %d: status = %d, want %d", i+1, got, want)
		}
	}
}

// The default limit lets the 20 calls of a run of the mail check through.
func TestServer_addUndeliverableMail_Limit(t *testing.T) {
	t.Parallel()

	s := NewServer()
	s.Mail = noopMail{}
	s.Config.UndeliverableMail.Secret = undeliverableSecret
	router := undeliverableRouter(t, s)
	for i := range 20 {
		if got := callUndeliverable(router, undeliverableSecret); got != http.StatusNoContent {
			t.Fatalf("call %d: status = %d, want %d", i+1, got, http.StatusNoContent)
		}
	}

	s.Config.APIRateLimiter.Limits.UndeliverableMail = config.RateLimitConfiguration{}
	if router := undeliverableRouter(t, s); callUndeliverable(router, undeliverableSecret) != http.StatusNoContent {
		t.Error("no limit: the call is refused")
	}
}

// Neither the secret nor the address is logged, whatever the answer.
//
//nolint:paralleltest // changes log.Main
func TestServer_addUndeliverableMail_Log(t *testing.T) {
	hook, restore := logtest.Replace(&log.Main, slog.LevelDebug)
	defer restore()

	s := NewServer()
	s.Mail = noopMail{}
	s.Config.Environment = environment.Production
	s.Config.UndeliverableMail.Secret = undeliverableSecret
	router := undeliverableRouter(t, s)

	callUndeliverable(router, undeliverableSecret)
	callUndeliverable(router, "another-secret")

	entries := hook.AllEntries()
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want the two requests", entries)
	}
	logged := fmt.Sprintf("%+v", entries)
	for _, private := range []string{undeliverableSecret, "another-secret", undeliverableAddress} {
		if strings.Contains(logged, private) {
			t.Errorf("logged = %s, want it without %q", logged, private)
		}
	}
}
