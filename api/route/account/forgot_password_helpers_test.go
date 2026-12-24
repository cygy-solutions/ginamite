package account

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/broker"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/queue"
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
		{name: "storage of the tokens not defined", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", missing: "Tokens"}.install, want: http.StatusBadRequest},
		{name: "missing process", body: body, setup: forgotPasswordStubs{key: "k"}.install, want: http.StatusBadRequest},
		{name: "invalid password", id: "p", key: "k", body: `{"password":"weak"}`, setup: forgotPasswordStubs{key: "k"}.install, want: http.StatusBadRequest},
		{name: "details error", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", detailsErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "wrong key", id: "p", key: "other", body: body, setup: forgotPasswordStubs{key: "k", wrongAccessCalls: &calls}.install, want: http.StatusBadRequest},
		{name: "wrong key without handler", id: "p", key: "other", body: body, setup: forgotPasswordStubs{key: "k", skipWrongAccessFunctionDefinition: true}.install, want: http.StatusBadRequest},
		{name: "user error", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", userErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "update error", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", updateErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "deletion error", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", deleteErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "request already deleted", id: "p", key: "k", body: body, setup: forgotPasswordStubs{key: "k", deleteErr: commonErrors.ErrNotFound}.install, want: http.StatusOK},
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
func TestValidateOrCancelForgotPassword_Steps(t *testing.T) {
	former := testQueue
	t.Cleanup(func() { testQueue = former })

	var steps []string
	var messages *broker.Memory
	install := func(sessionsErr, pendingErr, ownErr error) func() {
		return func() {
			steps = nil
			messages = broker.NewMemory()
			testQueue = queue.New(messages)
			testTokens.deleteAllFn = func(_ context.Context, userID string) (map[string]time.Time, error) {
				steps = append(steps, "sessions of "+userID)
				return map[string]time.Time{testTokenID: time.Now().Add(time.Hour)}, sessionsErr
			}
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
				return ownErr
			}
		}
	}
	did := func(want ...string) func(*testing.T, string) {
		return func(t *testing.T, _ string) {
			t.Helper()

			if !slices.Equal(steps, want) {
				t.Errorf("steps = %q, want %q", steps, want)
			}

			// The other servers are told of the sessions ended.
			told := slices.ContainsFunc(messages.Sent(), func(sent broker.Sent) bool {
				return sent.Topic == queue.TopicCache && strings.Contains(sent.Message, testTokenID)
			})
			if ended := slices.Contains(want, "sessions of "+testUserID); told != ended {
				t.Errorf("revocation sent = %v, want %v", told, ended)
			}

			// The password saved is recorded and told to the user, even with an error on what follows.
			checkRecorded(t, messages, len(want) > 0)
		}
	}

	const body = `{"password":"Abcdefghij1"}`
	runCases(t, ValidateForgotPassword, []testCase{
		{name: "success", id: "p", key: "k", body: body, setup: install(nil, nil, nil), want: http.StatusOK, check: did("password", "sessions of "+testUserID, "requests of "+testUserID, "forgot password")},
		{name: "error on the sessions: the link still works", id: "p", key: "k", body: body, setup: install(errBoom, nil, nil), want: http.StatusBadRequest, check: did("password", "sessions of "+testUserID)},
		{name: "error on the requests: the link still works", id: "p", key: "k", body: body, setup: install(nil, errBoom, nil), want: http.StatusBadRequest, check: did("password", "sessions of "+testUserID, "requests of "+testUserID)},
		{name: "error on its own request: the link still works", id: "p", key: "k", body: body, setup: install(nil, nil, errBoom), want: http.StatusBadRequest, check: did("password", "sessions of "+testUserID, "requests of "+testUserID, "forgot password")},
		{name: "wrong key", id: "p", key: "other", body: body, setup: install(nil, nil, nil), want: http.StatusBadRequest, check: did()},
	})
	runCases(t, CancelForgotPassword, []testCase{
		{name: "kept by the cancellation", id: "p", key: "k", setup: install(nil, nil, nil), want: http.StatusOK, check: did("forgot password")},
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
