package validator

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/common/log/logtest"
)

func TestAPIClient(t *testing.T) {
	t.Parallel()

	var accept string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept = r.Header.Get("Accept")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := apiClient(server.URL, 1500, 2)

	if client.RetryCount != 2 {
		t.Errorf("RetryCount = %d, want 2", client.RetryCount)
	}
	if want := 1500 * time.Millisecond; client.GetClient().Timeout != want {
		t.Errorf("Timeout = %v, want %v", client.GetClient().Timeout, want)
	}
	if _, err := client.R().Get("/"); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if accept != "application/json" {
		t.Errorf("Accept header = %q, want application/json", accept)
	}
}

func TestExtractClaimsFromJWTToken(t *testing.T) {
	t.Parallel()

	validator := NewGoogleTokenValidator("id", "v3", 1000, 0, false)
	payload := func(s string) string { return "a." + base64.RawURLEncoding.EncodeToString([]byte(s)) + ".c" }

	tests := []struct {
		name  string
		token string
		want  bool
	}{
		{"valid", payload(`{"sub":"user"}`), true},
		{"wrong number of segments", "a.b", false},
		{"payload not base64", "a.%%%.c", false},
		{"payload not json", payload("nope"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var claims struct {
				Sub string `json:"sub"`
			}

			if got := extractClaimsFromJWTToken(tt.token, &claims, validator); got != tt.want {
				t.Fatalf("extractClaimsFromJWTToken() = %v, want %v", got, tt.want)
			}
			if tt.want && claims.Sub != "user" {
				t.Errorf("Sub = %q, want user", claims.Sub)
			}
		})
	}
}

//nolint:paralleltest // replaces log.Main
func TestLogResponseToken(t *testing.T) {
	hook, restore := logtest.Replace(&log.Main, slog.LevelDebug)
	t.Cleanup(restore)

	requestURL := "http://127.0.0.1/?access_token=user-token&client_secret=app-secret"
	transportErr := &url.Error{Op: "Get", URL: requestURL, Err: errors.New("boom")}

	tests := []struct {
		name      string
		status    int
		err       error
		want      bool
		wantLevel slog.Level
	}{
		{"ok", http.StatusOK, nil, true, 0},
		{"token refused", http.StatusBadRequest, nil, false, slog.LevelWarn},
		{"token unauthorized", http.StatusUnauthorized, nil, false, slog.LevelWarn},
		{"provider failure", http.StatusInternalServerError, nil, false, slog.LevelError},
		{"transport error", http.StatusOK, transportErr, false, slog.LevelError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hook.Reset()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
			}))
			defer server.Close()

			response, err := apiClient(server.URL, 1000, 0).R().Get("/")
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}

			validator := NewFacebookTokenValidator("id", "secret", "v3", 1000, 0, false)
			if got := logResponseToken(validator, response, tt.err); got != tt.want {
				t.Errorf("logResponseToken() = %v, want %v", got, tt.want)
			}

			entries := hook.AllEntries()
			if tt.want {
				if len(entries) != 0 {
					t.Errorf("entries = %v, want none", entries)
				}
				return
			}
			if len(entries) != 1 || entries[0].Level != tt.wantLevel {
				t.Fatalf("entries = %v, want one at %v", entries, tt.wantLevel)
			}
			for _, secret := range []string{"user-token", "app-secret", requestURL} {
				if logged := fmt.Sprint(entries); strings.Contains(logged, secret) {
					t.Errorf("the log holds %q: %s", secret, logged)
				}
			}
		})
	}
}

//nolint:paralleltest // replaces log.Main and os.Stderr, where the default logger of resty writes
func TestValidators_NeverLogTheSecretsOfAFailedRequest(t *testing.T) {
	hook, restore := logtest.Replace(&log.Main, slog.LevelDebug)
	t.Cleanup(restore)

	stderrReader, stderrWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = stderrWriter
	t.Cleanup(func() { os.Stderr = stderr })

	// Nothing listens on this port: resty retries, then fails, with the URL of the request in its error.
	validators := []TokenValidator{
		&facebookTokenValidator{client: apiClient("http://127.0.0.1:1/", 200, 1), applicationID: "app-id", applicationSecret: "app-secret"},
		&googleTokenValidator{client: apiClient("http://127.0.0.1:1/", 200, 1), clientID: "client-id"},
	}
	for _, validator := range validators {
		if _, ok := validator.VerifyTokenAndExtractInfos("user-token"); ok {
			t.Fatalf("%s validated a token without its provider", validator.SourceName())
		}
	}

	_ = stderrWriter.Close()
	written, _ := io.ReadAll(stderrReader)
	logged := string(written) + fmt.Sprint(hook.AllEntries())
	for _, secret := range []string{"user-token", "app-secret"} {
		if strings.Contains(logged, secret) {
			t.Errorf("the log holds %q: %s", secret, logged)
		}
	}
	if len(hook.AllEntries()) != len(validators) {
		t.Errorf("entries = %v, want the error of each validator", hook.AllEntries())
	}
}

func TestLogParseToken(t *testing.T) {
	t.Parallel()

	validator := NewGoogleTokenValidator("id", "v3", 1000, 0, false)

	var value map[string]any
	if !logParseToken(validator, []byte(`{"a":1}`), &value) || value["a"] == nil {
		t.Errorf("logParseToken() must parse a valid payload, got %v", value)
	}
	if logParseToken(validator, []byte("nope"), &value) {
		t.Error("logParseToken() = true, want false for an invalid payload")
	}
}
