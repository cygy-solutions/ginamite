package user

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/common"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/broker"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/notifications"
	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/common/texts"

	"github.com/gin-gonic/gin"
)

var errBoom = errors.New("boom")

// handlerCase is a scenario of a handler: the JSON body, the injected functions and the expected HTTP status.
type handlerCase struct {
	name  string
	body  string
	setup func()
	want  int
}

func runHandlerCases(t *testing.T, handler gin.HandlerFunc, tests []handlerCase) {
	t.Helper()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			if tt.setup != nil {
				tt.setup()
			}

			if got := serve(handler, tt.body); got != tt.want {
				t.Errorf("status = %d, want %d", got, tt.want)
			}
		})
	}
}

//nolint:paralleltest // changes user.testStorage
func TestGetAdminEnabledUsers(t *testing.T) {
	runHandlerCases(t, GetAdminEnabledUsers, []handlerCase{
		{"storage not defined", "", withoutStorage, http.StatusInternalServerError},
		{"error", "", func() {
			testStorage.GetEnabledUsersForAdminFn = func(context.Context) (any, error) { return nil, errBoom }
		}, http.StatusInternalServerError},
		{"success", "", func() {
			testStorage.GetEnabledUsersForAdminFn = func(context.Context) (any, error) { return []string{"u"}, nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testStorage
func TestGetAdminDisabledUsers(t *testing.T) {
	runHandlerCases(t, GetAdminDisabledUsers, []handlerCase{
		{"storage not defined", "", withoutStorage, http.StatusInternalServerError},
		{"error", "", func() {
			testStorage.GetDisabledUsersForAdminFn = func(context.Context) (any, error) { return nil, errBoom }
		}, http.StatusInternalServerError},
		{"success", "", func() {
			testStorage.GetDisabledUsersForAdminFn = func(context.Context) (any, error) { return []string{"u"}, nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testStorage
func TestAdminUpdatePassword(t *testing.T) {
	var gotUser, gotPassword string
	runHandlerCases(t, AdminUpdatePassword, []handlerCase{
		{"missing password", `{}`, nil, http.StatusBadRequest},
		{"storage not defined", `{"password":"secret"}`, withoutStorage, http.StatusInternalServerError},
		{"error", `{"password":"secret"}`, func() {
			testStorage.UpdatePasswordByAdminFn = func(context.Context, string, string) error { return errBoom }
		}, http.StatusInternalServerError},
		{"server busy", `{"password":"secret"}`, func() {
			testStorage.UpdatePasswordByAdminFn = func(context.Context, string, string) error { return authentication.ErrBusy }
		}, http.StatusServiceUnavailable},
		{"success", `{"password":"secret"}`, func() {
			testStorage.UpdatePasswordByAdminFn = func(_ context.Context, userID, password string) error {
				gotUser, gotPassword = userID, password
				return nil
			}
		}, http.StatusOK},
	})

	if gotUser != "42" || gotPassword != "secret" {
		t.Errorf("function called with %q, %q, want 42, secret", gotUser, gotPassword)
	}
}

// A password set by a manager, the deletion and the disabling end the sessions of the account, before the task is sent.
//
//nolint:paralleltest // changes user.testTokens
func TestAdminChanges_Sessions(t *testing.T) {
	former := testQueue
	t.Cleanup(func() { testQueue = former })

	const password = `{"password":"secret"}`
	tests := []struct {
		name          string
		handler       gin.HandlerFunc
		body          string
		sessionsErr   error
		withoutTokens bool
		want          int
		task          string // the task sent to the workers, if any.
		audited       bool
	}{
		{name: "password", handler: AdminUpdatePassword, body: password, want: http.StatusOK, audited: true},
		{name: "password, error on the sessions", handler: AdminUpdatePassword, body: password, sessionsErr: errBoom, want: http.StatusInternalServerError, audited: true},
		{name: "password, no storage of the tokens", handler: AdminUpdatePassword, body: password, withoutTokens: true, want: http.StatusInternalServerError},
		{name: "deletion", handler: AdminDelete, want: http.StatusOK, task: queue.MessageTaskDeleteUser, audited: true},
		{name: "deletion, error on the sessions", handler: AdminDelete, sessionsErr: errBoom, want: http.StatusOK, task: queue.MessageTaskDeleteUser, audited: true},
		{name: "deletion, no storage of the tokens", handler: AdminDelete, withoutTokens: true, want: http.StatusOK, task: queue.MessageTaskDeleteUser, audited: true},
		{name: "disabling", handler: AdminDisable, want: http.StatusOK, task: queue.MessageTaskDisableUser, audited: true},
		{name: "disabling, error on the sessions", handler: AdminDisable, sessionsErr: errBoom, want: http.StatusOK, task: queue.MessageTaskDisableUser, audited: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			messages := broker.NewMemory()
			testQueue = queue.New(messages)
			updated := false
			testStorage.UpdatePasswordByAdminFn = func(context.Context, string, string) error { updated = true; return nil }
			testTokens.deleteAllFn = func(_ context.Context, userID string) (map[string]time.Time, error) {
				if userID != "42" {
					t.Errorf("user = %q, want 42", userID)
				}
				return map[string]time.Time{"token-2": time.Now().Add(time.Hour)}, tt.sessionsErr
			}
			if tt.withoutTokens {
				testAccountFunctions.Tokens = nil
			}

			if got := serveAs(t, "manager-1", tt.handler, tt.body); got != tt.want {
				t.Errorf("status = %d, want %d", got, tt.want)
			}

			var got, want []string
			for _, sent := range messages.Sent() {
				if name, _, _ := queue.ParseMessageAndPayload([]byte(sent.Message), sent.Topic); sent.Topic != queue.TopicMail {
					got = append(got, name)
				}
			}
			if !tt.withoutTokens {
				want = append(want, queue.MessageCacheInvalidAuthToken)
			}
			if tt.task != "" {
				want = append(want, tt.task)
			}
			if !slices.Equal(got, want) {
				t.Errorf("messages = %q, want %q", got, want)
			}
			if audited := len(testAudit.lines) == 1; audited != tt.audited {
				t.Errorf("audit lines = %+v, want one: %v", testAudit.lines, tt.audited)
			}
			if tt.withoutTokens && updated {
				t.Error("the password is changed without the storage which ends the sessions")
			}
		})
	}
}

// A password set by a manager deletes the pending requests of the account, once it is saved and the sessions are ended.
//
//nolint:paralleltest // changes user.testProcesses
func TestAdminUpdatePassword_PendingRequests(t *testing.T) {
	const forgotPassword, requests = "the forgot password of 42", "the requests of 42"
	tests := []struct {
		name    string
		setup   func()
		want    int
		deleted []string
		audited bool
	}{
		{"success", func() {}, http.StatusOK, []string{forgotPassword, requests}, true},
		{"error on the forgot password", func() { testProcesses.forgotErr = errBoom }, http.StatusInternalServerError, []string{forgotPassword}, true},
		{"error on the requests", func() { testProcesses.requestsErr = errBoom }, http.StatusInternalServerError, []string{forgotPassword, requests}, true},
		{"password not saved", func() {
			testStorage.UpdatePasswordByAdminFn = func(context.Context, string, string) error { return errBoom }
		}, http.StatusInternalServerError, nil, false},
		{"no storage of the processes", func() {
			testAccountFunctions.Processes = nil
			testStorage.UpdatePasswordByAdminFn = func(context.Context, string, string) error {
				t.Error("the password is changed without the storage which deletes the requests")
				return nil
			}
		}, http.StatusInternalServerError, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			testTokens.deleteAllFn = func(context.Context, string) (map[string]time.Time, error) {
				if len(testProcesses.deleted) != 0 {
					t.Error("the requests are deleted before the end of the sessions")
				}
				return nil, nil
			}
			tt.setup()

			if got := serveAs(t, "manager-1", AdminUpdatePassword, `{"password":"secret"}`); got != tt.want {
				t.Errorf("status = %d, want %d", got, tt.want)
			}
			if !slices.Equal(testProcesses.deleted, tt.deleted) {
				t.Errorf("deleted = %q, want %q", testProcesses.deleted, tt.deleted)
			}
			if audited := len(testAudit.lines) == 1; audited != tt.audited {
				t.Errorf("audit lines = %+v, want one: %v", testAudit.lines, tt.audited)
			}
		})
	}
}

//nolint:paralleltest // changes user.testStorage
func TestAdminUpdateInformations(t *testing.T) {
	body := `{"first_name":"John","last_name":"Doe","email_address":"john@example.com","valid_email_address":true}`
	runHandlerCases(t, AdminUpdateInformations, []handlerCase{
		{"missing email address", `{}`, nil, http.StatusBadRequest},
		{"invalid email address", `{"email_address":"john"}`, nil, http.StatusBadRequest},
		{"storage not defined", body, withoutStorage, http.StatusInternalServerError},
		{"error", body, func() {
			testStorage.UpdateInformationsByAdminFn = func(context.Context, string, string, string, string, bool) error { return errBoom }
		}, http.StatusInternalServerError},
		{"success", body, func() {
			testStorage.UpdateInformationsByAdminFn = func(context.Context, string, string, string, string, bool) error { return nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testStorage
func TestAdminUpdateInformations_Trimmed(t *testing.T) {
	setup(t)
	var stored string
	testStorage.UpdateInformationsByAdminFn = func(_ context.Context, _, _, _, emailAddress string, _ bool) error {
		stored = emailAddress
		return nil
	}
	post := func(body string) *httptest.ResponseRecorder {
		req, _ := http.NewRequest(http.MethodPost, "/42", strings.NewReader(body))
		return apitest.Serve(newRouter(AdminUpdateInformations), req)
	}

	if rec := post(`{"email_address":" john@example.com "}`); rec.Code != http.StatusOK || stored != "john@example.com" {
		t.Errorf("padded email address: status = %d, stored = %q, want %d and the address trimmed", rec.Code, stored, http.StatusOK)
	}

	rec := post(`{"email_address":"   "}`)
	if reason := "error.admin.user.informations.update.email_address.not_found.reason"; rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), reason) {
		t.Errorf("spaces-only email address: status = %d, body = %s, want %d and %s", rec.Code, rec.Body.String(), http.StatusBadRequest, reason)
	}
}

// TestAdminUpdateInformations_EmailAddressOfAnotherAccount updates the account 42, whose address is john@example.com, with
// a storage comparing the addresses without the case and the accents, as the MongoDB plugin does.
//
//nolint:paralleltest // changes user.testStorage
func TestAdminUpdateInformations_EmailAddressOfAnotherAccount(t *testing.T) {
	const refused = `{"error":{"code":0,"domain":"registration","message":"error.admin.user.informations.update.message",` +
		`"reason":"error.registration.account.already_exists.reason",` +
		`"recovery":"error.registration.account.already_exists.recovery","field":"email_address"}}`

	tests := []struct {
		name         string
		emailAddress string
		owner        string // the ID of the enabled account found by the address, if any
		exists       bool
		detailsErr   error
		existsErr    error
		ownerErr     error
		updateErr    error
		taken        bool // another account takes the address between the check and the write
		want         int
	}{
		{name: "free address", emailAddress: "new@example.com", want: http.StatusOK},
		{name: "address of another enabled account", emailAddress: "jane@example.com", owner: "43", exists: true, want: http.StatusPreconditionFailed},
		{name: "address of a disabled account", emailAddress: "jane@example.com", exists: true, want: http.StatusPreconditionFailed},
		{name: "address of another account with spaces around", emailAddress: " jane@example.com ", owner: "43", exists: true, want: http.StatusPreconditionFailed},
		{name: "own address", emailAddress: "john@example.com", owner: "42", exists: true, want: http.StatusOK},
		{name: "own address in another case", emailAddress: "John@Example.com", owner: "42", exists: true, want: http.StatusOK},
		{name: "own address with an accent", emailAddress: "j\u00f6hn@example.com", owner: "42", exists: true, want: http.StatusOK},
		{name: "own address already shared with another account", emailAddress: "john@example.com", owner: "43", exists: true, want: http.StatusOK},
		{name: "account not loaded", emailAddress: "new@example.com", detailsErr: errBoom, want: http.StatusInternalServerError},
		{name: "address not checked", emailAddress: "new@example.com", existsErr: errBoom, want: http.StatusInternalServerError},
		{name: "owner not loaded", emailAddress: "jane@example.com", exists: true, ownerErr: errBoom, want: http.StatusInternalServerError},
		{name: "address taken between the check and the write", emailAddress: "jane@example.com", owner: "43", updateErr: errBoom, taken: true, want: http.StatusPreconditionFailed},
		{name: "address free, write failure", emailAddress: "new@example.com", updateErr: errBoom, want: http.StatusInternalServerError},
		{name: "own address, write failure", emailAddress: "john@example.com", owner: "42", exists: true, updateErr: errBoom, want: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			testAccounts.detailsFn = func(_ context.Context, userID string) (authentication.User, error) {
				return authentication.User{ID: userID, EmailAddress: "john@example.com"}, tt.detailsErr
			}
			trimmed, exists := strings.TrimSpace(tt.emailAddress), tt.exists
			testAccounts.emailAddressExistsFn = func(_ context.Context, emailAddress string) (bool, error) {
				return exists && emailAddress == trimmed, tt.existsErr
			}
			testAccounts.detailsByIdentifierFn = func(context.Context, string) (authentication.User, error) {
				if tt.ownerErr == nil && tt.owner == "" {
					return authentication.User{}, commonErrors.ErrNotFound
				}
				return authentication.User{ID: tt.owner}, tt.ownerErr
			}
			updated := false
			testStorage.UpdateInformationsByAdminFn = func(context.Context, string, string, string, string, bool) error {
				updated = tt.updateErr == nil
				exists = exists || tt.taken
				return tt.updateErr
			}

			req, _ := http.NewRequest(http.MethodPost, "/42", strings.NewReader(`{"email_address":"`+tt.emailAddress+`"}`))
			rec := apitest.Serve(newRouter(AdminUpdateInformations), req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, tt.want, rec.Body.String())
			}
			if tt.want == http.StatusPreconditionFailed && rec.Body.String() != refused {
				t.Errorf("body = %s, want %s", rec.Body.String(), refused)
			}
			if done := tt.want == http.StatusOK; updated != done || (len(testAudit.lines) == 1) != done {
				t.Errorf("updated = %v, audit lines = %d, want an update: %v", updated, len(testAudit.lines), done)
			}
		})
	}
}

//nolint:paralleltest // changes user.testStorage
func TestAdminUpdateInformations_WithoutAccounts(t *testing.T) {
	runHandlerCases(t, AdminUpdateInformations, []handlerCase{
		{"accounts not defined", `{"email_address":"john@example.com"}`, func() { testAccountFunctions.Accounts = nil }, http.StatusInternalServerError},
	})
}

//nolint:paralleltest // changes user.testStorage
func TestAdminUpdateDescription(t *testing.T) {
	body := `{"description":"hello","locale":"en"}`
	runHandlerCases(t, AdminUpdateDescription, []handlerCase{
		{"missing locale", `{"description":"hello"}`, nil, http.StatusBadRequest},
		{"unsupported locale", `{"locale":"xx"}`, nil, http.StatusBadRequest},
		{"storage not defined", body, withoutStorage, http.StatusInternalServerError},
		{"error", body, func() {
			testStorage.UpdateDescriptionByAdminFn = func(context.Context, string, string, string) error { return errBoom }
		}, http.StatusInternalServerError},
		{"success", body, func() {
			testStorage.UpdateDescriptionByAdminFn = func(context.Context, string, string, string) error { return nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testStorage
func TestAdminUpdateSocial(t *testing.T) {
	body := `{"facebook":"` + common.FacebookPrefix + `me","twitter":"` + common.TwitterPrefix + `me","instagram":"` + common.InstagramPrefix + `me"}`
	runHandlerCases(t, AdminUpdateSocial, []handlerCase{
		{"invalid facebook", `{"facebook":"me"}`, nil, http.StatusBadRequest},
		{"invalid twitter", `{"twitter":"me"}`, nil, http.StatusBadRequest},
		{"invalid instagram", `{"instagram":"me"}`, nil, http.StatusBadRequest},
		{"storage not defined", body, withoutStorage, http.StatusInternalServerError},
		{"error", body, func() {
			testStorage.UpdateSocialByAdminFn = func(context.Context, string, string, string, string) error { return errBoom }
		}, http.StatusInternalServerError},
		{"success", body, func() {
			testStorage.UpdateSocialByAdminFn = func(context.Context, string, string, string, string) error { return nil }
		}, http.StatusOK},
		{"success without network", `{}`, func() {
			testStorage.UpdateSocialByAdminFn = func(context.Context, string, string, string, string) error { return nil }
		}, http.StatusOK},
	})
}

// The texts typed by a manager follow the rules of the ones typed by the user: they are stored, and written in the audit
// log, without the spaces around, or refused with an error on their field.
//
//nolint:paralleltest // changes user.testStorage
func TestAdminChanges_Texts(t *testing.T) {
	const tooLong, onlyPrefix = "error.request.parameter.text.too_long.reason", "error.request.parameter.url.only_prefix.reason"
	repeat := func(n int) string { return strings.Repeat("é", n) }
	informations := func(firstName, lastName, emailAddress string) string {
		return `{"first_name":"` + firstName + `","last_name":"` + lastName + `","email_address":"` + emailAddress + `"}`
	}
	social := func(name, url string) string { return `{"` + name + `":"` + url + `"}` }
	facebook := func(n int) string { return common.FacebookPrefix + repeat(n-len(common.FacebookPrefix)) }
	address := func(n int) string { return repeat(n-len("@example.com")) + "@example.com" }
	name := repeat(common.NameMaxLength)

	tests := []struct {
		name    string
		handler gin.HandlerFunc
		body    string
		current string // the email address of the account
		stored  string // the texts stored, separated by "|"; empty if refused
		field   string
		reason  string
	}{
		{name: "informations, spaces around", handler: AdminUpdateInformations, body: informations(" John ", `\nDoe`, " john@example.com "), stored: "John|Doe|john@example.com"},
		{name: "longest informations", handler: AdminUpdateInformations, body: informations(name, name, address(common.EmailAddressMaxLength)), stored: name + "|" + name + "|" + address(common.EmailAddressMaxLength)},
		{name: "blank names", handler: AdminUpdateInformations, body: informations("   ", `\u200b`, "john@example.com"), stored: "||john@example.com"},
		{name: "first name too long", handler: AdminUpdateInformations, body: informations(name+"é", "", "john@example.com"), field: "first_name", reason: tooLong},
		{name: "last name too long", handler: AdminUpdateInformations, body: informations("", name+"é", "john@example.com"), field: "last_name", reason: tooLong},
		{name: "email address without a domain", handler: AdminUpdateInformations, body: informations("", "", "john@"), field: "email_address", reason: "error.admin.user.informations.update.email_address.invalid.reason"},
		{name: "email address too long", handler: AdminUpdateInformations, body: informations("", "", address(common.EmailAddressMaxLength+1)), field: "email_address", reason: tooLong},
		{name: "current email address, stored before the rule", handler: AdminUpdateInformations, body: informations("John", "Doe", "john@home"), current: "john@home", stored: "John|Doe|john@home"},

		{name: "description, spaces around", handler: AdminUpdateDescription, body: `{"locale":"en","description":" two\nlines \n"}`, stored: "two\nlines"},
		{name: "blank description", handler: AdminUpdateDescription, body: `{"locale":"en","description":" \u200b "}`, stored: ""},
		{name: "description too long", handler: AdminUpdateDescription, body: `{"locale":"en","description":"` + repeat(11) + `"}`, field: "description", reason: tooLong},

		{name: "social networks, spaces around", handler: AdminUpdateSocial, body: social("facebook", " "+common.FacebookPrefix+"me "), stored: common.FacebookPrefix + "me||"},
		{name: "blank social network", handler: AdminUpdateSocial, body: social("twitter", ` \u200b `), stored: "||"},
		{name: "longest social network", handler: AdminUpdateSocial, body: social("facebook", facebook(common.SocialNetworkMaxLength)), stored: facebook(common.SocialNetworkMaxLength) + "||"},
		{name: "social network too long", handler: AdminUpdateSocial, body: social("facebook", facebook(common.SocialNetworkMaxLength+1)), field: "facebook", reason: tooLong},
		{name: "facebook, prefix alone", handler: AdminUpdateSocial, body: social("facebook", common.FacebookPrefix), field: "facebook", reason: onlyPrefix},
		{name: "twitter, prefix alone", handler: AdminUpdateSocial, body: social("twitter", common.TwitterPrefix), field: "twitter", reason: onlyPrefix},
		{name: "instagram, prefix alone", handler: AdminUpdateSocial, body: social("instagram", common.InstagramPrefix), field: "instagram", reason: onlyPrefix},
		{name: "twitter, other prefix", handler: AdminUpdateSocial, body: social("twitter", "me"), field: "twitter", reason: "error.admin.user.social.update.twitter.prefix.reason"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			testAccounts.detailsFn = func(_ context.Context, userID string) (authentication.User, error) {
				return authentication.User{ID: userID, EmailAddress: tt.current}, nil
			}
			stored := ""
			testStorage.UpdateInformationsByAdminFn = func(_ context.Context, _, firstName, lastName, emailAddress string, _ bool) error {
				stored = firstName + "|" + lastName + "|" + emailAddress
				return nil
			}
			testStorage.UpdateDescriptionByAdminFn = func(_ context.Context, _, _, description string) error {
				if utf8.RuneCountInString(description) > 10 {
					return fmt.Errorf("storage: %w", texts.TooLongError{MaxLength: 10})
				}
				stored = description
				return nil
			}
			testStorage.UpdateSocialByAdminFn = func(_ context.Context, _, facebook, twitter, instagram string) error {
				stored = facebook + "|" + twitter + "|" + instagram
				return nil
			}

			req, _ := http.NewRequest(http.MethodPost, "/42", strings.NewReader(tt.body))
			rec := apitest.Serve(newRouter(tt.handler), req)

			if stored != tt.stored {
				t.Errorf("stored = %q, want %q", stored, tt.stored)
			}
			if tt.reason == "" {
				if rec.Code != http.StatusOK || len(testAudit.lines) != 1 {
					t.Fatalf("status = %d, audit lines = %+v, body = %s, want %d and a line", rec.Code, testAudit.lines, rec.Body.String(), http.StatusOK)
				}
				for key, value := range testAudit.lines[0].Values {
					if text, ok := value.(string); ok && text != strings.TrimSpace(text) {
						t.Errorf("audit value %s = %q, want it trimmed", key, text)
					}
				}
				return
			}
			if body := rec.Body.String(); rec.Code != http.StatusBadRequest || !strings.Contains(body, tt.reason) || !strings.Contains(body, `"field":"`+tt.field+`"`) {
				t.Errorf("status = %d, body = %s, want %d, %s and the field %s", rec.Code, body, http.StatusBadRequest, tt.reason, tt.field)
			}
			if len(testAudit.lines) != 0 {
				t.Errorf("audit lines = %+v, want none", testAudit.lines)
			}
		})
	}
}

//nolint:paralleltest // changes user.testStorage
func TestAdminUpdateSettings(t *testing.T) {
	body := `{"locale":"en","timezone":"Europe/Paris"}`
	runHandlerCases(t, AdminUpdateSettings, []handlerCase{
		{"missing locale", `{"timezone":"Europe/Paris"}`, nil, http.StatusBadRequest},
		{"missing timezone", `{"locale":"en"}`, nil, http.StatusBadRequest},
		{"unsupported locale", `{"locale":"xx","timezone":"Europe/Paris"}`, nil, http.StatusBadRequest},
		{"unsupported timezone", `{"locale":"en","timezone":"Mars/Base"}`, nil, http.StatusBadRequest},
		{"storage not defined", body, withoutStorage, http.StatusInternalServerError},
		{"error", body, func() {
			testStorage.UpdateSettingsByAdminFn = func(context.Context, string, string, string) error { return errBoom }
		}, http.StatusInternalServerError},
		{"success", body, func() {
			testStorage.UpdateSettingsByAdminFn = func(context.Context, string, string, string) error { return nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testStorage
func TestAdminUpdateNotifications(t *testing.T) {
	body := `{"notifications":["` + notifications.TypeNewLogin + `"]}`
	runHandlerCases(t, AdminUpdateNotifications, []handlerCase{
		{"unsupported notification", `{"notifications":["unknown"]}`, nil, http.StatusBadRequest},
		{"storage not defined", body, withoutStorage, http.StatusInternalServerError},
		{"error", body, func() {
			testStorage.UpdateNotificationsByAdminFn = func(context.Context, string, []string) error { return errBoom }
		}, http.StatusInternalServerError},
		{"success", body, func() {
			testStorage.UpdateNotificationsByAdminFn = func(context.Context, string, []string) error { return nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testStorage
func TestGetAdminUserTokens(t *testing.T) {
	runHandlerCases(t, GetAdminUserTokens, []handlerCase{
		{"storage not defined", "", withoutStorage, http.StatusInternalServerError},
		{"error", "", func() {
			testStorage.GetTokensForAdminFn = func(context.Context, string) (any, error) { return nil, errBoom }
		}, http.StatusInternalServerError},
		{"success", "", func() {
			testStorage.GetTokensForAdminFn = func(context.Context, string) (any, error) { return []string{"t"}, nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testTokens
func TestAdminDeleteUserToken(t *testing.T) {
	token := authentication.Token{UserID: "user", ExpirationDate: time.Now().Add(time.Hour)}
	getToken := func(tok authentication.Token, err error) func() {
		return func() {
			testTokens.detailsFn = func(context.Context, string) (authentication.Token, error) { return tok, err }
		}
	}
	deleteToken := func(err error) func() {
		return func() {
			testStorage.DeleteTokenByIDByAdminFn = func(context.Context, string) error { return err }
		}
	}
	both := func(a, b func()) func() { return func() { a(); b() } }

	runHandlerCases(t, AdminDeleteUserToken, []handlerCase{
		{"storage not defined", "", both(withoutStorage, getToken(token, nil)), http.StatusInternalServerError},
		{"tokens storage not defined", "", both(deleteToken(nil), func() { testAccountFunctions.Tokens = nil }), http.StatusInternalServerError},
		{"details error", "", both(deleteToken(nil), getToken(token, errBoom)), http.StatusInternalServerError},
		{"token not found", "", both(deleteToken(nil), getToken(authentication.Token{}, commonErrors.ErrNotFound)), http.StatusOK},
		{"delete error", "", both(deleteToken(errBoom), getToken(token, nil)), http.StatusInternalServerError},
		{"delete not found", "", both(deleteToken(commonErrors.ErrNotFound), getToken(token, nil)), http.StatusOK},
		{"success", "", both(deleteToken(nil), getToken(token, nil)), http.StatusOK},
	})

	// The other servers are told of the session ended, even when its deletion fails.
	former := testQueue
	t.Cleanup(func() { testQueue = former })
	for name, deleteErr := range map[string]error{"told": nil, "told with a deletion error": errBoom} {
		t.Run(name, func(t *testing.T) {
			setup(t)
			both(deleteToken(deleteErr), getToken(token, nil))()
			messages := broker.NewMemory()
			testQueue = queue.New(messages)

			serve(AdminDeleteUserToken, "")

			if sent := messages.Sent(); len(sent) != 1 || sent[0].Topic != queue.TopicCache {
				t.Errorf("messages = %+v, want the revocation of the token", sent)
			}
			if audited := len(testAudit.lines) == 1; audited != (deleteErr == nil) {
				t.Errorf("audit lines = %+v, want one only once the token is deleted", testAudit.lines)
			}
		})
	}
}

//nolint:paralleltest // changes user.testAccounts
func TestAdminDelete(t *testing.T) {
	user := authentication.User{ID: "42", EmailAddress: "john@example.com", Username: "john", Locale: "en"}
	runHandlerCases(t, AdminDelete, []handlerCase{
		{"details error", "", func() {
			testAccounts.detailsFn = func(context.Context, string) (authentication.User, error) { return user, errBoom }
		}, http.StatusInternalServerError},
		{"delete error", "", func() {
			testAccounts.detailsFn = func(context.Context, string) (authentication.User, error) { return user, nil }
			testAccounts.deleteFn = func(context.Context, string) error { return errBoom }
		}, http.StatusInternalServerError},
		{"success", "", func() {
			testAccounts.detailsFn = func(context.Context, string) (authentication.User, error) { return user, nil }
			testAccounts.deleteFn = func(context.Context, string) error { return nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testAccounts
func TestAdminDisable(t *testing.T) {
	user := authentication.User{ID: "42", EmailAddress: "john@example.com", Username: "john", Locale: "en"}
	runHandlerCases(t, AdminDisable, []handlerCase{
		{"error", "", func() {
			testAccounts.disableFn = func(context.Context, string) (authentication.User, error) { return user, errBoom }
		}, http.StatusInternalServerError},
		{"success", "", func() {
			testAccounts.disableFn = func(context.Context, string) (authentication.User, error) { return user, nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testAccounts
func TestAdminEnable(t *testing.T) {
	user := authentication.User{ID: "42", EmailAddress: "john@example.com", Username: "john", Locale: "en"}
	runHandlerCases(t, AdminEnable, []handlerCase{
		{"error", "", func() {
			testAccounts.enableFn = func(context.Context, string) (authentication.User, error) { return user, errBoom }
		}, http.StatusInternalServerError},
		{"success", "", func() {
			testAccounts.enableFn = func(context.Context, string) (authentication.User, error) { return user, nil }
		}, http.StatusOK},
	})
}

//nolint:paralleltest // changes user.testAudit, through user.setup
func TestAdminChanges_Audit(t *testing.T) {
	tests := []struct {
		name    string
		handler gin.HandlerFunc
		body    string
		action  string
		object  string
		values  map[string]any
	}{
		{"password", AdminUpdatePassword, `{"password":"Secret123"}`, "user.password.update", "user/42", nil},
		{"informations", AdminUpdateInformations, `{"first_name":"John","last_name":"Doe","email_address":"john@example.com","valid_email_address":true}`, "user.informations.update", "user/42", map[string]any{
			"first_name": "John", "last_name": "Doe", "email_address": "john@example.com", "valid_email_address": true,
		}},
		{"description", AdminUpdateDescription, `{"description":"hello","locale":"en"}`, "user.description.update", "user/42", map[string]any{"locale": "en", "description": "hello"}},
		{"social", AdminUpdateSocial, `{}`, "user.social.update", "user/42", map[string]any{"facebook": "", "twitter": "", "instagram": ""}},
		{"settings", AdminUpdateSettings, `{"locale":"en","timezone":"Europe/Paris"}`, "user.settings.update", "user/42", map[string]any{"locale": "en", "timezone": "Europe/Paris"}},
		{"notifications", AdminUpdateNotifications, `{"notifications":[]}`, "user.notifications.update", "user/42", map[string]any{"notifications": []string{}}},
		{"abilities", AddAbilities, `{"abilities":["manage_users"]}`, "user.abilities.add", "user/42", map[string]any{"abilities": []string{"manage_users"}}},
		{"token", AdminDeleteUserToken, "", "user.token.delete", "user/owner", map[string]any{"token_id": "42"}},
		{"delete", AdminDelete, "", "user.delete", "user/42", nil},
		{"disable", AdminDisable, "", "user.disable", "user/42", nil},
		// The ID of the path is the one of the disabled user document: the line names the user.
		{"enable", AdminEnable, "", "user.enable", "user/enabled-user", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			testTokens.detailsFn = func(context.Context, string) (authentication.Token, error) {
				return authentication.Token{UserID: "owner"}, nil
			}
			testAccounts.enableFn = func(context.Context, string) (authentication.User, error) {
				return authentication.User{ID: "enabled-user"}, nil
			}

			before := time.Now()
			if got := serveAs(t, "manager-1", tt.handler, tt.body); got != http.StatusOK {
				t.Fatalf("status = %d, want %d", got, http.StatusOK)
			}

			if len(testAudit.lines) != 1 {
				t.Fatalf("lines = %+v, want one", testAudit.lines)
			}
			line := testAudit.lines[0]
			if line.Manager != "manager-1" || line.ByKey || line.Action != tt.action || line.Object != tt.object || !reflect.DeepEqual(line.Values, tt.values) || line.Date.Before(before) {
				t.Errorf("line = %+v, want the manager, %s, %s, %v and the time", line, tt.action, tt.object, tt.values)
			}
		})
	}
}

//nolint:paralleltest // changes user.testAudit, through user.setup
func TestAdminChanges_AuditNotWrittenOnError(t *testing.T) {
	setup(t)
	testStorage.UpdatePasswordByAdminFn = func(context.Context, string, string) error { return errBoom }

	if got := serveAs(t, "manager-1", AdminUpdatePassword, `{"password":"Secret123"}`); got != http.StatusInternalServerError || len(testAudit.lines) != 0 {
		t.Errorf("status = %d, lines = %+v", got, testAudit.lines)
	}
}
