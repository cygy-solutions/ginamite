package account

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
)

//nolint:paralleltest // changes account.testAccounts
func TestResendRegistration(t *testing.T) {
	encrypted, err := authentication.EncryptPassword("Abcdefghij1")
	if err != nil {
		t.Fatalf("unable to encrypt the password: %v", err)
	}

	var looked string // the identifier given to the lookup.
	lookup := func(user authentication.User, err error) func() {
		return func() {
			testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(_ context.Context, identifier string) (authentication.User, string, error) {
				looked = identifier
				return user, encrypted, err
			}
		}
	}

	// The codes the storage renewed, by user, and the address of the last one.
	var renewed map[string]string
	var renewedAddress string
	renew := func(err error) func() {
		return func() {
			renewed = map[string]string{}
			testAccounts.RenewRegistrationCodeFn = func(_ context.Context, userID, emailAddress, code string) error {
				renewed[userID] = code
				renewedAddress = emailAddress
				return err
			}
		}
	}

	body := `{"identifier":"john","password":"Abcdefghij1"}`
	bodies := map[string]string{}
	keep := func(name string) func(*testing.T, string) {
		return func(_ *testing.T, body string) { bodies[name] = body }
	}

	runCases(t, ResendRegistration, []testCase{
		{name: "storage of the accounts not defined", body: body, setup: withoutAccounts, want: http.StatusInternalServerError},
		{name: "confirmation not required", body: body, setup: all(lookup(unconfirmedUser, nil), renew(nil), func() { testConfig.Account.EmailAddressMustBeConfirmed = false }), want: http.StatusNotFound, check: func(t *testing.T, _ string) {
			t.Helper()
			if len(renewed) != 0 {
				t.Errorf("renewed = %v, want none", renewed)
			}
		}},
		{name: "missing identifier", body: `{"password":"Abcdefghij1"}`, setup: lookup(unconfirmedUser, nil), want: http.StatusBadRequest},
		{name: "spaces-only identifier", body: `{"identifier":"   ","password":"Abcdefghij1"}`, setup: all(lookup(authentication.User{}, commonErrors.ErrNotFound), renew(nil)), want: http.StatusBadRequest, check: contains("error.login.identifier.not_found.reason")},
		{name: "identifier surrounded by spaces", body: `{"identifier":"  john  ","password":"Abcdefghij1"}`, setup: all(lookup(unconfirmedUser, nil), renew(nil)), want: http.StatusOK, check: func(t *testing.T, _ string) {
			t.Helper()
			if looked != "john" {
				t.Errorf("looked up %q, want the identifier trimmed", looked)
			}
		}},
		{name: "missing password", body: `{"identifier":"john"}`, setup: lookup(unconfirmedUser, nil), want: http.StatusBadRequest},
		{name: "unknown account", body: body, setup: all(lookup(authentication.User{}, commonErrors.ErrNotFound), renew(nil)), want: http.StatusBadRequest, check: keep("unknown")},
		{name: "wrong password", body: `{"identifier":"john","password":"Wrongpass1"}`, setup: all(lookup(unconfirmedUser, nil), renew(nil)), want: http.StatusBadRequest, check: func(t *testing.T, body string) {
			t.Helper()
			keep("wrong")(t, body)
			if len(renewed) != 0 {
				t.Errorf("renewed = %v, want none", renewed)
			}
		}},
		{name: "account already confirmed", body: body, setup: all(lookup(testUser, nil), renew(nil)), want: http.StatusPreconditionFailed, check: func(t *testing.T, _ string) {
			t.Helper()
			if len(renewed) != 0 {
				t.Errorf("renewed = %v, want none", renewed)
			}
		}},
		{name: "renewal failure", body: body, setup: all(lookup(unconfirmedUser, nil), renew(errBoom)), want: http.StatusInternalServerError},
		{name: "success", body: body, setup: all(lookup(unconfirmedUser, nil), renew(nil)), want: http.StatusOK, check: func(t *testing.T, body string) {
			t.Helper()
			contains("status.registration.email_sent_again")(t, body)
			if strings.Contains(body, renewed[testUserID]) {
				t.Errorf("body = %s, want the key sent by email only", body)
			}
			if len(renewed[testUserID]) != authentication.RegisterCodeLength || len(renewed) != 1 {
				t.Errorf("renewed = %v, want one new code of the user", renewed)
			}
			if renewedAddress != unconfirmedUser.EmailAddress {
				t.Errorf("address = %q, want the one the code is sent to", renewedAddress)
			}
		}},
		{name: "success in the test environment", body: body, setup: all(lookup(unconfirmedUser, nil), renew(nil), inTestEnvironment), want: http.StatusOK, check: func(t *testing.T, body string) {
			t.Helper()
			contains(`"key":"`+renewed[testUserID]+`"`, `"id":"`+testUserID+`"`)(t, body)
		}},
	})

	// A wrong password and an unknown account get the same error, so that it never tells whether an account exists.
	if bodies["unknown"] == "" || bodies["unknown"] != bodies["wrong"] {
		t.Errorf("unknown account: %q, wrong password: %q, want the same error", bodies["unknown"], bodies["wrong"])
	}
}
