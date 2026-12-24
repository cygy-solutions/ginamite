//go:build integration

package mongodb

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/api/e2e"
	"github.com/cygy-solutions/ginamite/api/rights"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
)

// A new password deletes the pending requests of the account, however it is set, and only them.
func TestPendingRequests_Integration_NewPassword(t *testing.T) {
	t.Parallel()

	a := startThirdPartyAPI(t, true)
	a.addAccount(t, "jane", "jane@example.com", true)
	otherForgotPassword := a.process(t, "/forgotPassword", "", e2e.H{"identifier": "jane"})
	otherDisabling := a.process(t, "/account/disable", a.loginWithPassword(t, "jane", undeliverablePassword, http.StatusCreated), nil)
	managerID := a.addAccount(t, "manager", "manager@example.com", true)
	abilities := []string{rights.AbilityToManageUsers}
	if err := a.user(t, managerID).AddAbilities(t.Context(), abilities, abilities, a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	manager := a.loginWithPassword(t, "manager", undeliverablePassword, http.StatusCreated)
	password := e2e.H{"password": forgottenPassword}

	for name, set := range map[string]func(id, current, changePassword, forgotPassword string){
		"account": func(_, current, changePassword, _ string) {
			a.send(t, http.MethodPut, changePassword, current, nil, http.StatusOK)
		},
		"forgot": func(_, _, _, forgotPassword string) {
			a.send(t, http.MethodPut, forgotPassword, "", password, http.StatusOK)
		},
		"manager-set": func(id, _, _, _ string) {
			a.send(t, http.MethodPut, "/users/enabled/"+id+"/password", manager, password, http.StatusOK)
		},
	} {
		id := a.addAccount(t, name, name+"@example.com", true)
		current := a.loginWithPassword(t, name, undeliverablePassword, http.StatusCreated)
		changePassword := a.process(t, "/account/password", current, password)
		forgotPassword := a.process(t, "/forgotPassword", "", e2e.H{"identifier": name})
		// The address is not valid: the link is the one of the new address.
		changeEmailAddress := a.process(t, "/account/emailAddress", current, e2e.H{"email_address": name + "@example.org", "password": undeliverablePassword})
		links := []string{
			changePassword,
			strings.Replace(changeEmailAddress, "/emailAddress/", "/validateEmailAddress/", 1),
			a.process(t, "/account/disable", current, nil),
			a.process(t, "/account/delete", current, nil),
		}

		set(id, current, changePassword, forgotPassword)

		for _, link := range links {
			a.send(t, http.MethodPut, link, "", nil, http.StatusBadRequest)
		}
		a.send(t, http.MethodPut, forgotPassword, "", password, http.StatusBadRequest)
		for _, collection := range []string{model.UpdatePropertyProcessCollection, model.ForgotPasswordProcessCollection} {
			if left := a.documents(t, collection); len(left) != 1 {
				t.Errorf("%s: %d requests in %s, want the one of the other account", name, len(left), collection)
			}
		}
		a.loginWithPassword(t, name, forgottenPassword, http.StatusCreated)
	}

	a.send(t, http.MethodDelete, otherDisabling, "", nil, http.StatusOK)
	a.send(t, http.MethodPut, otherForgotPassword, "", password, http.StatusOK)
}
