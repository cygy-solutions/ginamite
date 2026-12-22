//go:build integration

package mongodb

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/api"
	"github.com/cygy-solutions/ginamite/api/e2e"
	"github.com/cygy-solutions/ginamite/common/broker"
	"github.com/cygy-solutions/ginamite/common/config"
	"github.com/cygy-solutions/ginamite/common/config/environment"
	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
)

// forgottenPassword is the new password of an account, set by the link of its forgot password.
const forgottenPassword = "Another-test-password-1"

// The password set by the link of the forgot password ends the sessions of the account, and only them. A link which does
// not work ends none.
func TestForgotPassword_Integration_Sessions(t *testing.T) {
	t.Parallel()

	a := startThirdPartyAPI(t, true)
	id := a.addAccount(t, "john", "john@example.com", true)
	a.addAccount(t, "jane", "jane@example.com", true)
	sessions := []string{
		a.loginWithPassword(t, "john", undeliverablePassword, http.StatusCreated),
		a.loginWithPassword(t, "john", undeliverablePassword, http.StatusCreated),
	}
	other := a.loginWithPassword(t, "jane", undeliverablePassword, http.StatusCreated)
	check := func(status int, tokens ...string) {
		t.Helper()

		for _, token := range tokens {
			a.send(t, http.MethodGet, "/account", token, nil, status)
			a.send(t, http.MethodGet, "/auth/tokens", token, nil, status)
		}
	}
	password := e2e.H{"password": forgottenPassword}

	// The link expired: MongoDB deleted its request.
	expired := a.process(t, "/forgotPassword", "", e2e.H{"identifier": "john"})
	if err := model.DeleteForgotPasswordProcessByUserID(t.Context(), id, a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	a.send(t, http.MethodPut, expired, "", password, http.StatusBadRequest)
	check(http.StatusOK, sessions...)

	link := a.process(t, "/forgotPassword", "", e2e.H{"identifier": "john"})
	a.send(t, http.MethodPut, link, "", password, http.StatusOK)
	check(http.StatusUnauthorized, sessions...)
	check(http.StatusOK, other)
	if !slices.ContainsFunc(a.broker.Sent(), func(sent broker.Sent) bool {
		return sent.Topic == queue.TopicCache && strings.Contains(sent.Message, queue.MessageCacheInvalidAuthToken)
	}) {
		t.Error("the end of the sessions is not sent to the other servers")
	}

	a.loginWithPassword(t, "john", undeliverablePassword, http.StatusBadRequest)
	session := a.loginWithPassword(t, "john", forgottenPassword, http.StatusCreated)
	check(http.StatusOK, session)

	// The link already used.
	a.send(t, http.MethodPut, link, "", password, http.StatusBadRequest)
	check(http.StatusOK, session, other)
}

// The limit of the forgot password emails counts each account apart, and the answer never changes.
func TestForgotPassword_Integration_EmailsLimit(t *testing.T) {
	t.Parallel()

	a := &thirdPartyAPI{undeliverableAPI: startUndeliverableAPI(t, "", func(s *api.Server) {
		s.Config.Environment = environment.Development
		s.Config.APIRateLimiter.Limits = config.RateLimitsConfiguration{ForgotPasswordEmails: config.RateLimitConfiguration{Requests: 2, Seconds: 3600}}
	})}
	a.addAccount(t, "john", "john@example.com", true)
	a.addAccount(t, "jane", "jane@example.com", true)

	answer := a.send(t, http.MethodPost, "/forgotPassword", "", e2e.H{"identifier": "unknown"}, http.StatusOK)
	// The username and the email address designate the same account.
	for _, identifier := range []string{"jane", "john", "john@example.com", "john", "john@example.com"} {
		got := a.send(t, http.MethodPost, "/forgotPassword", "", e2e.H{"identifier": identifier}, http.StatusOK)
		if len(got) != len(answer) || got["status"] != answer["status"] {
			t.Errorf("%s: answer = %v, want %v", identifier, got, answer)
		}
	}

	// The emails sent, by address, and the path of the last link.
	emails, link := map[string]int{}, ""
	for _, message := range a.broker.Sent() {
		name, content, _ := queue.ParseMessageAndPayload([]byte(message.Message), message.Topic)
		if name != queue.MessageMailForgotPasswordConfirmation {
			continue
		}
		payload := queue.MailForgotPasswordConfirmation{}
		if err := queue.UnmarshalPayload(content, &payload); err != nil {
			t.Fatal(err)
		}
		emails[payload.EmailAddress]++
		link = "/forgotPassword/" + payload.ProcessID + "/" + payload.ProcessCode
	}
	if emails["john@example.com"] != 2 || emails["jane@example.com"] != 1 {
		t.Errorf("emails = %v, want 2 for john and 1 for jane", emails)
	}

	// The last link sent still works.
	a.send(t, http.MethodPut, link, "", e2e.H{"password": forgottenPassword}, http.StatusOK)
	a.loginWithPassword(t, "john", forgottenPassword, http.StatusCreated)
}
