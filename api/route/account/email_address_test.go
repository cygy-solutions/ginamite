package account

import (
	"context"
	"net/http"
	"testing"
)

//nolint:paralleltest // changes account.testProcesses
func TestUpdateEmailAddress(t *testing.T) {
	const body = `{"email_address":"new@example.com"}`
	create := func(err error) func() {
		return func() {
			testProcesses.CreateNewUpdateEmailAddressProcessFn = func(context.Context, string, string) (string, string, error) {
				return "process-id", "process-key", err
			}
		}
	}

	used := func(exists bool, err error) func() {
		return func() {
			testAccounts.DoesAccountWithEmailAddressExistFn = func(_ context.Context, emailAddress string) (bool, error) {
				return exists && emailAddress == "new@example.com", err
			}
		}
	}

	runCases(t, UpdateEmailAddress, []testCase{
		{name: "storage of the accounts not defined", userID: testUserID, body: body, setup: all(create(nil), withoutAccounts), want: http.StatusInternalServerError},
		{name: "storage of the processes not defined", userID: testUserID, body: body, setup: all(withUser(testUser, nil), withoutProcesses), want: http.StatusInternalServerError},
		{name: "missing email address", userID: testUserID, body: `{}`, setup: all(withUser(testUser, nil), create(nil)), want: http.StatusBadRequest},
		{name: "invalid email address", userID: testUserID, body: `{"email_address":"new"}`, setup: all(withUser(testUser, nil), create(nil)), want: http.StatusBadRequest},
		{
			name: "spaces-only email address", userID: testUserID, body: `{"email_address":"   "}`, setup: all(withUser(testUser, nil), create(nil)),
			want: http.StatusBadRequest, check: contains("error.registration.email.not_found.reason"),
		},
		{
			name: "padded email address", userID: testUserID, body: `{"email_address":" new@example.com "}`, setup: all(withUser(testUser, nil), create(nil), inTestEnvironment, func() {
				testProcesses.CreateNewUpdateEmailAddressProcessFn = func(_ context.Context, _, emailAddress string) (string, string, error) {
					return "process-id", "stored " + emailAddress + ".", nil
				}
			}),
			want: http.StatusOK, check: contains("stored new@example.com."),
		},
		{name: "user error", userID: testUserID, body: body, setup: all(withUser(testUser, errBoom), create(nil)), want: http.StatusInternalServerError},
		{name: "same email address", userID: testUserID, body: `{"email_address":"JOHN@example.com"}`, setup: all(withUser(testUser, nil), create(nil)), want: http.StatusBadRequest},
		{
			name: "email address of another account", userID: testUserID, body: body, setup: all(withUser(testUser, nil), create(nil), used(true, nil)),
			want: http.StatusPreconditionFailed, check: contains("error.registration.account.already_exists.reason"),
		},
		{name: "lookup of the email address error", userID: testUserID, body: body, setup: all(withUser(testUser, nil), create(nil), used(false, errBoom)), want: http.StatusInternalServerError},
		{name: "process error", userID: testUserID, body: body, setup: all(withUser(testUser, nil), create(errBoom)), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, body: body, setup: all(withUser(testUser, nil), create(nil)), want: http.StatusOK},
		{
			name: "success in test environment", userID: testUserID, body: body, setup: all(withUser(testUser, nil), create(nil), inTestEnvironment),
			want: http.StatusOK, check: contains("process-id", "process-key"),
		},
	})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestValidateUpdateEmailAddress(t *testing.T) {
	var deleted, updated bool
	taken := func(exists bool, err error) func() {
		return func() {
			processStubs{}.install()
			deleted, updated = false, false
			testAccounts.DoesAccountWithEmailAddressExistFn = func(_ context.Context, emailAddress string) (bool, error) {
				return exists && emailAddress == "value", err
			}
			testProcesses.DeleteProcessByIDFn = func(context.Context, string) error { deleted = true; return nil }
			testAccounts.UpdateUserEmailAddressFn = func(context.Context, string, string) error { updated = true; return nil }
		}
	}
	refused := func(wantDeleted bool) func(*testing.T, string) {
		return func(t *testing.T, _ string) {
			t.Helper()
			if updated || deleted != wantDeleted {
				t.Errorf("updated = %v, deleted = %v, want the address kept and the request deleted: %v", updated, deleted, wantDeleted)
			}
		}
	}

	runCases(t, ValidateUpdateEmailAddress, []testCase{
		{
			name: "address taken by another account since the request", id: "process", key: "secret", setup: taken(true, nil),
			want: http.StatusPreconditionFailed, check: refused(true),
		},
		{name: "lookup of the address error", id: "process", key: "secret", setup: taken(false, errBoom), want: http.StatusBadRequest, check: refused(false)},
		{name: "missing process", want: http.StatusBadRequest},
		{
			name: "success", id: "process", key: "secret", setup: processStubs{}.install, want: http.StatusOK,
			check: audited("secret", "account.update_email.validate", "user/42", map[string]any{"email_address": "value"}),
		},
		{name: "update error", id: "process", key: "secret", setup: processStubs{updateErr: errBoom}.install, want: http.StatusBadRequest},
	})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestCancelUpdateEmailAddress(t *testing.T) {
	runCases(t, CancelUpdateEmailAddress, []testCase{
		{name: "missing process", want: http.StatusBadRequest},
		{
			name: "success", id: "process", key: "secret", setup: processStubs{}.install, want: http.StatusOK,
			check: audited("secret", "account.update_email.cancel", "user/42", nil),
		},
	})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestValidateNewEmailAddress(t *testing.T) {
	runCases(t, ValidateNewEmailAddress, []testCase{
		{name: "missing process", want: http.StatusBadRequest},
		{name: "success", id: "process", key: "secret", setup: processStubs{}.install, want: http.StatusOK},
		{name: "verification error", id: "process", key: "secret", setup: processStubs{updateErr: errBoom}.install, want: http.StatusBadRequest},
	})
}

//nolint:paralleltest // changes account.testProcesses
func TestConfirmEmailAddress(t *testing.T) {
	verified := testUser
	verified.IsEmailValid = true
	create := func(err error) func() {
		return func() {
			testProcesses.CreateNewVerifyEmailAddressProcessFn = func(context.Context, string) (string, string, error) {
				return "process-id", "process-key", err
			}
		}
	}

	runCases(t, ConfirmEmailAddress, []testCase{
		{name: "storage of the accounts not defined", userID: testUserID, setup: withoutAccounts, want: http.StatusInternalServerError},
		{name: "user error", userID: testUserID, setup: withUser(testUser, errBoom), want: http.StatusInternalServerError},
		{name: "already confirmed", userID: testUserID, setup: withUser(verified, nil), want: http.StatusPreconditionFailed},
		{name: "storage of the processes not defined", userID: testUserID, setup: all(withUser(testUser, nil), withoutProcesses), want: http.StatusInternalServerError},
		{name: "process error", userID: testUserID, setup: all(withUser(testUser, nil), create(errBoom)), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, setup: all(withUser(testUser, nil), create(nil)), want: http.StatusOK},
		{
			name: "success in test environment", userID: testUserID, setup: all(withUser(testUser, nil), create(nil), inTestEnvironment),
			want: http.StatusOK, check: contains("process-id", "process-key"),
		},
	})
}
