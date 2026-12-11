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

// TestCheckUsernameParameter_HanjieStar checks the cases of the username rules of hanjiestar#125 with its settings.
//
//nolint:paralleltest // changes account.testConfig
func TestCheckUsernameParameter_HanjieStar(t *testing.T) {
	const (
		alreadyExists = "error.registration.account.already_exists.reason"
		invalidChars  = "error.username.invalid_characters.reason"
	)

	tests := []struct {
		username string
		status   int
		reason   string // translation key the body must hold, if any.
	}{
		{"abc", http.StatusBadRequest, "error.username.minimum_characters.reason"},
		{strings.Repeat("a", 31), http.StatusBadRequest, "error.username.maximum_characters.reason"},
		{strings.Repeat("é", 30), http.StatusOK, ""},
		{"Anonymous12", http.StatusBadRequest, "error.username.reserved.reason"},
		{"john/doe", http.StatusBadRequest, invalidChars},
		{"john{doe", http.StatusBadRequest, invalidChars},
		{"https://tinyurl.com/", http.StatusPreconditionFailed, alreadyExists},
		{"tinyurl.com", http.StatusPreconditionFailed, alreadyExists},
		{"MyHTTPname", http.StatusPreconditionFailed, alreadyExists},
		{"okmeok.me", http.StatusPreconditionFailed, alreadyExists},
		{"BlogSpotter", http.StatusPreconditionFailed, alreadyExists},
		{"Schmidt42", http.StatusPreconditionFailed, alreadyExists},
		{"aceXlhyYuhB", http.StatusPreconditionFailed, alreadyExists},
		{"AvianAnalyst", http.StatusOK, ""},
		{"theoLord", http.StatusOK, ""},
		{"Schmi42", http.StatusOK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.username, func(t *testing.T) {
			setup(t)
			testConfig.Account.InvalidStringsForUsername = []string{"http", "://", "blogspot", "tinyurl", "ok.me"}
			testConfig.Account.MaximumUsernameLength = 30
			testConfig.Account.ReservedUsernamePattern = `Anonymous[0-9]+`

			c, recorder := newContext(nil)
			if got := CheckUsernameParameter(c, tt.username, "username"); got != (tt.status == http.StatusOK) {
				t.Fatalf("CheckUsernameParameter() = %v, want status %d", got, tt.status)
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
