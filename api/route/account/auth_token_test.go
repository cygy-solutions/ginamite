package account

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
)

const loginDevice = `"source":"web","device":{"type":"mobile","name":"iPhone"}`

// loginStubs defines the functions needed to create an authentication token.
func loginStubs() {
	testTokens.saveFn = func(context.Context, authentication.Details) (string, bool, error) { return testTokenID, false, nil }
	testTokens.deleteFn = func(context.Context, string) error { return nil }
}

//nolint:paralleltest // changes account.testAccounts
func TestLoginWithPassword(t *testing.T) {
	encrypted, err := authentication.EncryptPassword("Abcdefghij1")
	if err != nil {
		t.Fatalf("unable to encrypt the password: %v", err)
	}
	var looked string // the identifier given to the lookup.
	lookup := func(password string, err error) func() {
		return func() {
			testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(_ context.Context, identifier string) (authentication.User, string, error) {
				looked = identifier
				return testUser, password, err
			}
		}
	}
	lookupUser := func(user authentication.User, password string) func() {
		return func() {
			testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(context.Context, string) (authentication.User, string, error) {
				return user, password, nil
			}
		}
	}
	body := `{"identifier":"john","password":"Abcdefghij1",` + loginDevice + `}`

	runCases(t, LoginWithPassword, []testCase{
		{name: "storage of the accounts not defined", body: body, setup: withoutAccounts, want: http.StatusInternalServerError},
		{name: "missing identifier", body: `{"password":"x",` + loginDevice + `}`, setup: lookup(encrypted, nil), want: http.StatusBadRequest},
		{name: "spaces-only identifier", body: `{"identifier":"   ","password":"Abcdefghij1",` + loginDevice + `}`, setup: lookup("", commonErrors.ErrNotFound), want: http.StatusBadRequest, check: contains("error.login.identifier.not_found.reason")},
		{name: "identifier surrounded by spaces", body: `{"identifier":"  john  ","password":"Abcdefghij1",` + loginDevice + `}`, setup: all(lookup(encrypted, nil), loginStubs), want: http.StatusCreated, check: func(t *testing.T, _ string) {
			t.Helper()
			if looked != "john" {
				t.Errorf("looked up %q, want the identifier trimmed", looked)
			}
		}},
		{name: "missing password", body: `{"identifier":"john",` + loginDevice + `}`, setup: lookup(encrypted, nil), want: http.StatusBadRequest},
		{name: "missing source", body: `{"identifier":"john","password":"x","device":{"type":"mobile","name":"iPhone"}}`, setup: lookup(encrypted, nil), want: http.StatusBadRequest},
		{name: "missing device", body: `{"identifier":"john","password":"x","source":"web"}`, setup: lookup(encrypted, nil), want: http.StatusBadRequest},
		{name: "lookup error", body: body, setup: lookup("", errBoom), want: http.StatusBadRequest},
		{name: "wrong password", body: `{"identifier":"john","password":"Wrongpass1",` + loginDevice + `}`, setup: lookup(encrypted, nil), want: http.StatusBadRequest},
		{name: "token creation failure", body: body, setup: all(lookup(encrypted, nil), withoutTokens), want: http.StatusBadRequest},
		{name: "account not confirmed", body: body, setup: all(lookupUser(unconfirmedUser, encrypted), loginStubs), want: http.StatusForbidden, check: func(t *testing.T, body string) {
			t.Helper()
			contains("error.login.email_address_not_confirmed.reason", "error.login.email_address_not_confirmed.recovery")(t, body)
			if strings.Contains(body, "auth_token") {
				t.Errorf("body = %s, want no session", body)
			}
		}},
		{name: "account not confirmed with a wrong password", body: `{"identifier":"john","password":"Wrongpass1",` + loginDevice + `}`, setup: all(lookupUser(unconfirmedUser, encrypted), loginStubs), want: http.StatusBadRequest, check: func(t *testing.T, body string) {
			t.Helper()
			if strings.Contains(body, "not_confirmed") {
				t.Errorf("body = %s, want the generic login error", body)
			}
		}},
		{name: "account not confirmed when the confirmation is not required", body: body, setup: all(lookupUser(unconfirmedUser, encrypted), loginStubs, func() { testConfig.Account.EmailAddressMustBeConfirmed = false }), want: http.StatusCreated, check: contains("auth_token")},
		{name: "success", body: body, setup: all(lookup(encrypted, nil), loginStubs), want: http.StatusCreated, check: contains("auth_token")},
	})
}

//nolint:paralleltest // changes account.testTokens
func TestLogout(t *testing.T) {
	remove := func(err error) func() {
		return func() { testTokens.deleteFn = func(context.Context, string) error { return err } }
	}
	expiration := func(err error) func() {
		return func() {
			testTokens.expirationFn = func(context.Context, string) (time.Time, error) { return time.Now().Add(time.Hour), err }
		}
	}

	runCases(t, Logout, []testCase{
		{name: "storage not defined", setup: withoutTokens, userID: testUserID, want: http.StatusInternalServerError},
		{name: "unknown token", userID: testUserID, setup: remove(commonErrors.ErrNotFound), want: http.StatusNoContent},
		{name: "deletion error", userID: testUserID, setup: remove(errBoom), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, setup: remove(nil), want: http.StatusNoContent},
		{name: "success with expiration date", userID: testUserID, setup: all(remove(nil), expiration(nil)), want: http.StatusNoContent},
		{name: "success with expiration date error", userID: testUserID, setup: all(remove(nil), expiration(errBoom)), want: http.StatusNoContent},
	})
}

//nolint:paralleltest // changes account.testTokens
func TestGetAuthTokens(t *testing.T) {
	list := func(err error) func() {
		return func() {
			testTokens.ownedFn = func(context.Context, string) (any, error) { return []string{"t1"}, err }
		}
	}

	runCases(t, GetAuthTokens, []testCase{
		{name: "storage not defined", setup: withoutTokens, userID: testUserID, want: http.StatusInternalServerError},
		{name: "not found", userID: testUserID, setup: list(commonErrors.ErrNotFound), want: http.StatusNotFound},
		{name: "error", userID: testUserID, setup: list(errBoom), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, setup: list(nil), want: http.StatusOK, check: contains("t1")},
	})
}

//nolint:paralleltest // changes account.testTokens
func TestGetAuthToken(t *testing.T) {
	get := func(owner string, err error) func() {
		return func() {
			testTokens.ownedOneFn = func(context.Context, string) (any, string, error) { return "t1", owner, err }
		}
	}

	runCases(t, GetAuthToken, []testCase{
		{name: "storage not defined", setup: withoutTokens, userID: testUserID, id: "t1", want: http.StatusInternalServerError},
		{name: "not found", userID: testUserID, id: "t1", setup: get("", commonErrors.ErrNotFound), want: http.StatusNotFound},
		{name: "error", userID: testUserID, id: "t1", setup: get("", errBoom), want: http.StatusInternalServerError},
		{name: "token of another user", userID: testUserID, id: "t1", setup: get("someone-else", nil), want: http.StatusNotFound},
		{name: "success", userID: testUserID, id: "t1", setup: get(testUserID, nil), want: http.StatusOK, check: contains("t1")},
	})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestDeleteAuthToken(t *testing.T) {
	token := authentication.Token{UserID: testUserID, PrivateKey: "token-key"}

	runCases(t, DeleteAuthToken, []testCase{
		{name: "token of another user", userID: "someone-else", id: "t1", setup: deleteStubs(token, nil, nil), want: http.StatusNotFound},
		// The user deletes his own token: neither a manager nor a key, nothing is recorded.
		{name: "success", userID: testUserID, id: "t1", setup: deleteStubs(token, nil, nil), want: http.StatusOK, check: func(t *testing.T, _ string) {
			t.Helper()

			if len(testAudit.lines) != 0 {
				t.Errorf("lines = %+v, want none", testAudit.lines)
			}
		}},
	})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestDeleteAuthTokenWithKey(t *testing.T) {
	token := authentication.Token{UserID: testUserID, PrivateKey: "token-key"}

	runCases(t, DeleteAuthTokenWithKey, []testCase{
		{name: "missing key", id: "t1", setup: deleteStubs(token, nil, nil), want: http.StatusBadRequest},
		{name: "wrong key", id: "t1", key: "other", setup: deleteStubs(token, nil, nil), want: http.StatusBadRequest},
		{
			name: "success", id: "t1", key: "token-key", setup: deleteStubs(token, nil, nil), want: http.StatusOK,
			check: audited("token-key", "account.token.delete", "user/42", map[string]any{"token_id": "t1"}),
		},
	})
}

//nolint:paralleltest // changes account.testTokens
func TestUpdateAuthToken(t *testing.T) {
	const body = `{"name":"My phone","notifications":["new_login"]}`
	token := authentication.Token{UserID: testUserID}
	stubs := func(owner authentication.Token, getErr, updateErr error) func() {
		return func() {
			testTokens.detailsFn = func(context.Context, string) (authentication.Token, error) { return owner, getErr }
			testTokens.updateFn = func(context.Context, string, string, bool, []string) error { return updateErr }
		}
	}

	runCases(t, UpdateAuthToken, []testCase{
		{name: "storage not defined", userID: testUserID, id: "t1", body: body, setup: withoutTokens, want: http.StatusInternalServerError},
		{name: "missing name", userID: testUserID, id: "t1", body: `{}`, setup: stubs(token, nil, nil), want: http.StatusBadRequest},
		{name: "unsupported notification", userID: testUserID, id: "t1", body: `{"name":"x","notifications":["unknown"]}`, setup: stubs(token, nil, nil), want: http.StatusBadRequest},
		{name: "token not found", userID: testUserID, id: "t1", body: body, setup: stubs(token, commonErrors.ErrNotFound, nil), want: http.StatusNotFound},
		{name: "token of another user", userID: "someone-else", id: "t1", body: body, setup: stubs(token, nil, nil), want: http.StatusNotFound},
		{name: "update error", userID: testUserID, id: "t1", body: body, setup: stubs(token, nil, errBoom), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, id: "t1", body: body, setup: stubs(token, nil, nil), want: http.StatusOK},
	})
}

//nolint:paralleltest // changes account.testHooks
func TestRefreshAuthToken(t *testing.T) {
	runCases(t, RefreshAuthToken, []testCase{
		{name: "success", userID: testUserID, want: http.StatusOK, check: contains("auth_token")},
		{name: "refresh error", userID: testUserID, setup: func() {
			testHooks.ExtendTokenExpirationDateFromID = func(context.Context, string, time.Duration) error { return errBoom }
		}, want: http.StatusBadRequest},
	})
}

// legacyPassword is the SHA-512 crypt hash of Abcdefghij1, as the first versions of the package created it.
const legacyPassword = "$6$rounds=5000$abcdefghijklmnop$mzcQgvZBP9wLh4ZqOH0h1gWll.8f6RtvBXf6jk1vWRdqnRo3i4FGWvNswXhZxA6wv.No39/Bp04w2duhCpvQS0"

// TestLoginWithPassword_PasswordChanged checks the login whose password changes between its comparison and the save of
// the token.
//
//nolint:paralleltest // changes account.testAccounts
func TestLoginWithPassword_PasswordChanged(t *testing.T) {
	encrypt := func(password string) string {
		encrypted, err := authentication.EncryptPassword(password)
		if err != nil {
			t.Fatal(err)
		}

		return encrypted
	}
	stored, same, other := encrypt("Abcdefghij1"), encrypt("Abcdefghij1"), encrypt("Another-password1")
	body := `{"identifier":"john","password":"Abcdefghij1",` + loginDevice + `}`

	var password, deleted string
	var owner authentication.User
	var lookupErr error
	// change makes the account the one given once the token is saved.
	change := func(user authentication.User, changed string, err, deleteErr error) func() {
		return func() {
			password, deleted, owner, lookupErr = stored, "", testUser, nil
			testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(context.Context, string) (authentication.User, string, error) {
				return owner, password, lookupErr
			}
			testTokens.saveFn = func(context.Context, authentication.Details) (string, bool, error) {
				owner, password, lookupErr = user, changed, err

				return testTokenID, false, nil
			}
			testTokens.deleteFn = func(_ context.Context, tokenID string) error {
				deleted = tokenID

				return deleteErr
			}
		}
	}
	refused := func(t *testing.T, body string) {
		t.Helper()
		contains("error.login.unable.reason")(t, body)
		if strings.Contains(body, "auth_token") || deleted != testTokenID {
			t.Errorf("body = %s, token deleted = %q, want the token deleted and not returned", body, deleted)
		}
	}
	accepted := func(t *testing.T, body string) {
		t.Helper()
		contains("auth_token")(t, body)
		if deleted != "" {
			t.Errorf("token deleted = %q, want none", deleted)
		}
	}

	runCases(t, LoginWithPassword, []testCase{
		{name: "password removed", body: body, setup: change(testUser, "", nil, nil), want: http.StatusBadRequest, check: refused},
		{name: "password removed and token deleted already", body: body, setup: change(testUser, "", nil, commonErrors.ErrNotFound), want: http.StatusBadRequest, check: refused},
		{name: "password removed and deletion error", body: body, setup: change(testUser, "", nil, errBoom), want: http.StatusBadRequest, check: refused},
		{name: "another password", body: body, setup: change(testUser, other, nil, nil), want: http.StatusBadRequest, check: refused},
		{name: "another account", body: body, setup: change(authentication.User{ID: "someone-else"}, stored, nil, nil), want: http.StatusBadRequest, check: refused},
		{name: "lookup error", body: body, setup: change(testUser, stored, errBoom, nil), want: http.StatusBadRequest, check: refused},
		{name: "same password encrypted by another login", body: body, setup: change(testUser, same, nil, nil), want: http.StatusCreated, check: accepted},
		{name: "password kept", body: body, setup: change(testUser, stored, nil, nil), want: http.StatusCreated, check: accepted},
	})
}

// TestLoginWithPassword_PasswordChangedBeforeTheUpgrade checks that the hash is not upgraded, and the login refused,
// when the password is removed between its comparison and its upgrade.
//
//nolint:paralleltest // changes account.testAccounts
func TestLoginWithPassword_PasswordChangedBeforeTheUpgrade(t *testing.T) {
	var stored, deleted string
	setupAccount := func() {
		stored = legacyPassword
		testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(context.Context, string) (authentication.User, string, error) {
			return testUser, stored, nil
		}
		testAccounts.UpdateEncryptedPasswordByUserIDFn = func(_ context.Context, _, former, encrypted string) error {
			stored = "" // by a request at the same time
			if former != stored {
				return commonErrors.ErrNotFound
			}
			stored = encrypted

			return nil
		}
	}
	setupTokens := func() {
		testTokens.deleteFn = func(_ context.Context, tokenID string) error {
			deleted = tokenID

			return nil
		}
	}

	runCases(t, LoginWithPassword, []testCase{{
		name: "login", body: `{"identifier":"john","password":"Abcdefghij1",` + loginDevice + `}`,
		setup: all(setupAccount, loginStubs, setupTokens), want: http.StatusBadRequest, check: contains("error.login.unable.reason"),
	}})
	if stored != "" || deleted != testTokenID {
		t.Errorf("password = %q, token deleted = %q, want no password and the token deleted", stored, deleted)
	}
}

//nolint:paralleltest // changes account.testAccounts
func TestLoginWithPassword_UpgradesTheLegacyHash(t *testing.T) {
	const legacy = legacyPassword
	current, err := authentication.EncryptPassword("Abcdefghij1")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"identifier":"john","password":"Abcdefghij1",` + loginDevice + `}`

	run := func(stored string, updateErr error) (updated string, calls int) {
		lookup := func() {
			testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(context.Context, string) (authentication.User, string, error) {
				return testUser, stored, nil
			}
			testAccounts.UpdateEncryptedPasswordByUserIDFn = func(_ context.Context, userID, former, encrypted string) error {
				if userID != testUser.ID || former != stored {
					t.Errorf("user = %q, former = %q, want %q and %q", userID, former, testUser.ID, stored)
				}
				updated = encrypted
				calls++
				if updateErr == nil {
					stored = encrypted
				}

				return updateErr
			}
		}
		runCases(t, LoginWithPassword, []testCase{{name: "login", body: body, setup: all(lookup, loginStubs), want: http.StatusCreated, check: contains("auth_token")}})

		return updated, calls
	}

	t.Run("a legacy hash is replaced", func(t *testing.T) {
		updated, calls := run(legacy, nil)
		if calls != 1 || !strings.HasPrefix(updated, "$argon2id$") || !authentication.ComparePassword("Abcdefghij1", updated) {
			t.Errorf("calls = %d, updated = %q", calls, updated)
		}
	})

	t.Run("a current hash is kept", func(t *testing.T) {
		if _, calls := run(current, nil); calls != 0 {
			t.Errorf("calls = %d, want 0", calls)
		}
	})

	t.Run("a failure does not prevent the login", func(t *testing.T) {
		if _, calls := run(legacy, errBoom); calls != 1 {
			t.Errorf("calls = %d, want 1", calls)
		}
	})
}
