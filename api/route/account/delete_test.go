package account

import (
	"context"
	"net/http"
	"testing"

	"github.com/cygy-solutions/ginamite/common/authentication"
)

func newProcess(err error) func(context.Context, string) (string, string, error) {
	return func(context.Context, string) (string, string, error) { return "process-id", "process-key", err }
}

//nolint:paralleltest // changes account.testProcesses
func TestDeleteAccount(t *testing.T) {
	create := func(err error) func() {
		return func() { testProcesses.CreateNewDeleteAccountProcessFn = newProcess(err) }
	}

	runCases(t, DeleteAccount, []testCase{
		{name: "storage of the accounts not defined", userID: testUserID, setup: all(create(nil), withoutAccounts), want: http.StatusInternalServerError},
		{name: "storage of the processes not defined", userID: testUserID, setup: all(withUser(testUser, nil), withoutProcesses), want: http.StatusInternalServerError},
		{name: "user error", userID: testUserID, setup: all(withUser(testUser, errBoom), create(nil)), want: http.StatusInternalServerError},
		{name: "process error", userID: testUserID, setup: all(withUser(testUser, nil), create(errBoom)), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, setup: all(withUser(testUser, nil), create(nil)), want: http.StatusOK},
		{
			name: "success in test environment", userID: testUserID, setup: all(withUser(testUser, nil), create(nil), inTestEnvironment),
			want: http.StatusOK, check: contains("process-id", "process-key"),
		},
	})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestValidateDeleteAccount(t *testing.T) {
	runCases(t, ValidateDeleteAccount, []testCase{
		{name: "missing process", want: http.StatusBadRequest},
		{
			name: "success", id: "process", key: "secret", setup: processStubs{processType: authentication.ProcessDeleteAccount}.install, want: http.StatusOK,
			check: audited("secret", "account.delete_account.validate", "user/42", nil),
		},
		{name: "deletion error", id: "process", key: "secret", setup: processStubs{processType: authentication.ProcessDeleteAccount, updateErr: errBoom}.install, want: http.StatusBadRequest},
	})
}

//nolint:paralleltest // changes account.testProcesses, through account.processStubs.install
func TestCancelDeleteAccount(t *testing.T) {
	runCases(t, CancelDeleteAccount, []testCase{
		{name: "missing process", want: http.StatusBadRequest},
		{name: "success", id: "process", key: "secret", setup: processStubs{processType: authentication.ProcessDeleteAccount}.install, want: http.StatusOK},
	})
}
