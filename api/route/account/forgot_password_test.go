package account

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/broker"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/queue"
)

//nolint:paralleltest // changes account.testAccounts
func TestForgotPassword(t *testing.T) {
	const body = `{"identifier":"john"}`
	var looked string // the identifier given to the lookup.
	lookup := func(err error) func() {
		return func() {
			testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(_ context.Context, identifier string) (authentication.User, string, error) {
				looked = identifier
				return testUser, "", err
			}
		}
	}
	create := func(err error) func() {
		return func() {
			testProcesses.NewForgotPasswordProcessForUserFn = func(context.Context, string, string) (string, error) { return "process-id", err }
		}
	}

	runCases(t, ForgotPassword, []testCase{
		{name: "storage of the accounts not defined", body: body, setup: all(create(nil), withoutAccounts), want: http.StatusInternalServerError},
		{name: "storage of the processes not defined", body: body, setup: all(lookup(nil), withoutProcesses), want: http.StatusInternalServerError},
		{name: "missing identifier", body: `{}`, setup: all(lookup(nil), create(nil)), want: http.StatusBadRequest},
		{
			name: "spaces-only identifier", body: `{"identifier":"   "}`, setup: all(lookup(commonErrors.ErrNotFound), create(nil)),
			want: http.StatusBadRequest, check: contains("error.forgot_password.identifier.not_found.reason"),
		},
		{
			name: "identifier surrounded by spaces", body: `{"identifier":"  john  "}`, setup: all(lookup(nil), create(nil)),
			want: http.StatusOK, check: func(t *testing.T, _ string) {
				t.Helper()
				if looked != "john" {
					t.Errorf("looked up %q, want the identifier trimmed", looked)
				}
			},
		},
		// The response must not reveal that the account does not exist: no process, no key, same status as a known account.
		{
			name: "unknown account", body: body, setup: all(lookup(commonErrors.ErrNotFound), create(errBoom), inTestEnvironment),
			want: http.StatusOK, check: func(t *testing.T, body string) {
				t.Helper()

				if strings.Contains(body, "key") || strings.Contains(body, "process-id") {
					t.Errorf("body %q must not contain the data of a process", body)
				}
			},
		},
		{name: "lookup error", body: body, setup: all(lookup(errBoom), create(nil)), want: http.StatusInternalServerError},
		{name: "process error", body: body, setup: all(lookup(nil), create(errBoom)), want: http.StatusInternalServerError},
		{name: "success", body: body, setup: all(lookup(nil), create(nil)), want: http.StatusOK},
		{
			name: "success in test environment", body: body, setup: all(lookup(nil), create(nil), inTestEnvironment),
			want: http.StatusOK, check: contains("process-id", "key"),
		},
	})
}

// The message of the mail says whether the account awaits its confirmation, and the answer is the same.
//
//nolint:paralleltest // changes account.testAccounts and account.testQueue
func TestForgotPassword_AwaitsConfirmation(t *testing.T) {
	former := testQueue
	t.Cleanup(func() { testQueue = former })

	var answers []string
	for _, awaits := range []bool{true, false} {
		messages := broker.NewMemory()

		runCases(t, ForgotPassword, []testCase{{
			name: fmt.Sprintf("awaits its confirmation: %v", awaits), body: `{"identifier":"john"}`, want: http.StatusOK,
			setup: func() {
				testQueue = queue.New(messages)
				user := unconfirmedUser
				user.AwaitsConfirmation = awaits
				testAccounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUserFn = func(context.Context, string) (authentication.User, string, error) {
					return user, "", nil
				}
				testProcesses.NewForgotPasswordProcessForUserFn = func(context.Context, string, string) (string, error) { return "process-id", nil }
			},
			check: func(t *testing.T, body string) {
				t.Helper()

				answers = append(answers, body)
				sent := messages.Sent()
				if len(sent) != 1 {
					t.Fatalf("messages = %d, want one", len(sent))
				}
				_, content, _ := queue.ParseMessageAndPayload([]byte(sent[0].Message), sent[0].Topic)
				payload := queue.MailForgotPasswordConfirmation{}
				if err := queue.UnmarshalPayload(content, &payload); err != nil || payload.AwaitsConfirmation != awaits {
					t.Errorf("awaits its confirmation = %v, %v, want %v", payload.AwaitsConfirmation, err, awaits)
				}
			},
		}})
	}

	if len(answers) != 2 || answers[0] != answers[1] {
		t.Errorf("answers = %q, want the same one", answers)
	}
}

func (f forgotPasswordStubs) install() {
	testProcesses.GetForgotPasswordProcessDetailsByIDFn = func(context.Context, string) (string, string, error) {
		return testUserID, f.key, f.detailsErr
	}
	testAccounts.GetUserDetailsByIDFn = func(context.Context, string) (authentication.User, error) { return testUser, f.userErr }
	testAccounts.UpdateUserPasswordFn = func(context.Context, string, string, bool) error { return f.updateErr }
	testProcesses.DeleteForgotPasswordProcessFn = func(context.Context, string) error { return f.deleteErr }
	if !f.skipWrongAccessFunctionDefinition {
		testProcesses.WrongAccessToForgotPasswordProcessFn = func(context.Context, string) {
			if f.wrongAccessCalls != nil {
				*f.wrongAccessCalls++
			}
		}
	}

	switch f.missing {
	case "Accounts":
		withoutAccounts()
	case "Processes":
		withoutProcesses()
	}
}
