//go:build integration

package mongodb

import (
	"net/http"
	"testing"

	"github.com/cygy-solutions/ginamite/api/e2e"
	"github.com/cygy-solutions/ginamite/api/rights"
	"github.com/cygy-solutions/ginamite/common/config"
	registrationErrors "github.com/cygy-solutions/ginamite/common/errors/registration"
	"github.com/cygy-solutions/ginamite/common/response"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// The tests below open the registration links and change the addresses end to end, over HTTP, on a real MongoDB server
// reachable at $MONGO_HOST:$MONGO_PORT (localhost:27017 if unset). Run them with "make integration".

// registrationAPI is an API with a users manager, signed in.
type registrationAPI struct {
	*thirdPartyAPI

	manager string // the auth token of the users manager.
}

func startRegistrationAPI(t *testing.T) *registrationAPI {
	t.Helper()

	a := &registrationAPI{thirdPartyAPI: startThirdPartyAPI(t, true)}
	id := a.addAccount(t, "manager", "manager@example.com", true)
	if err := a.user(t, id).AddAbilities(t.Context(), []string{rights.AbilityToManageUsers}, []string{rights.AbilityToManageUsers}, a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	a.manager = a.loginWithPassword(t, "manager", undeliverablePassword, http.StatusCreated)

	return a
}

// linkOf returns the ID of the account and the path of the registration link of the response.
func linkOf(t *testing.T, body map[string]any) (id, path string) {
	t.Helper()

	id, _ = body["id"].(string)
	key, _ := body["key"].(string)
	if id == "" || key == "" {
		t.Fatal("no registration link in the response")
	}

	return id, "/registration/" + id + "/" + key
}

// register registers an account and returns its ID and the path of its registration link.
func (a *registrationAPI) register(t *testing.T, username, emailAddress string) (id, path string) {
	t.Helper()

	return linkOf(t, a.send(t, http.MethodPost, "/registration", "", e2e.H{
		"username": username, "email_address": emailAddress, "password": forgottenPassword, "source": "web", "locale": "en",
		"device": e2e.H{"type": "browser", "name": "test"}, "terms_version": config.NewConfiguration().Terms.Version,
	}, http.StatusCreated))
}

// resend asks for another registration link and returns its path.
func (a *registrationAPI) resend(t *testing.T, username string) string {
	t.Helper()

	_, path := linkOf(t, a.send(t, http.MethodPost, "/registration/resend", "", e2e.H{"identifier": username, "password": forgottenPassword}, http.StatusOK))

	return path
}

// changeAddress changes the email address of the account as the users manager, to an address which is not valid.
func (a *registrationAPI) changeAddress(t *testing.T, id, emailAddress string) {
	t.Helper()

	a.send(t, http.MethodPut, "/users/enabled/"+id+"/informations", a.manager, e2e.H{"email_address": emailAddress}, http.StatusOK)
}

// checkNotConfirmed checks that the account still exists with the address, and is not confirmed.
func (a *registrationAPI) checkNotConfirmed(t *testing.T, id, emailAddress string) {
	t.Helper()

	if user := a.user(t, id); user.IsConfirmed() || user.PrivateInfos.Email != emailAddress {
		t.Errorf("confirmed = %v, address = %q, want not confirmed and %q", user.IsConfirmed(), user.PrivateInfos.Email, emailAddress)
	}
}

func TestRegistrationLink_Integration(t *testing.T) {
	t.Parallel()

	a := startRegistrationAPI(t)

	// The address did not change.
	id, link := a.register(t, "Alice", "alice@example.com")
	if token, _ := a.send(t, http.MethodPut, link, "", nil, http.StatusOK)["auth_token"].(string); token == "" {
		t.Error("the registration link opens no session")
	}
	if user := a.user(t, id); !user.Verified || !user.PrivateInfos.IsEmailValid || user.RegistrationInfos.Email != "" {
		t.Errorf("verified = %v, valid = %v, registration = %+v, want confirmed and the registration cleared", user.Verified, user.PrivateInfos.IsEmailValid, user.RegistrationInfos)
	}
	id, link = a.register(t, "Carol", "carol@example.com")
	a.send(t, http.MethodDelete, link, "", nil, http.StatusOK)
	if err := (&model.User{}).GetByID(t.Context(), id, a.plugin.database()); !model.IsNotFound(err) {
		t.Errorf("GetByID() = %v, want the account deleted", err)
	}

	// The former link neither confirms nor cancels the account once its address changed, the one asked for since does.
	id, link = a.register(t, "Bobby", "bobby@example.com")
	a.changeAddress(t, id, "bobby.new@example.com")
	a.send(t, http.MethodPut, link, "", nil, http.StatusBadRequest)
	a.send(t, http.MethodDelete, link, "", nil, http.StatusBadRequest)
	a.checkNotConfirmed(t, id, "bobby.new@example.com")
	renewed := a.resend(t, "Bobby")
	a.send(t, http.MethodPut, link, "", nil, http.StatusBadRequest)
	a.checkNotConfirmed(t, id, "bobby.new@example.com")
	a.send(t, http.MethodPut, renewed, "", nil, http.StatusOK)
	if user := a.user(t, id); !user.Verified || !user.PrivateInfos.IsEmailValid || user.PrivateInfos.Email != "bobby.new@example.com" {
		t.Errorf("verified = %v, address = %+v, want the new address confirmed", user.Verified, user.PrivateInfos)
	}
}

// The address changes between the check of the link and the write.
func TestRegistrationLink_Integration_AddressChangedMeanwhile(t *testing.T) {
	t.Parallel()

	a := startRegistrationAPI(t)
	for _, tt := range []struct {
		username, method string
		during           *func()
	}{
		{"Alice", http.MethodPut, &a.during.validate},
		{"Bobby", http.MethodDelete, &a.during.cancel},
	} {
		id, link := a.register(t, tt.username, tt.username+"@example.com")
		*tt.during = func() { a.changeAddress(t, id, tt.username+".new@example.com") }
		a.send(t, tt.method, link, "", nil, http.StatusBadRequest)
		a.checkNotConfirmed(t, id, tt.username+".new@example.com")
	}
}

// A link sent by a version which did not save its address answers as an expired one, and another one can be asked for.
func TestRegistrationLink_Integration_SentBeforeTheUpgrade(t *testing.T) {
	t.Parallel()

	a := startRegistrationAPI(t)
	id, link := a.register(t, "Alice", "alice@example.com")
	result, err := a.plugin.database().Collection(model.UserCollection).UpdateOne(t.Context(), bson.M{"username": "Alice"}, bson.M{"$unset": bson.M{"registrationInfos.email": ""}})
	if err != nil || result.ModifiedCount != 1 {
		t.Fatalf("UpdateOne() = %+v, %v", result, err)
	}

	a.send(t, http.MethodPut, link, "", nil, http.StatusBadRequest)
	a.send(t, http.MethodDelete, link, "", nil, http.StatusBadRequest)
	a.checkNotConfirmed(t, id, "alice@example.com")
	a.send(t, http.MethodPut, a.resend(t, "Alice"), "", nil, http.StatusOK)
}

// Another account, just registered, takes the address between the check of a users manager and the write, which the
// unique index refuses.
func TestAdminUpdateInformations_Integration_AddressTakenMeanwhile(t *testing.T) {
	t.Parallel()

	a := startRegistrationAPI(t)
	id := a.addAccount(t, "john", "john@example.com", true)
	a.during.updateInformations = func() { a.addAccount(t, "jane", "taken@example.com", true) }

	request := a.NewRequest(t)
	request.Method, request.Endpoint, request.AuthToken = http.MethodPut, "/users/enabled/"+id+"/informations", a.manager
	request.Body = e2e.H{"email_address": "taken@example.com", "valid_email_address": false}
	request.Expected.Code = http.StatusPreconditionFailed
	request.Expected.Error = response.Error{Domain: registrationErrors.Domain, Code: registrationErrors.AccountAlreadyExists}
	request.Do()

	if stored := a.user(t, id).PrivateInfos.Email; stored != "john@example.com" {
		t.Errorf("address = %q, want it unchanged", stored)
	}
}
