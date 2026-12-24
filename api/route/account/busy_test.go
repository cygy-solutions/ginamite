package account

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"

	"github.com/gin-gonic/gin"
)

// withRequestDone runs the handler with a request whose context is already done.
func withRequestDone(handler gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithCancel(c.Request.Context())
		cancel()
		c.Request = c.Request.WithContext(ctx)
		handler(c)
	}
}

// withWaitOver runs the handler with a request whose longest wait for a password hash is already over.
func withWaitOver(handler gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer authentication.SetMaxPasswordHashWait(authentication.MaxPasswordHashWait())
		authentication.SetMaxPasswordHashWait(0)
		handler(c)
	}
}

// A request which ends, or waits for the longest time, before its turn to compute a password hash gets a 503 without
// body, whether the account exists or not, and saves nothing.
//
//nolint:paralleltest // changes account.testAccounts
func TestPasswordHashes_Busy(t *testing.T) {
	encrypted, err := authentication.EncryptPassword("Abcdefghij1")
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(err error) func() {
		return func() {
			testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(context.Context, string) (authentication.User, string, error) {
				return testUser, encrypted, err
			}
			testTokens.saveFn = func(context.Context, authentication.Details) (string, bool, error) {
				t.Error("a session is saved")
				return testTokenID, false, nil
			}
		}
	}
	empty := func(t *testing.T, body string) {
		t.Helper()
		if body != "" {
			t.Errorf("body = %q, want none", body)
		}
	}
	const login = `{"identifier":"john","password":"Abcdefghij1",` + loginDevice + `}`
	const password = `{"password":"Abcdefghij1"}`

	for _, tt := range []struct {
		handler gin.HandlerFunc
		testCase
	}{
		{LoginWithPassword, testCase{name: "login, known account", body: login, setup: lookup(nil)}},
		{LoginWithPassword, testCase{name: "login, unknown account", body: login, setup: lookup(commonErrors.ErrNotFound)}},
		{ResendRegistration, testCase{name: "resend, known account", body: login, setup: lookup(nil)}},
		{ResendRegistration, testCase{name: "resend, unknown account", body: login, setup: lookup(commonErrors.ErrNotFound)}},
		{RegisterWithPassword, testCase{name: "registration", body: registrationBody(), setup: func() {
			registerStubs{}.install()
			testAccounts.RegisterByEmailAddressFn = func(context.Context, string, string, string, string, string, string, string, string, string, authentication.Device) error {
				t.Error("an account is saved")
				return nil
			}
		}}},
		{UpdatePassword, testCase{name: "new password", userID: testUserID, body: password, setup: func() {
			testProcesses.CreateNewUpdatePasswordProcessFn = func(context.Context, string, string) (string, string, error) {
				t.Error("a process is saved")
				return "", "", nil
			}
		}}},
		{ValidateForgotPassword, testCase{name: "forgot password", id: "p", key: "k", body: password, setup: func() {
			forgotPasswordStubs{key: "k"}.install()
			testAccounts.UpdateUserPasswordFn = func(context.Context, string, string, bool) error {
				t.Error("a password is saved")
				return nil
			}
		}}},
		{UpdateEmailAddress, testCase{name: "new email address", userID: testUserID, body: `{"email_address":"new@example.com","password":"Abcdefghij1"}`, setup: func() {
			withUser(testUser, nil)()
			testAccounts.GetEncryptedPasswordByUserIDFn = func(context.Context, string) (string, error) { return encrypted, nil }
		}}},
	} {
		tt.want, tt.check = http.StatusServiceUnavailable, empty
		runCases(t, withRequestDone(tt.handler), []testCase{tt.testCase})
		tt.name += ", longest wait"
		runCases(t, withWaitOver(tt.handler), []testCase{tt.testCase})
	}
}

// The password of the account changed during the login, whose request ends before it is compared again: the session is
// deleted.
//
//nolint:paralleltest // changes account.testAccounts
func TestLoginWithPassword_BusyOnceTheTokenIsSaved(t *testing.T) {
	stored, err := authentication.EncryptPassword("Abcdefghij1")
	if err != nil {
		t.Fatal(err)
	}
	deleted := ""
	var cancel context.CancelFunc
	handler := func(c *gin.Context) {
		var ctx context.Context
		ctx, cancel = context.WithCancel(c.Request.Context())
		c.Request = c.Request.WithContext(ctx)
		LoginWithPassword(c)
	}

	runCases(t, handler, []testCase{{
		name: "login", body: `{"identifier":"john","password":"Abcdefghij1",` + loginDevice + `}`, want: http.StatusServiceUnavailable,
		setup: func() {
			testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(context.Context, string) (authentication.User, string, error) {
				return testUser, stored, nil
			}
			testTokens.saveFn = func(context.Context, authentication.Details) (string, bool, error) {
				stored = strings.Replace(stored, "t=2", "t=3", 1)
				cancel()
				return testTokenID, false, nil
			}
			testTokens.deleteFn = func(_ context.Context, tokenID string) error {
				deleted = tokenID
				return nil
			}
		},
	}})
	if deleted != testTokenID {
		t.Errorf("token deleted = %q, want %q", deleted, testTokenID)
	}
}
