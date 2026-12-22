//go:build integration

package mongodb

import (
	"net/http"
	"testing"

	"github.com/cygy-solutions/ginamite/api/e2e"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
)

// TestUsername_Integration_EmailAddress checks, over HTTP on a real MongoDB server reachable at
// $MONGO_HOST:$MONGO_PORT (localhost:27017 if unset), that an account whose username is an email address, saved before
// the registration refused it, still logs in with it and saves its profile, and that its username does not change.
func TestUsername_Integration_EmailAddress(t *testing.T) {
	t.Parallel()

	const username = "jane@former.example.com"

	a := startUndeliverableAPI(t, "")
	password, err := authentication.EncryptPassword(undeliverablePassword)
	if err != nil {
		t.Fatal(err)
	}
	user := model.NewUser()
	user.Username, user.Slug = username, "jane"
	user.PrivateInfos.Email, user.PrivateInfos.IsEmailValid = "jane@example.com", true
	user.IdentificationMethods.Password = password
	user.Settings.Locale = "en"
	user.VersionOfTermsAccepted = "0" // the default version, required to save the profile.
	id, err := user.Save(t.Context(), a.plugin.database())
	if err != nil {
		t.Fatalf("Save() = %v", err)
	}

	request := a.NewRequest(t)
	request.Method = http.MethodPut
	request.Endpoint = "/account/infos"
	request.AuthToken = a.login(t, username)
	request.Body = e2e.H{"first_name": "Jane", "last_name": "Doe"}
	request.Expected.RenewedAuthToken = true
	request.OK()

	saved := &model.User{}
	if err := saved.GetByID(t.Context(), id, a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	if saved.Username != username || saved.PrivateInfos.FirstName != "Jane" || saved.PrivateInfos.LastName != "Doe" {
		t.Errorf("saved = %q, %+v, want the same username and the new names", saved.Username, saved.PrivateInfos)
	}
}
