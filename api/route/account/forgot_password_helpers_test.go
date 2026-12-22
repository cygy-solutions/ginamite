package account

import (
	"context"
	"net/http"
	"slices"
	"testing"
)

// forgotPasswordStubs configures the functions used by validateOrCancelForgotPassword.
type forgotPasswordStubs struct {
	key                               string // private key of the process.
	detailsErr, userErr, updateErr    error
	deleteErr                         error
	missing                           string // name of the function to leave undefined.
	wrongAccessCalls                  *int
	skipWrongAccessFunctionDefinition bool
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestValidateOrCancelForgotPassword_Validate(t *testing.T) {
	const body = `{"password":"Abcdefghij1"}`
	calls := 0

	runCases(t, ValidateForgotPassword, []testCase{
		{name: "storage of the accounts not defined", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", missing: "Accounts"}.install, want: http.StatusBadRequest},
		{name: "storage of the processes not defined", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", missing: "Processes"}.install, want: http.StatusBadRequest},
		{name: "missing process", body: body, setup: forgotPasswordStubs{key: "k"}.install, want: http.StatusBadRequest},
		{name: "invalid password", id: "p", key: "k", body: `{"password":"weak"}`, setup: forgotPasswordStubs{key: "k"}.install, want: http.StatusBadRequest},
		{name: "details error", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", detailsErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "wrong key", id: "p", key: "other", body: body, setup: forgotPasswordStubs{key: "k", wrongAccessCalls: &calls}.install, want: http.StatusBadRequest},
		{name: "wrong key without handler", id: "p", key: "other", body: body, setup: forgotPasswordStubs{key: "k", skipWrongAccessFunctionDefinition: true}.install, want: http.StatusBadRequest},
		{name: "user error", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", userErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "update error", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", updateErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "ignores deletion error", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", deleteErr: errBoom}.install, want: http.StatusOK},
		{name: "success", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k"}.install, want: http.StatusOK},
		// Neither the key nor the new password is recorded.
		{
			name: "audit", id: "p", key: "forgot-key", body: body, setup: forgotPasswordStubs{key: "forgot-key"}.install, want: http.StatusOK,
			check: audited("forgot-key", "account.forgot_password.validate", "user/42", nil),
		},
	})

	if calls != 1 {
		t.Errorf("WrongAccessToForgotPasswordProcess called %d times, want 1", calls)
	}
}

//nolint:paralleltest // changes account.testProcesses, through account.forgotPasswordStubs.install
func TestValidateOrCancelForgotPassword_PendingRequests(t *testing.T) {
	var steps []string
	install := func(pendingErr error) func() {
		return func() {
			steps = nil
			forgotPasswordStubs{key: "k"}.install()
			testAccounts.UpdateUserPasswordFn = func(context.Context, string, string, bool) error {
				steps = append(steps, "password")
				return nil
			}
			testProcesses.DeleteUpdateProcessesByUserIDFn = func(_ context.Context, userID string) error {
				steps = append(steps, "requests of "+userID)
				return pendingErr
			}
			testProcesses.DeleteForgotPasswordProcessFn = func(context.Context, string) error {
				steps = append(steps, "forgot password")
				return nil
			}
		}
	}
	did := func(want ...string) func(*testing.T, string) {
		return func(t *testing.T, _ string) {
			t.Helper()

			if !slices.Equal(steps, want) {
				t.Errorf("steps = %q, want %q", steps, want)
			}
		}
	}

	const body = `{"password":"Abcdefghij1"}`
	runCases(t, ValidateForgotPassword, []testCase{
		{name: "deleted once the password is set", id: "p", key: "k", body: body, setup: install(nil), want: http.StatusOK, check: did("password", "requests of "+testUserID, "forgot password")},
		{name: "deletion error: the link still works", id: "p", key: "k", body: body, setup: install(errBoom), want: http.StatusBadRequest, check: did("password", "requests of "+testUserID)},
	})
	runCases(t, CancelForgotPassword, []testCase{
		{name: "kept by the cancellation", id: "p", key: "k", setup: install(nil), want: http.StatusOK, check: did("forgot password")},
	})
}

//nolint:paralleltest // changes account.testProcesses, through account.forgotPasswordStubs.install
func TestValidateOrCancelForgotPassword_Cancel(t *testing.T) {
	runCases(t, CancelForgotPassword, []testCase{
		{name: "missing process", setup: forgotPasswordStubs{key: "k"}.install, want: http.StatusBadRequest},
		{name: "wrong key", id: "p", key: "other", setup: forgotPasswordStubs{key: "k"}.install, want: http.StatusBadRequest},
		{name: "deletion error", id: "p", key: "k", setup: forgotPasswordStubs{key: "k", deleteErr: errBoom}.install, want: http.StatusBadRequest},
		{
			name: "success", id: "p", key: "forgot-key", setup: forgotPasswordStubs{key: "forgot-key"}.install, want: http.StatusOK,
			check: audited("forgot-key", "account.forgot_password.cancel", "user/42", nil),
		},
	})
}
