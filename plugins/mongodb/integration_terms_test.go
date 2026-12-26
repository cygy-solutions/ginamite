//go:build integration

package mongodb

import (
	"net/http"
	"testing"
)

// A user who has not accepted the latest terms deletes or disables the account, and changes nothing else.
func TestTerms_Integration_LeaveWithoutAccepting(t *testing.T) {
	t.Parallel()

	a := startThirdPartyAPI(t, true)
	for name, endpoint := range map[string]string{"deletion": "/account/delete", "disabling": "/account/disable"} {
		id := a.addAccount(t, name, name+"@example.com", true)
		if err := a.user(t, id).AcceptVersionOfTerms(t.Context(), "former", a.plugin.database()); err != nil {
			t.Fatal(err)
		}
		token := a.loginWithPassword(t, name, undeliverablePassword, http.StatusCreated)

		for _, refused := range []struct{ method, endpoint string }{
			{http.MethodPut, "/account/infos"},
			{http.MethodPut, "/account/settings"},
			{http.MethodPut, "/account/social"},
			{http.MethodPost, "/account/emailAddress"},
			{http.MethodPost, "/account/password"},
		} {
			a.send(t, refused.method, refused.endpoint, token, nil, http.StatusPreconditionFailed)
		}

		a.send(t, http.MethodDelete, a.process(t, endpoint, token, nil), "", nil, http.StatusOK)
		a.send(t, http.MethodPut, a.process(t, endpoint, token, nil), "", nil, http.StatusOK)
		a.send(t, http.MethodGet, "/account", token, nil, http.StatusUnauthorized)
	}
}
