package account

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/broker"
	"github.com/cygy-solutions/ginamite/common/queue"

	"github.com/gin-gonic/gin"
)

// The new password, the deletion, the disabling and the cancellation of the registration by the link of an email end the
// sessions of the account. The new password then deletes its pending requests, the one of the link last.
//
//nolint:paralleltest // changes account.testTokens
func TestLinks_Sessions(t *testing.T) {
	const all, others = "all the sessions of 42", "the sessions of 42 except token-1"
	const forgotPassword, requests = "the forgot password of 42", "the requests of 42"

	tests := []struct {
		name          string
		handler       gin.HandlerFunc
		processType   string
		userID        string // the user of the session of the request, if any.
		sessionsErr   error
		forgotErr     error
		requestsErr   error
		withoutTokens bool
		want          int
		steps         []string
	}{
		{name: "password, current session", handler: ValidateUpdatePassword, processType: authentication.ProcessUpdatePassword, userID: testUserID, want: http.StatusOK, steps: []string{"password", others, forgotPassword, requests}},
		{name: "password, no session", handler: ValidateUpdatePassword, processType: authentication.ProcessUpdatePassword, want: http.StatusOK, steps: []string{"password", all, forgotPassword, requests}},
		{name: "password, session of another account", handler: ValidateUpdatePassword, processType: authentication.ProcessUpdatePassword, userID: "43", want: http.StatusOK, steps: []string{"password", all, forgotPassword, requests}},
		{name: "password, error on the sessions: the link still works", handler: ValidateUpdatePassword, processType: authentication.ProcessUpdatePassword, sessionsErr: errBoom, want: http.StatusBadRequest, steps: []string{"password", all}},
		{name: "password, error on the other sessions: the link still works", handler: ValidateUpdatePassword, processType: authentication.ProcessUpdatePassword, userID: testUserID, sessionsErr: errBoom, want: http.StatusBadRequest, steps: []string{"password", others}},
		{name: "password, error on the forgot password: the link still works", handler: ValidateUpdatePassword, processType: authentication.ProcessUpdatePassword, userID: testUserID, forgotErr: errBoom, want: http.StatusBadRequest, steps: []string{"password", others, forgotPassword}},
		{name: "password, error on the requests: the link still works", handler: ValidateUpdatePassword, processType: authentication.ProcessUpdatePassword, userID: testUserID, requestsErr: errBoom, want: http.StatusBadRequest, steps: []string{"password", others, forgotPassword, requests}},
		{name: "password, no storage of the tokens", handler: ValidateUpdatePassword, processType: authentication.ProcessUpdatePassword, withoutTokens: true, want: http.StatusBadRequest},
		{name: "password cancelled", handler: CancelUpdatePassword, processType: authentication.ProcessUpdatePassword, userID: testUserID, want: http.StatusOK, steps: []string{"process"}},
		{name: "deletion", handler: ValidateDeleteAccount, processType: authentication.ProcessDeleteAccount, userID: testUserID, want: http.StatusOK, steps: []string{"delete", all, queue.MessageTaskDeleteUser, "process"}},
		{name: "deletion, error on the sessions", handler: ValidateDeleteAccount, processType: authentication.ProcessDeleteAccount, sessionsErr: errBoom, want: http.StatusOK, steps: []string{"delete", all, queue.MessageTaskDeleteUser, "process"}},
		{name: "deletion, no storage of the tokens", handler: ValidateDeleteAccount, processType: authentication.ProcessDeleteAccount, withoutTokens: true, want: http.StatusOK, steps: []string{"delete", queue.MessageTaskDeleteUser, "process"}},
		{name: "deletion cancelled", handler: CancelDeleteAccount, processType: authentication.ProcessDeleteAccount, want: http.StatusOK, steps: []string{"process"}},
		{name: "disabling", handler: ValidateDisableAccount, processType: authentication.ProcessDisableAccount, userID: testUserID, want: http.StatusOK, steps: []string{"disable", all, queue.MessageTaskDisableUser, "process"}},
		{name: "disabling, error on the sessions", handler: ValidateDisableAccount, processType: authentication.ProcessDisableAccount, sessionsErr: errBoom, want: http.StatusOK, steps: []string{"disable", all, queue.MessageTaskDisableUser, "process"}},
		{name: "disabling cancelled", handler: CancelDisableAccount, processType: authentication.ProcessDisableAccount, want: http.StatusOK, steps: []string{"process"}},
		{name: "registration cancelled", handler: CancelRegistration, want: http.StatusOK, steps: []string{"registration", all}},
		{name: "registration cancelled, error on the sessions", handler: CancelRegistration, sessionsErr: errBoom, want: http.StatusOK, steps: []string{"registration", all}},
		{name: "registration cancelled, no storage of the tokens", handler: CancelRegistration, withoutTokens: true, want: http.StatusOK, steps: []string{"registration"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			var steps []string
			messages := broker.NewMemory()
			testQueue = queue.New(messages)
			taskSent := func(sent broker.Sent) bool { return sent.Topic == queue.TopicTaskUser }

			registrationValidationStubs{}.install()
			processStubs{processType: tt.processType}.install()
			testAccounts.CancelUserRegistrationFn = func(context.Context, string, string, string) error {
				steps = append(steps, "registration")
				return nil
			}
			testAccounts.UpdateUserPasswordFn = func(context.Context, string, string, bool) error {
				steps = append(steps, "password")
				return nil
			}
			testAccounts.DeleteUserByIDFn = func(context.Context, string) error {
				steps = append(steps, "delete")
				return nil
			}
			testAccounts.DisableUserByIDFn = func(context.Context, string) (authentication.User, error) {
				steps = append(steps, "disable")
				return testUser, nil
			}
			ended := map[string]time.Time{"token-2": time.Now().Add(time.Hour)}
			testTokens.deleteAllFn = func(_ context.Context, userID string) (map[string]time.Time, error) {
				if slices.ContainsFunc(messages.Sent(), taskSent) {
					t.Error("the task is sent before the end of the sessions")
				}
				steps = append(steps, "all the sessions of "+userID)
				return ended, tt.sessionsErr
			}
			testTokens.deleteElseFn = func(_ context.Context, userID, keptTokenID string) (map[string]time.Time, error) {
				steps = append(steps, "the sessions of "+userID+" except "+keptTokenID)
				return ended, tt.sessionsErr
			}
			testProcesses.DeleteForgotPasswordProcessByUserIDFn = func(_ context.Context, userID string) error {
				steps = append(steps, "the forgot password of "+userID)
				return tt.forgotErr
			}
			testProcesses.DeleteUpdateProcessesByUserIDFn = func(_ context.Context, userID string) error {
				steps = append(steps, "the requests of "+userID)
				return tt.requestsErr
			}
			testProcesses.DeleteProcessByIDFn = func(context.Context, string) error {
				for _, sent := range messages.Sent() {
					if taskSent(sent) {
						name, _, _ := queue.ParseMessageAndPayload([]byte(sent.Message), sent.Topic)
						steps = append(steps, name)
					}
				}
				steps = append(steps, "process")
				return nil
			}
			if tt.withoutTokens {
				withoutTokens()
			}

			recorder := do(t, tt.handler, testCase{id: testUserID, key: "secret", userID: tt.userID})

			if recorder.Code != tt.want || !slices.Equal(steps, tt.steps) {
				t.Errorf("status = %d, steps = %q, want %d and %q", recorder.Code, steps, tt.want, tt.steps)
			}

			// The sessions deleted end in every instance, even with the error of their deletion.
			told := slices.ContainsFunc(messages.Sent(), func(sent broker.Sent) bool {
				return sent.Topic == queue.TopicCache && strings.Contains(sent.Message, "token-2")
			})
			if want := slices.Contains(tt.steps, all) || slices.Contains(tt.steps, others); told != want {
				t.Errorf("revocation sent = %v, want %v", told, want)
			}

			// A change saved is recorded and told to the user, even with an error on what follows.
			checkRecorded(t, messages, len(tt.steps) > 0)
		})
	}
}

// checkRecorded verifies the handler wrote one line in the audit log and sent one mail, or none.
func checkRecorded(t *testing.T, messages *broker.Memory, recorded bool) {
	t.Helper()

	mails := 0
	for _, sent := range messages.Sent() {
		if sent.Topic == queue.TopicMail {
			mails++
		}
	}
	want := 0
	if recorded {
		want = 1
	}
	if len(testAudit.lines) != want || mails != want {
		t.Errorf("%d audit lines and %d mails, want %d of each", len(testAudit.lines), mails, want)
	}
}
