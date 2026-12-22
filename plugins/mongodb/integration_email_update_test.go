//go:build integration

package mongodb

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cygy-solutions/ginamite/api"
	"github.com/cygy-solutions/ginamite/api/e2e"
	"github.com/cygy-solutions/ginamite/api/route/account"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/config"
	accountErrors "github.com/cygy-solutions/ginamite/common/errors/account"
	registrationErrors "github.com/cygy-solutions/ginamite/common/errors/registration"
	requestErrors "github.com/cygy-solutions/ginamite/common/errors/request"
	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/common/response"
	apiFunctions "github.com/cygy-solutions/ginamite/plugins/mongodb/api/functions"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const newAddress = "new@example.com"

// emailUpdateAPI is an API with an account, "john", signed in.
type emailUpdateAPI struct {
	*undeliverableAPI

	id, emailAddress, token string
}

// startEmailUpdateAPI starts the API, without limit of the requests unless configured, until the end of the test.
func startEmailUpdateAPI(t *testing.T, configure ...func(*api.Server)) *emailUpdateAPI {
	t.Helper()

	noLimit := func(s *api.Server) { s.Config.APIRateLimiter.Limits = config.RateLimitsConfiguration{} }
	a := &emailUpdateAPI{undeliverableAPI: startUndeliverableAPI(t, undeliverableSecret, append([]func(*api.Server){noLimit}, configure...)...)}
	a.id, a.emailAddress = a.addUser(t, "john")
	a.acceptTerms(t)
	a.token = a.login(t, a.emailAddress)

	return a
}

// acceptTerms accepts the latest terms for every account.
func (a *emailUpdateAPI) acceptTerms(t *testing.T) {
	t.Helper()

	_, err := a.plugin.database().Collection(model.UserCollection).UpdateMany(t.Context(), bson.M{}, bson.M{"$set": bson.M{"versionOfTermsAccepted": config.NewConfiguration().Terms.Version}})
	if err != nil {
		t.Fatal(err)
	}
}

// link is the ID and the key of the link of a mail.
type link struct{ ID, Key string }

// update asks for the update of the email address of the account and returns the link sent.
func (a *emailUpdateAPI) update(t *testing.T, body e2e.H, status int, expected ...response.Error) link {
	t.Helper()

	var l link
	request := a.NewRequest(t)
	request.Method, request.Endpoint, request.AuthToken, request.Body = http.MethodPost, "/account/emailAddress", a.token, body
	request.Expected.Code, request.Response = status, &l
	if len(expected) > 0 {
		request.Expected.Error = expected[0]
	}
	request.Do()

	return l
}

// open opens a link with the route, "emailAddress" (to accept the update, or to cancel it with the method DELETE) or
// "validateEmailAddress" (to apply it), and returns the link sent then, if any.
func (a *emailUpdateAPI) open(t *testing.T, method, route string, l link, status int) link {
	t.Helper()

	var next link
	request := a.NewRequest(t)
	request.Method, request.Endpoint = method, "/account/"+route+"/"+l.ID+"/"+l.Key
	request.Expected.Code, request.Response = status, &next
	request.Do()

	return next
}

// checkAddress checks the address of the account, whether it is valid, and that it logs in with it.
func (a *emailUpdateAPI) checkAddress(t *testing.T, emailAddress string, valid bool) {
	t.Helper()

	user := &model.User{}
	if err := user.GetByID(t.Context(), a.id, a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	if user.PrivateInfos.Email != emailAddress || user.PrivateInfos.IsEmailValid != valid || !user.IsConfirmed() {
		t.Errorf("address = %q, valid = %v, confirmed = %v, want %q, %v and confirmed", user.PrivateInfos.Email, user.PrivateInfos.IsEmailValid, user.IsConfirmed(), emailAddress, valid)
	}
	a.login(t, emailAddress)
}

// mails returns the mails of the update sent since the start, as "type recipient".
func (a *emailUpdateAPI) mails(t *testing.T) []string {
	t.Helper()

	var mails []string
	for _, sent := range a.broker.Sent() {
		messageType, payload, ok := queue.ParseMessageAndPayload([]byte(sent.Message), sent.Topic)
		if !ok || !slices.Contains([]string{queue.MessageMailUpdateEmailAddressConfirmation, queue.MessageMailUpdateEmailAddressAccepted, queue.MessageMailUpdateEmailAddressConfirmed, queue.MessageMailValidateNewEmailAddress}, messageType) {
			continue
		}
		var mail queue.MailNotification
		if err := queue.UnmarshalPayload(payload, &mail); err != nil {
			t.Fatal(err)
		}
		mails = append(mails, messageType+" "+mail.EmailAddress)
	}

	return mails
}

// checkMails checks the mails of the update sent since the start.
func (a *emailUpdateAPI) checkMails(t *testing.T, want ...string) {
	t.Helper()

	if got := a.mails(t); !slices.Equal(got, want) {
		t.Errorf("mails = %v, want %v", got, want)
	}
}

// checkSameExpiry checks that the processes of two links expire at the same time.
func (a *emailUpdateAPI) checkSameExpiry(t *testing.T, links ...link) {
	t.Helper()

	createdAt := map[any]any{}
	for _, process := range a.documents(t, model.UpdatePropertyProcessCollection) {
		if id, ok := process["_id"].(bson.ObjectID); ok {
			createdAt[id.Hex()] = process["createdAt"]
		}
	}
	for _, l := range links {
		if createdAt[l.ID] == nil || createdAt[l.ID] != createdAt[links[0].ID] {
			t.Errorf("creation of the processes = %v, want the same one for %s", createdAt, l.ID)
		}
	}
}

// pendingRequest is a request of the user confirmed by a link: the route and the body to validate it.
type pendingRequest struct {
	route string
	link  link
	body  e2e.H
}

// startPendingRequests starts one request of each type, besides the update of the email address.
func (a *emailUpdateAPI) startPendingRequests(t *testing.T) []pendingRequest {
	t.Helper()

	const newPassword = "Another-test-password-1"
	requests := []pendingRequest{}
	for _, start := range []struct {
		route         string
		body, confirm e2e.H
	}{
		{"/forgotPassword", e2e.H{"identifier": "john"}, e2e.H{"password": newPassword}},
		{"/account/password", e2e.H{"password": newPassword}, nil},
		{"/account/delete", nil, nil},
		{"/account/disable", nil, nil},
	} {
		var l link
		request := a.NewRequest(t)
		request.Method, request.Endpoint, request.AuthToken, request.Body, request.Response = http.MethodPost, start.route, a.token, start.body, &l
		request.OK()
		if l.ID == "" {
			t.Fatalf("%s: no process in the answer", start.route)
		}
		requests = append(requests, pendingRequest{start.route, l, start.confirm})
	}

	return requests
}

// checkNoPendingRequest checks that the links of the requests are refused, and that no request is left.
func (a *emailUpdateAPI) checkNoPendingRequest(t *testing.T, requests []pendingRequest) {
	t.Helper()

	for _, pending := range requests {
		request := a.NewRequest(t)
		request.Method, request.Endpoint, request.Body = http.MethodPut, pending.route+"/"+pending.link.ID+"/"+pending.link.Key, pending.body
		request.Expected.Code = http.StatusBadRequest
		request.Do()
	}
	for _, collection := range []string{model.UpdatePropertyProcessCollection, model.ForgotPasswordProcessCollection} {
		if left := a.documents(t, collection); len(left) != 0 {
			t.Errorf("%s = %v, want no pending request", collection, left)
		}
	}
}

// The tests below update the email address of an account over HTTP, on a real MongoDB server, see "make integration".

func TestEmailUpdate_Integration_ValidAddress(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t)

	// The link of the current address sends the one of the new address, and changes nothing.
	accept := a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	a.checkAddress(t, a.emailAddress, true)
	apply := a.open(t, http.MethodPut, "emailAddress", accept, http.StatusOK)
	a.checkAddress(t, a.emailAddress, true)
	acceptedMails := []string{queue.MessageMailValidateNewEmailAddress + " " + newAddress, queue.MessageMailUpdateEmailAddressAccepted + " " + a.emailAddress}
	a.checkMails(t, acceptedMails...)
	if valid, err := a.plugin.workers().IsValid(t.Context(), a.emailAddress); err != nil || !valid {
		t.Errorf("IsValid() = %v, %v, want the mails still sent to the current address", valid, err)
	}

	// Each link is opened once.
	a.open(t, http.MethodPut, "emailAddress", accept, http.StatusBadRequest)

	// The link of the new address applies the update.
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusOK)
	a.checkAddress(t, newAddress, true)
	a.checkMails(t, append(acceptedMails, queue.MessageMailUpdateEmailAddressConfirmed+" "+a.emailAddress)...)
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusBadRequest)
	a.open(t, http.MethodDelete, "emailAddress", accept, http.StatusBadRequest)

	var actions []string
	for _, line := range a.documents(t, model.AuditCollection) {
		action, _ := line["action"].(string)
		actions = append(actions, action)
	}
	if want := []string{"account.update_email.accept", "account.update_email.validate"}; !slices.Equal(actions, want) {
		t.Errorf("audit log = %v, want %v", actions, want)
	}
}

func TestEmailUpdate_Integration_LinksWithoutEffect(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t)
	const otherAddress = "other@example.com"

	// The link of the current address does not apply the update, and the one of the new address does not accept it.
	accept := a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	a.open(t, http.MethodPut, "validateEmailAddress", accept, http.StatusBadRequest)
	apply := a.open(t, http.MethodPut, "emailAddress", accept, http.StatusOK)
	a.open(t, http.MethodPut, "emailAddress", apply, http.StatusBadRequest)
	a.checkAddress(t, a.emailAddress, true)

	// A newer request replaces the update, whatever its step.
	newer := a.update(t, e2e.H{"email_address": otherAddress}, http.StatusOK)
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusBadRequest)
	newest := a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	a.open(t, http.MethodPut, "emailAddress", newer, http.StatusBadRequest)

	// Cancelled.
	a.open(t, http.MethodDelete, "emailAddress", newest, http.StatusOK)
	a.open(t, http.MethodPut, "emailAddress", newest, http.StatusBadRequest)

	// Accepted, then cancelled with the key of the first link, once.
	accept = a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	apply = a.open(t, http.MethodPut, "emailAddress", accept, http.StatusOK)
	a.open(t, http.MethodPut, "emailAddress", accept, http.StatusBadRequest)
	a.checkSameExpiry(t, accept, apply)
	a.open(t, http.MethodDelete, "emailAddress", accept, http.StatusOK)
	a.open(t, http.MethodDelete, "emailAddress", accept, http.StatusBadRequest)
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusBadRequest)

	// Three wrong keys delete the whole update.
	accept = a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	apply = a.open(t, http.MethodPut, "emailAddress", accept, http.StatusOK)
	for range 3 {
		a.open(t, http.MethodDelete, "emailAddress", link{accept.ID, "wrong"}, http.StatusBadRequest)
	}
	a.open(t, http.MethodDelete, "emailAddress", accept, http.StatusBadRequest)
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusBadRequest)

	// The key of the first link does not cancel a newer request.
	accept = a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	a.open(t, http.MethodPut, "emailAddress", accept, http.StatusOK)
	newer = a.update(t, e2e.H{"email_address": otherAddress}, http.StatusOK)
	a.open(t, http.MethodDelete, "emailAddress", accept, http.StatusBadRequest)
	a.open(t, http.MethodDelete, "emailAddress", newer, http.StatusOK)

	// Expired: MongoDB deletes the request.
	apply = a.open(t, http.MethodPut, "emailAddress", a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK), http.StatusOK)
	if err := apiFunctions.NewProcesses(a.plugin.database).DeleteProcessByID(t.Context(), apply.ID); err != nil {
		t.Fatal(err)
	}
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusBadRequest)
	a.checkAddress(t, a.emailAddress, true)
}

func TestEmailUpdate_Integration_AddressTakenMeanwhile(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t)
	apply := a.open(t, http.MethodPut, "emailAddress", a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK), http.StatusOK)
	a.addUser(t, strings.TrimSuffix(newAddress, "@example.com"))

	request := a.NewRequest(t)
	request.Method, request.Endpoint = http.MethodPut, "/account/validateEmailAddress/"+apply.ID+"/"+apply.Key
	request.Expected.Code = http.StatusPreconditionFailed
	request.Expected.Error = response.Error{Domain: registrationErrors.Domain, Code: registrationErrors.AccountAlreadyExists, Message: "taken"}
	request.Do()
	a.checkAddress(t, a.emailAddress, true)
}

// takenDuringUpdate is a storage whose first checks do not see the account which takes the address: the unique index of
// the database refuses the write.
type takenDuringUpdate struct {
	account.AccountsStorage

	unseen atomic.Int32
}

func (s *takenDuringUpdate) DoesAccountWithEmailAddressExist(ctx context.Context, emailAddress string) (bool, error) {
	if s.unseen.Add(-1) >= 0 {
		return false, nil
	}

	return s.AccountsStorage.DoesAccountWithEmailAddressExist(ctx, emailAddress)
}

func TestEmailUpdate_Integration_AddressTakenDuringTheUpdate(t *testing.T) {
	t.Parallel()

	storage := &takenDuringUpdate{}
	a := startEmailUpdateAPI(t, func(s *api.Server) {
		storage.AccountsStorage = s.Account.Accounts
		s.Account.Accounts = storage
	})
	apply := a.open(t, http.MethodPut, "emailAddress", a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK), http.StatusOK)
	a.addUser(t, strings.TrimSuffix(newAddress, "@example.com"))
	storage.unseen.Store(1)

	request := a.NewRequest(t)
	request.Method, request.Endpoint = http.MethodPut, "/account/validateEmailAddress/"+apply.ID+"/"+apply.Key
	request.Expected.Code = http.StatusPreconditionFailed
	request.Expected.Error = response.Error{Domain: registrationErrors.Domain, Code: registrationErrors.AccountAlreadyExists, Message: "taken"}
	request.Do()
	a.checkAddress(t, a.emailAddress, true)
}

// A new email address, applied by the user or by a users manager, deletes every pending request of the account.
func TestEmailUpdate_Integration_PendingRequests(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t)
	requests := a.startPendingRequests(t)
	apply := a.open(t, http.MethodPut, "emailAddress", a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK), http.StatusOK)
	if left := a.documents(t, model.ForgotPasswordProcessCollection); len(left) != 1 {
		t.Errorf("forgot password requests = %v, want the pending one until the address is applied", left)
	}
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusOK)
	a.checkNoPendingRequest(t, requests)
	a.checkAddress(t, newAddress, true)

	requests = a.startPendingRequests(t)
	users := apiFunctions.NewUsers(a.plugin.database, a.plugin.Settings)
	if err := users.UpdateInformationsByAdmin(t.Context(), a.id, "John", "Doe", "manager@example.com", true); err != nil {
		t.Fatal(err)
	}
	a.checkNoPendingRequest(t, requests)
	a.checkAddress(t, "manager@example.com", true)
}

// The new address applies only to the address the account had at the request.
func TestEmailUpdate_Integration_AddressChangedSinceTheRequest(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t)
	setAddress := func(emailAddress string) {
		t.Helper()

		_, err := a.plugin.database().Collection(model.UserCollection).UpdateOne(t.Context(), bson.M{"username": "john"}, bson.M{"$set": bson.M{"privateInfos.email": emailAddress}})
		if err != nil {
			t.Fatal(err)
		}
	}

	apply := a.open(t, http.MethodPut, "emailAddress", a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK), http.StatusOK)
	setAddress("changed-1@example.com")
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusBadRequest)
	a.checkAddress(t, "changed-1@example.com", true)

	accept := a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	setAddress("changed-2@example.com")
	a.open(t, http.MethodPut, "emailAddress", accept, http.StatusBadRequest)
	a.checkAddress(t, "changed-2@example.com", true)
}

// An email address changed by a users manager cancels the update started by the user, at each of its steps.
func TestEmailUpdate_Integration_ChangedByUsersManager(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t)
	users := apiFunctions.NewUsers(a.plugin.database, a.plugin.Settings)
	change := func(firstName, emailAddress string) {
		t.Helper()

		if err := users.UpdateInformationsByAdmin(t.Context(), a.id, firstName, "Doe", emailAddress, true); err != nil {
			t.Fatal(err)
		}
	}

	// The other informations do not cancel it.
	accept := a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	change("Johnny", a.emailAddress)
	apply := a.open(t, http.MethodPut, "emailAddress", accept, http.StatusOK)

	change("John", "manager-1@example.com")
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusBadRequest)
	a.checkAddress(t, "manager-1@example.com", true)

	accept = a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	change("John", "manager-2@example.com")
	a.open(t, http.MethodPut, "emailAddress", accept, http.StatusBadRequest)
	a.checkAddress(t, "manager-2@example.com", true)
}

// The link confirming the current email address does not confirm another one.
func TestEmailUpdate_Integration_LinkOfTheConfirmedAddress(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t)
	users := apiFunctions.NewUsers(a.plugin.database, a.plugin.Settings)
	a.mark(t, undeliverableSecret, a.emailAddress, http.StatusNoContent)
	confirm := func() link {
		t.Helper()

		var l link
		request := a.NewRequest(t)
		request.Method, request.Endpoint, request.AuthToken, request.Response = http.MethodPost, "/account/confirmEmailAddress", a.token, &l
		request.OK()

		return l
	}

	former := confirm()
	if err := users.UpdateInformationsByAdmin(t.Context(), a.id, "John", "Doe", newAddress, false); err != nil {
		t.Fatal(err)
	}
	a.open(t, http.MethodPut, "validateEmailAddress", former, http.StatusBadRequest)
	a.checkAddress(t, newAddress, false)

	a.open(t, http.MethodPut, "validateEmailAddress", confirm(), http.StatusOK)
	a.checkAddress(t, newAddress, true)
}

func TestEmailUpdate_Integration_NotValidAddress(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t)
	a.addUser(t, "jane")
	a.mark(t, undeliverableSecret, a.emailAddress, http.StatusNoContent)

	// The password comes first: without it, the answer does not depend on the new address.
	for _, emailAddress := range []string{newAddress, "jane@example.com"} {
		a.update(t, e2e.H{"email_address": emailAddress}, http.StatusBadRequest, response.Error{Domain: requestErrors.Domain, Code: requestErrors.NotFoundParameterValue, Message: "missing"})
		a.update(t, e2e.H{"email_address": emailAddress, "password": "wrong"}, http.StatusBadRequest, response.Error{Domain: requestErrors.Domain, Code: requestErrors.InvalidParameterValue, Message: "wrong"})
	}
	a.update(t, e2e.H{"email_address": "jane@example.com", "password": undeliverablePassword}, http.StatusPreconditionFailed, response.Error{Domain: registrationErrors.Domain, Code: registrationErrors.AccountAlreadyExists, Message: "taken"})
	a.checkMails(t)

	// The link is sent to the new address only, which replaces the current one once it is opened.
	apply := a.update(t, e2e.H{"email_address": newAddress, "password": undeliverablePassword}, http.StatusOK)
	a.checkAddress(t, a.emailAddress, false)
	a.open(t, http.MethodPut, "validateEmailAddress", apply, http.StatusOK)
	a.checkAddress(t, newAddress, true)
	a.checkMails(t, queue.MessageMailValidateNewEmailAddress+" "+newAddress)

	// The forgot password works with the new address, whose mails are sent.
	var forgotten link
	request := a.NewRequest(t)
	request.Method, request.Endpoint, request.Body, request.Response = http.MethodPost, "/forgotPassword", e2e.H{"identifier": newAddress}, &forgotten
	request.OK()
	if forgotten.ID == "" {
		t.Error("no request of a new password for the new address")
	}
	if valid, err := a.plugin.workers().IsValid(t.Context(), newAddress); err != nil || !valid {
		t.Errorf("IsValid() = %v, %v, want the mails sent to the new address", valid, err)
	}
}

func TestEmailUpdate_Integration_NoPassword(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t)
	a.mark(t, undeliverableSecret, a.emailAddress, http.StatusNoContent)
	_, err := a.plugin.database().Collection(model.UserCollection).UpdateOne(t.Context(), bson.M{"username": "john"}, bson.M{"$unset": bson.M{"identificationMethods.password": ""}})
	if err != nil {
		t.Fatal(err)
	}

	for _, body := range []e2e.H{{"email_address": newAddress}, {"email_address": newAddress, "password": undeliverablePassword}} {
		a.update(t, body, http.StatusPreconditionFailed, response.Error{Domain: accountErrors.Domain, Code: accountErrors.NoPassword, Message: "no password"})
	}
	a.checkMails(t)
	for _, process := range a.documents(t, model.UpdatePropertyProcessCollection) {
		if process["type"] == authentication.ProcessApplyEmailAddress {
			t.Errorf("process = %v, want none", process)
		}
	}
}

// The checks of the password share the limit of the logins; an update without password check does not count.
func TestEmailUpdate_Integration_Limit(t *testing.T) {
	t.Parallel()

	a := startEmailUpdateAPI(t, func(s *api.Server) {
		s.Config.APIRateLimiter.Limits.Authentication = config.RateLimitConfiguration{Requests: 3, Seconds: 3600}
	})
	for range 4 {
		a.update(t, e2e.H{"email_address": newAddress}, http.StatusOK)
	}

	// The login of the start is the first of the three tries.
	a.mark(t, undeliverableSecret, a.emailAddress, http.StatusNoContent)
	for range 2 {
		a.update(t, e2e.H{"email_address": newAddress, "password": "wrong"}, http.StatusBadRequest)
	}
	a.update(t, e2e.H{"email_address": newAddress, "password": undeliverablePassword}, http.StatusTooManyRequests)
	request := a.NewRequest(t)
	request.Method, request.Endpoint = http.MethodPost, "/auth/login"
	request.Body = e2e.H{"identifier": "john", "password": undeliverablePassword, "source": "web", "device": e2e.H{"type": "browser", "name": "test"}}
	request.Expected.Code = http.StatusTooManyRequests
	request.Do()
}
