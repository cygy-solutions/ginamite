package account

import (
	"net/http"
	"strings"
	"testing"
)

//nolint:paralleltest // changes account.testConfig
func TestCheckUsernameParameter(t *testing.T) {
	const alreadyExists = "error.registration.account.already_exists.reason"

	tests := []struct {
		name     string
		username string
		forbid   []string
		maximum  int
		reserved string
		want     bool
		status   int
		reason   string // translation key the body must hold, if any.
	}{
		{name: "empty", username: "", status: http.StatusBadRequest, reason: "error.username.not_found.reason"},
		{name: "too short", username: "ab", status: http.StatusBadRequest, reason: "error.username.minimum_characters.reason"},
		{name: "too short in characters", username: "éé", status: http.StatusBadRequest, reason: "error.username.minimum_characters.reason"},
		{name: "invalid characters", username: "john/doe", status: http.StatusBadRequest, reason: "error.username.invalid_characters.reason"},
		{name: "forbidden string", username: "superAdmin42", forbid: []string{"admin"}, status: http.StatusPreconditionFailed, reason: alreadyExists},
		{name: "consonants only", username: "bcdfghjk", status: http.StatusPreconditionFailed, reason: alreadyExists},
		{name: "random case", username: "tytHRBCWGz", status: http.StatusPreconditionFailed, reason: alreadyExists},
		{name: "forbidden string with invalid characters", username: "https://tinyurl.com/", forbid: []string{"tinyurl"}, status: http.StatusPreconditionFailed, reason: alreadyExists},
		{name: "spam pattern with invalid characters", username: "tytHRBCWGz/", status: http.StatusPreconditionFailed, reason: alreadyExists},
		{name: "forbidden string too short", username: "ok", forbid: []string{"ok"}, status: http.StatusPreconditionFailed, reason: alreadyExists},
		{name: "forbidden string too long", username: strings.Repeat("a", 31) + "http", forbid: []string{"http"}, maximum: 30, status: http.StatusPreconditionFailed, reason: alreadyExists},
		{name: "forbidden string reserved", username: "Anonymous12", forbid: []string{"anonymous"}, reserved: `Anonymous[0-9]+`, status: http.StatusPreconditionFailed, reason: alreadyExists},
		{name: "too long", username: strings.Repeat("a", 31), maximum: 30, status: http.StatusBadRequest, reason: "error.username.maximum_characters.reason"},
		{name: "maximum in characters", username: strings.Repeat("é", 30), maximum: 30, want: true, status: http.StatusOK},
		{name: "no maximum", username: strings.Repeat("a", 31), want: true, status: http.StatusOK},
		{name: "reserved", username: "Anonymous12", reserved: `Anonymous[0-9]+`, status: http.StatusBadRequest, reason: "error.username.reserved.reason"},
		{name: "not reserved", username: "Anonymous12b", reserved: `Anonymous[0-9]+`, want: true, status: http.StatusOK},
		{name: "email address", username: "john@example.com", status: http.StatusBadRequest, reason: "error.username.email_address.reason"},
		{name: "email address in upper case with a tag", username: "JOHN+news@mail.example.co", status: http.StatusBadRequest, reason: "error.username.email_address.reason"},
		{name: "email address in full-width characters", username: "john＠example．com", status: http.StatusBadRequest, reason: "error.username.email_address.reason"},
		{name: "email address too long", username: strings.Repeat("a", 31) + "@example.com", maximum: 30, status: http.StatusBadRequest, reason: "error.username.email_address.reason"},
		{name: "email address with invalid characters", username: "o'neil@example.com", status: http.StatusBadRequest, reason: "error.username.email_address.reason"},
		{name: "email address with a space in a quoted name", username: `"john doe"@example.com`, status: http.StatusBadRequest, reason: "error.username.email_address.reason"},
		{name: "email address with @ in a quoted name", username: `"john@doe"@example.com`, status: http.StatusBadRequest, reason: "error.username.email_address.reason"},
		{name: "forbidden string in an email address", username: "john@tinyurl.com", forbid: []string{"tinyurl"}, status: http.StatusPreconditionFailed, reason: alreadyExists},
		{name: "@ at the start", username: "@bob", want: true, status: http.StatusOK},
		{name: "@ at the start and a dot", username: "@bob.b", want: true, status: http.StatusOK},
		{name: "@ at the end", username: "bob.b@", want: true, status: http.StatusOK},
		{name: "@ without a domain", username: "bob@home", want: true, status: http.StatusOK},
		{name: "@ and a dot at the end", username: "bob@home.", want: true, status: http.StatusOK},
		{name: "@ in a sentence", username: "bob @ home.b", want: true, status: http.StatusOK},
		{name: "valid", username: "Cyril", want: true, status: http.StatusOK},
		{name: "valid in characters", username: "éééé", want: true, status: http.StatusOK},
		{name: "valid long", username: "AvianAnalyst", want: true, status: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			testConfig.Account.InvalidStringsForUsername = tt.forbid
			testConfig.Account.MaximumUsernameLength = tt.maximum
			testConfig.Account.ReservedUsernamePattern = tt.reserved

			c, recorder := newContext(nil)
			if got := CheckUsernameParameter(c, tt.username, "username"); got != tt.want {
				t.Fatalf("CheckUsernameParameter() = %v, want %v", got, tt.want)
			}
			c.Writer.WriteHeaderNow()
			if recorder.Code != tt.status {
				t.Errorf("status = %d, want %d", recorder.Code, tt.status)
			}
			if !strings.Contains(recorder.Body.String(), tt.reason) {
				t.Errorf("body %q must contain %q", recorder.Body.String(), tt.reason)
			}
		})
	}
}

//nolint:paralleltest // changes account.testConfig
func TestDoesUsernameContainForbiddenStrings(t *testing.T) {
	setup(t)
	testConfig.Account.InvalidStringsForUsername = []string{"Admin", "root"}

	tests := []struct {
		username string
		want     bool
	}{
		{"john", false},
		{"theADMIN", true},
		{"ROOTuser", true},
	}
	for _, tt := range tests {
		t.Run(tt.username, func(t *testing.T) {
			c, _ := newContext(nil)
			if got := doesUsernameContainForbiddenStrings(c, tt.username); got != tt.want {
				t.Errorf("doesUsernameContainForbiddenStrings(%q) = %v, want %v", tt.username, got, tt.want)
			}
		})
	}
}

func TestIsUsernamePatternAccepted(t *testing.T) {
	t.Parallel()

	accepted := []string{"Cyril", "keitaro", "AvianAnalyst", "MartinEdush", "theoLord", "ScottLat", "cloudcolors", "FredLand"}
	rejected := []string{"tytHRBCWGz", "CbIVUrts", "bTrAPIQFaIyQv", "zhZmjyKf", "XnTfybBSz", "wCOdjEca", strings.Repeat("b", 8)}

	for _, username := range accepted {
		t.Run("accepted/"+username, func(t *testing.T) {
			t.Parallel()

			if !isUsernamePatternAccepted(username) {
				t.Errorf("isUsernamePatternAccepted(%q) = false, want true", username)
			}
		})
	}
	for _, username := range rejected {
		t.Run("rejected/"+username, func(t *testing.T) {
			t.Parallel()

			if isUsernamePatternAccepted(username) {
				t.Errorf("isUsernamePatternAccepted(%q) = true, want false", username)
			}
		})
	}
}
