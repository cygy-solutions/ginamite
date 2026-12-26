package account

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/broker"
	"github.com/cygy-solutions/ginamite/common/queue"

	"github.com/gin-gonic/gin"
)

// validUser is testUser with a valid email address.
var validUser = func() authentication.User {
	user := testUser
	user.IsEmailValid = true

	return user
}()

// recordMails replaces the queue of the handlers and returns the function giving the mails sent, as "type recipient".
func recordMails(t *testing.T) func() []string {
	t.Helper()

	memory := broker.NewMemory()
	testQueue = queue.New(memory)

	return func() []string {
		t.Helper()

		mails := []string{}
		for _, sent := range memory.Sent() {
			messageType, payload, ok := queue.ParseMessageAndPayload([]byte(sent.Message), sent.Topic)
			if !ok {
				t.Fatalf("message = %+v, want a mail", sent)
			}
			var mail queue.MailProcessConfirmation
			if err := queue.UnmarshalPayload(payload, &mail); err != nil {
				t.Fatal(err)
			}
			mails = append(mails, messageType+" "+mail.EmailAddress)
		}

		return mails
	}
}

//nolint:paralleltest // changes account.testProcesses
func TestUpdateEmailAddress(t *testing.T) {
	const body = `{"email_address":"new@example.com"}`
	create := func(err error) func() {
		return func() {
			testProcesses.CreateNewUpdateEmailAddressProcessFn = func(context.Context, string, string, string) (string, string, error) {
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
		{name: "storage of the processes not defined", userID: testUserID, body: body, setup: all(withUser(validUser, nil), withoutProcesses), want: http.StatusInternalServerError},
		{name: "missing email address", userID: testUserID, body: `{}`, setup: all(withUser(validUser, nil), create(nil)), want: http.StatusBadRequest},
		{name: "invalid email address", userID: testUserID, body: `{"email_address":"new"}`, setup: all(withUser(validUser, nil), create(nil)), want: http.StatusBadRequest},
		{
			name: "email address without a domain", userID: testUserID, body: `{"email_address":"new@"}`, setup: all(withUser(validUser, nil), create(nil)),
			want: http.StatusBadRequest, check: contains("error.registration.email.invalid.reason", `"field":"email_address"`),
		},
		{
			name: "spaces-only email address", userID: testUserID, body: `{"email_address":"   "}`, setup: all(withUser(validUser, nil), create(nil)),
			want: http.StatusBadRequest, check: contains("error.registration.email.not_found.reason"),
		},
		{
			name: "padded email address", userID: testUserID, body: `{"email_address":" new@example.com "}`, setup: all(withUser(validUser, nil), create(nil), inTestEnvironment, func() {
				testProcesses.CreateNewUpdateEmailAddressProcessFn = func(_ context.Context, _, currentEmailAddress, emailAddress string) (string, string, error) {
					if currentEmailAddress != validUser.EmailAddress {
						t.Errorf("current address = %q, want the one of the account", currentEmailAddress)
					}

					return "process-id", "stored " + emailAddress + ".", nil
				}
			}),
			want: http.StatusOK, check: contains("stored new@example.com."),
		},
		{name: "user error", userID: testUserID, body: body, setup: all(withUser(validUser, errBoom), create(nil)), want: http.StatusInternalServerError},
		{name: "same email address", userID: testUserID, body: `{"email_address":"JOHN@example.com"}`, setup: all(withUser(validUser, nil), create(nil)), want: http.StatusBadRequest},
		{
			name: "email address of another account", userID: testUserID, body: body, setup: all(withUser(validUser, nil), create(nil), used(true, nil)),
			want: http.StatusPreconditionFailed, check: contains("error.registration.account.already_exists.reason"),
		},
		{name: "lookup of the email address error", userID: testUserID, body: body, setup: all(withUser(validUser, nil), create(nil), used(false, errBoom)), want: http.StatusInternalServerError},
		{name: "process error", userID: testUserID, body: body, setup: all(withUser(validUser, nil), create(errBoom)), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, body: body, setup: all(withUser(validUser, nil), create(nil)), want: http.StatusOK},
		{
			name: "success in test environment", userID: testUserID, body: body, setup: all(withUser(validUser, nil), create(nil), inTestEnvironment),
			want: http.StatusOK, check: contains("process-id", "process-key"),
		},
	})
}

// An account whose email address is not valid replaces it with its password: the link is sent to the new address.
//
//nolint:paralleltest // changes account.testProcesses
func TestUpdateEmailAddress_NotValid(t *testing.T) {
	const password = "Current-password-1"
	encrypted, err := authentication.EncryptPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	limitCalls := 0
	limit := func(allowed bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			limitCalls++
			if !allowed {
				response.TooManyRequests(c, 0)
			}
		}
	}

	for _, tt := range []struct {
		name, body, stored string
		user               authentication.User
		passwordErr        error
		processErr         error
		used, limited      bool
		want, wantCalls    int
		contains           string
		wantMails          []string
	}{
		{
			name: "right password", body: `{"email_address":" new@example.com ","password":"` + password + `"}`, stored: encrypted,
			want: http.StatusOK, wantCalls: 1, contains: "status.update_email_address.email_sent_to_new_address",
			wantMails: []string{queue.MessageMailValidateNewEmailAddress + " new@example.com"},
		},
		{
			name: "wrong password", body: `{"email_address":"new@example.com","password":"wrong"}`, stored: encrypted, used: true,
			want: http.StatusBadRequest, wantCalls: 1, contains: "error.update_email_address.wrong_password.reason",
		},
		{
			name: "missing password", body: `{"email_address":"new@example.com"}`, stored: encrypted, used: true,
			want: http.StatusBadRequest, contains: "error.login.password.not_found.reason",
		},
		{
			name: "too many tries", body: `{"email_address":"new@example.com","password":"` + password + `"}`, stored: encrypted, limited: true,
			want: http.StatusTooManyRequests, wantCalls: 1,
		},
		{
			name: "account without password", body: `{"email_address":"new@example.com","password":"any"}`, used: true,
			want: http.StatusPreconditionFailed, contains: "error.update_email_address.no_password.recovery",
		},
		{
			name: "lookup of the password error", body: `{"email_address":"new@example.com","password":"` + password + `"}`, stored: encrypted, passwordErr: errBoom,
			want: http.StatusInternalServerError,
		},
		{
			name: "same address", body: `{"email_address":"JOHN@example.com","password":"` + password + `"}`, stored: encrypted,
			want: http.StatusBadRequest, wantCalls: 1, contains: "error.update_email_address.same_email_address.reason",
		},
		{
			name: "address of another account", body: `{"email_address":"new@example.com","password":"` + password + `"}`, stored: encrypted, used: true,
			want: http.StatusPreconditionFailed, wantCalls: 1, contains: "error.registration.account.already_exists.reason",
		},
		{
			name: "process error", body: `{"email_address":"new@example.com","password":"` + password + `"}`, stored: encrypted, processErr: errBoom,
			want: http.StatusInternalServerError, wantCalls: 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			limitCalls = 0
			mails := recordMails(t)
			withUser(testUser, nil)()
			testAccounts.GetEncryptedPasswordByUserIDFn = func(_ context.Context, userID string) (string, error) {
				if userID != testUserID {
					t.Errorf("password of %q, want the one of the authenticated user", userID)
				}

				return tt.stored, tt.passwordErr
			}
			testAccounts.DoesAccountWithEmailAddressExistFn = func(context.Context, string) (bool, error) { return tt.used, nil }
			testProcesses.CreateNewUpdateEmailAddressProcessFn = func(context.Context, string, string, string) (string, string, error) {
				t.Error("the update is sent to the current address, which is not valid")
				return "", "", nil
			}
			testProcesses.CreateNewApplyEmailAddressProcessFn = func(_ context.Context, userID, currentEmailAddress, emailAddress string) (string, string, error) {
				if userID != testUserID || currentEmailAddress != testUser.EmailAddress || emailAddress != "new@example.com" {
					t.Errorf("process of %q for %q, want the authenticated user and the new address", userID, emailAddress)
				}

				return "process-id", "process-key", tt.processErr
			}

			recorder := do(t, func(c *gin.Context) {
				LimitPasswordTries(limit(!tt.limited))(c)
				UpdateEmailAddress(c)
			}, testCase{userID: testUserID, body: tt.body})

			if recorder.Code != tt.want || !strings.Contains(recorder.Body.String(), tt.contains) {
				t.Errorf("answer = %d %s, want %d and %q", recorder.Code, recorder.Body.String(), tt.want, tt.contains)
			}
			if strings.Contains(recorder.Body.String(), "process-") {
				t.Errorf("answer = %s, want it without the process", recorder.Body.String())
			}
			if tt.contains != "error.registration.account.already_exists.reason" && strings.Contains(recorder.Body.String(), "already_exists") {
				t.Errorf("answer = %s, want it without the state of the new address", recorder.Body.String())
			}
			if limitCalls != tt.wantCalls {
				t.Errorf("tries counted = %d, want %d", limitCalls, tt.wantCalls)
			}
			if got := mails(); len(got) != len(tt.wantMails) || (len(got) > 0 && !reflect.DeepEqual(got, tt.wantMails)) {
				t.Errorf("mails = %v, want %v", got, tt.wantMails)
			}
		})
	}

	// Without limit, and in the test environment, which returns the process.
	setup(t)
	inTestEnvironment()
	withUser(testUser, nil)()
	testAccounts.GetEncryptedPasswordByUserIDFn = func(context.Context, string) (string, error) { return encrypted, nil }
	testProcesses.CreateNewApplyEmailAddressProcessFn = func(context.Context, string, string, string) (string, string, error) {
		return "process-id", "process-key", nil
	}
	recorder := do(t, func(c *gin.Context) {
		LimitPasswordTries(nil)(c)
		UpdateEmailAddress(c)
	}, testCase{userID: testUserID, body: `{"email_address":"new@example.com","password":"` + password + `"}`})
	if recorder.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	contains("process-id", "process-key")(t, recorder.Body.String())
}

// A valid email address needs no password, and its update does not count as a login.
//
//nolint:paralleltest // changes account.testProcesses
func TestUpdateEmailAddress_Valid(t *testing.T) {
	setup(t)
	mails := recordMails(t)
	withUser(validUser, nil)()

	recorder := do(t, func(c *gin.Context) {
		LimitPasswordTries(func(*gin.Context) { t.Error("the update counts as a login") })(c)
		UpdateEmailAddress(c)
	}, testCase{userID: testUserID, body: `{"email_address":"new@example.com"}`})

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"status.update_email_address.email_sent"`) {
		t.Errorf("answer = %d %s, want the link sent to the current address", recorder.Code, recorder.Body.String())
	}
	if got, want := mails(), []string{queue.MessageMailUpdateEmailAddressConfirmation + " " + validUser.EmailAddress}; !reflect.DeepEqual(got, want) {
		t.Errorf("mails = %v, want %v", got, want)
	}
}

// emailAddressStep is the opening of a link of the update of the email address: its results are set by its setup.
type emailAddressStep struct {
	processType string
	mails       func() []string
	accepted    string // The ID of the process accepted.
	updated     string // The address the account gets.
	deleted     bool
}

// setup returns the setup of a case: the user of the process, and whether another account has the new address.
func (s *emailAddressStep) setup(t *testing.T, user authentication.User, taken bool, takenErr, stepErr error) func() {
	t.Helper()

	return func() {
		processStubs{processType: s.processType}.install()
		withUser(user, nil)()
		s.mails, s.accepted, s.updated, s.deleted = recordMails(t), "", "", false
		testAccounts.DoesAccountWithEmailAddressExistFn = func(_ context.Context, emailAddress string) (bool, error) {
			return taken && emailAddress == "value", takenErr
		}
		testProcesses.DeleteProcessByIDFn = func(context.Context, string) error {
			t.Error("a single step of the update is deleted")
			return nil
		}
		testProcesses.DeleteUpdateEmailAddressProcessesFn = func(_ context.Context, userID string) error {
			s.deleted = userID == testUserID
			return nil
		}
		testProcesses.AcceptUpdateEmailAddressProcessFn = func(_ context.Context, processID string) (string, string, error) {
			if stepErr == nil {
				s.accepted = processID
			}
			return "new-id", "new-key", stepErr
		}
		// Every pending request of the account is deleted before the address is updated.
		forgotPasswordDeleted, pendingDeleted := false, false
		testProcesses.DeleteForgotPasswordProcessByUserIDFn = func(_ context.Context, userID string) error {
			forgotPasswordDeleted = userID == testUserID
			return nil
		}
		testProcesses.DeleteUpdateProcessesByUserIDFn = func(_ context.Context, userID string) error {
			pendingDeleted = userID == testUserID
			s.deleted = pendingDeleted
			return nil
		}
		testAccounts.UpdateUserEmailAddressFn = func(_ context.Context, _, formerEmailAddress, emailAddress string) error {
			if !forgotPasswordDeleted || !pendingDeleted || formerEmailAddress != user.EmailAddress {
				t.Errorf("former address = %q, requests deleted = %v and %v, want the one of the account and both", formerEmailAddress, forgotPasswordDeleted, pendingDeleted)
			}
			if stepErr == nil {
				s.updated = emailAddress
			}
			return stepErr
		}
	}
}

// check returns the check of a case: the process accepted, the address updated, the update deleted and the mails sent.
func (s *emailAddressStep) check(accepted, updated string, deleted bool, mails ...string) func(*testing.T, string) {
	return func(t *testing.T, _ string) {
		t.Helper()

		if s.accepted != accepted || s.updated != updated || s.deleted != deleted {
			t.Errorf("accepted = %q, updated = %q, deleted = %v, want %q, %q and %v", s.accepted, s.updated, s.deleted, accepted, updated, deleted)
		}
		if got := s.mails(); strings.Join(got, ",") != strings.Join(mails, ",") {
			t.Errorf("mails = %v, want %v", got, mails)
		}
	}
}

// checks combines several checks.
func checks(fns ...func(*testing.T, string)) func(*testing.T, string) {
	return func(t *testing.T, body string) {
		t.Helper()

		for _, fn := range fns {
			fn(t, body)
		}
	}
}

// changedAddress gives another email address to the account than the one it had at the request.
func changedAddress() {
	changed := validUser
	changed.EmailAddress = "changed@example.com"
	withUser(changed, nil)()
}

// The link sent to the current address accepts the update: it sends the link to the new one and changes no address.
//
//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestValidateUpdateEmailAddress(t *testing.T) {
	step := &emailAddressStep{processType: authentication.ProcessUpdateEmailAddress}
	mails := []string{queue.MessageMailValidateNewEmailAddress + " value", queue.MessageMailUpdateEmailAddressAccepted + " " + validUser.EmailAddress}

	runCases(t, ValidateUpdateEmailAddress, []testCase{
		{
			name: "address taken by another account since the request", id: "process", key: "secret", setup: step.setup(t, validUser, true, nil, nil),
			want: http.StatusPreconditionFailed, check: checks(contains("error.update_email_address.validate.message"), step.check("", "", true)),
		},
		{
			name: "lookup of the address error", id: "process", key: "secret", setup: step.setup(t, validUser, false, errBoom, nil),
			want: http.StatusBadRequest, check: step.check("", "", false),
		},
		{name: "missing process", want: http.StatusBadRequest},
		{
			name: "success", id: "process", key: "secret", setup: step.setup(t, validUser, false, nil, nil), want: http.StatusOK,
			check: checks(
				contains("status.update_email_address.email_sent_to_new_address"),
				step.check("process", "", false, mails...),
				audited("secret", "account.update_email.accept", "user/42", map[string]any{"email_address": "value"}),
			),
		},
		{
			name: "success in test environment", id: "process", key: "secret", setup: all(step.setup(t, validUser, false, nil, nil), inTestEnvironment),
			want: http.StatusOK, check: contains("new-id", "new-key"),
		},
		{
			name: "address changed since the request", id: "process", key: "secret", setup: all(step.setup(t, validUser, false, nil, nil), changedAddress),
			want: http.StatusBadRequest, check: step.check("", "", false),
		},
		{
			name: "process error", id: "process", key: "secret", setup: step.setup(t, validUser, false, nil, errBoom),
			want: http.StatusBadRequest, check: step.check("", "", false),
		},
	})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestCancelUpdateEmailAddress(t *testing.T) {
	step := &emailAddressStep{processType: authentication.ProcessUpdateEmailAddress}

	runCases(t, CancelUpdateEmailAddress, []testCase{
		{name: "missing process", want: http.StatusBadRequest},
		{
			name: "success", id: "process", key: "secret", setup: step.setup(t, validUser, false, nil, nil), want: http.StatusOK,
			check: checks(
				step.check("", "", true, queue.MessageMailUpdateEmailAddressCancelled+" "+validUser.EmailAddress),
				audited("secret", "account.update_email.cancel", "user/42", nil),
			),
		},
	})
}

// The key of an update accepted cancels it, and only cancels it.
//
//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestCancelUpdateEmailAddress_Accepted(t *testing.T) {
	step := &emailAddressStep{processType: authentication.ProcessCancelEmailAddress}

	runCases(t, CancelUpdateEmailAddress, []testCase{{
		name: "cancel", id: "process", key: "secret", setup: step.setup(t, validUser, false, nil, nil), want: http.StatusOK,
		check: checks(
			step.check("", "", true, queue.MessageMailUpdateEmailAddressCancelled+" "+validUser.EmailAddress),
			audited("secret", "account.update_email.cancel", "user/42", nil),
		),
	}})
	runCases(t, ValidateUpdateEmailAddress, []testCase{{
		name: "accept again", id: "process", key: "secret", setup: step.setup(t, validUser, false, nil, nil), want: http.StatusBadRequest,
		check: step.check("", "", false),
	}})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestValidateNewEmailAddress(t *testing.T) {
	verify := processStubs{processType: authentication.ProcessVerifyEmailAddress}
	verifyError := processStubs{processType: authentication.ProcessVerifyEmailAddress, updateErr: errBoom}
	anotherAddress := func() {
		verify.install()
		changed := testUser
		changed.EmailAddress = "changed@example.com"
		withUser(changed, nil)()
		testAccounts.UserEmailAddressIsVerifiedFn = func(context.Context, string, string) error {
			t.Error("the link confirms another address than its own")
			return nil
		}
	}

	runCases(t, ValidateNewEmailAddress, []testCase{
		{name: "missing process", want: http.StatusBadRequest},
		{name: "success", id: "process", key: "secret", setup: verify.install, want: http.StatusOK, check: contains("status.validate_email_address.confirmed")},
		{name: "verification error", id: "process", key: "secret", setup: verifyError.install, want: http.StatusBadRequest},
		{
			name: "address changed since the link was sent", id: "process", key: "secret", setup: anotherAddress,
			want: http.StatusBadRequest, check: contains("error.validate_email_address.reason"),
		},
	})
}

// The link sent to the new address of an update applies it, and tells the former address if it was valid.
//
//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestValidateNewEmailAddress_Apply(t *testing.T) {
	step := &emailAddressStep{processType: authentication.ProcessApplyEmailAddress}

	runCases(t, ValidateNewEmailAddress, []testCase{
		{
			name: "address taken by another account since the request", id: "process", key: "secret", setup: step.setup(t, validUser, true, nil, nil),
			want: http.StatusPreconditionFailed, check: checks(contains("error.update_email_address.validate.message"), step.check("", "", true)),
		},
		{
			name: "lookup of the address error", id: "process", key: "secret", setup: step.setup(t, validUser, false, errBoom, nil),
			want: http.StatusBadRequest, check: step.check("", "", false),
		},
		{
			name: "update error", id: "process", key: "secret", setup: step.setup(t, validUser, false, nil, errBoom),
			want: http.StatusBadRequest, check: step.check("", "", true),
		},
		{
			name: "address changed since the request", id: "process", key: "secret", setup: all(step.setup(t, validUser, false, nil, nil), changedAddress),
			want: http.StatusBadRequest, check: step.check("", "", false),
		},
		{
			name: "deletion of the forgot password error", id: "process", key: "secret", setup: all(step.setup(t, validUser, false, nil, nil), func() {
				testProcesses.DeleteForgotPasswordProcessByUserIDFn = func(context.Context, string) error { return errBoom }
			}),
			want: http.StatusBadRequest, check: step.check("", "", false),
		},
		{
			name: "deletion of the pending requests error", id: "process", key: "secret", setup: all(step.setup(t, validUser, false, nil, nil), func() {
				testProcesses.DeleteUpdateProcessesByUserIDFn = func(context.Context, string) error { return errBoom }
			}),
			want: http.StatusBadRequest, check: step.check("", "", false),
		},
		{
			name: "address taken by another account during the update", id: "process", key: "secret",
			setup: all(step.setup(t, validUser, false, nil, errBoom), func() {
				checked := false
				testAccounts.DoesAccountWithEmailAddressExistFn = func(context.Context, string) (bool, error) {
					taken := checked
					checked = true

					return taken, nil
				}
			}),
			want: http.StatusPreconditionFailed, check: checks(contains("error.registration.account.already_exists.reason"), step.check("", "", true)),
		},
		{
			name: "former address valid", id: "process", key: "secret", setup: step.setup(t, validUser, false, nil, nil), want: http.StatusOK,
			check: checks(
				contains("status.update_email_address.confirmed"),
				step.check("", "value", true, queue.MessageMailUpdateEmailAddressConfirmed+" "+validUser.EmailAddress),
				audited("secret", "account.update_email.validate", "user/42", map[string]any{"email_address": "value"}),
			),
		},
		{
			name: "former address not valid", id: "process", key: "secret", setup: step.setup(t, testUser, false, nil, nil), want: http.StatusOK,
			check: step.check("", "value", true),
		},
	})
}

//nolint:paralleltest // changes account.testProcesses
func TestConfirmEmailAddress(t *testing.T) {
	create := func(err error) func() {
		return func() {
			testProcesses.CreateNewVerifyEmailAddressProcessFn = func(context.Context, string, string) (string, string, error) {
				return "process-id", "process-key", err
			}
		}
	}

	runCases(t, ConfirmEmailAddress, []testCase{
		{name: "storage of the accounts not defined", userID: testUserID, setup: withoutAccounts, want: http.StatusInternalServerError},
		{name: "user error", userID: testUserID, setup: withUser(testUser, errBoom), want: http.StatusInternalServerError},
		{name: "already confirmed", userID: testUserID, setup: withUser(validUser, nil), want: http.StatusPreconditionFailed},
		{name: "storage of the processes not defined", userID: testUserID, setup: all(withUser(testUser, nil), withoutProcesses), want: http.StatusInternalServerError},
		{name: "process error", userID: testUserID, setup: all(withUser(testUser, nil), create(errBoom)), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, setup: all(withUser(testUser, nil), create(nil)), want: http.StatusOK},
		{
			name: "success in test environment", userID: testUserID, setup: all(withUser(testUser, nil), create(nil), inTestEnvironment),
			want: http.StatusOK, check: contains("process-id", "process-key"),
		},
	})
}
