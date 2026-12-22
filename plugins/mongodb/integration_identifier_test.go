//go:build integration

package mongodb

import (
	"net/http"
	"testing"

	"github.com/cygy-solutions/ginamite/api/e2e"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
)

// TestIdentifier_Integration_Order checks, over HTTP on a real MongoDB server reachable at $MONGO_HOST:$MONGO_PORT
// (localhost:27017 if unset), that the login and the forgot password find the same account for the same identifier: with
// "@" by email address first, then by username; without, by username first.
func TestIdentifier_Integration_Order(t *testing.T) {
	t.Parallel()

	a := startUndeliverableAPI(t, "")

	// Each account has its own password: a login succeeds only on the account expected.
	password := func(username string) string { return "a-test-password-of-" + username }
	ids := map[string]string{}
	for username, emailAddress := range map[string]string{
		"john":             "john@example.com",
		"jane":             "jane@example.com",
		"jane@example.com": "other@example.com",
		"jim@home":         "jim@example.com",
	} {
		encrypted, err := authentication.EncryptPassword(password(username))
		if err != nil {
			t.Fatal(err)
		}
		user := model.NewUser()
		user.Username, user.Slug = username, username
		user.PrivateInfos.Email, user.PrivateInfos.IsEmailValid = emailAddress, true
		user.IdentificationMethods.Password = encrypted
		user.Settings.Locale = "en"
		if ids[username], err = user.Save(t.Context(), a.plugin.database()); err != nil {
			t.Fatalf("Save() = %v", err)
		}
	}

	// No more than 5 identifiers: the forgot password is limited to 5 requests a minute.
	for _, tt := range []struct{ name, identifier, username string }{
		{"username", "john", "john"},
		{"email address", "john@example.com", "john"},
		{"email address and username of two accounts", "jane@example.com", "jane"},
		{"email address and username of two accounts, another case", "Jane@Example.com", "jane"},
		{"username with @ and no email address", "jim@home", "jim@home"},
	} {
		login := a.NewRequest(t)
		login.Method = http.MethodPost
		login.Endpoint = "/auth/login"
		login.Body = e2e.H{"identifier": tt.identifier, "password": password(tt.username), "source": "web", "device": e2e.H{"type": "browser", "name": "test"}}
		login.Created()

		var process struct {
			ID string `json:"id"`
		}
		forgotPassword := a.NewRequest(t)
		forgotPassword.Method = http.MethodPost
		forgotPassword.Endpoint = "/forgotPassword"
		forgotPassword.Body = e2e.H{"identifier": tt.identifier}
		forgotPassword.Response = &process
		forgotPassword.OK()

		saved := &model.ForgotPasswordProcess{}
		if err := saved.GetByID(t.Context(), process.ID, a.plugin.database()); err != nil {
			t.Errorf("%s: no process of the forgot password: %v", tt.name, err)
			continue
		}
		if got := saved.UserID.Hex(); got != ids[tt.username] {
			t.Errorf("%s: forgot password of the account %s, want %s, the one of the login", tt.name, got, ids[tt.username])
		}
	}
}
