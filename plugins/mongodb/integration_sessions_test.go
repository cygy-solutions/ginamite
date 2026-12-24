//go:build integration

package mongodb

import (
	"net/http"
	"testing"

	"github.com/cygy-solutions/ginamite/api/e2e"
	"github.com/cygy-solutions/ginamite/api/rights"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
)

// The new password of an account, its disabling and its deletion end its sessions before the answer, and only them: the
// worker does not run here.
func TestSessions_Integration(t *testing.T) {
	t.Parallel()

	a := startThirdPartyAPI(t, true)
	a.addAccount(t, "jane", "jane@example.com", true)
	other := a.loginWithPassword(t, "jane", undeliverablePassword, http.StatusCreated)
	managerID := a.addAccount(t, "manager", "manager@example.com", true)
	abilities := []string{rights.AbilityToManageUsers}
	if err := a.user(t, managerID).AddAbilities(t.Context(), abilities, abilities, a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	manager := a.loginWithPassword(t, "manager", undeliverablePassword, http.StatusCreated)
	password := e2e.H{"password": forgottenPassword}

	for name, tt := range map[string]struct {
		change  func(id, current string)
		current int // the status of the current session, then.
		worker  func(id string) (int, error)
	}{
		"password": {current: http.StatusOK, change: func(_, current string) {
			a.send(t, http.MethodPut, a.process(t, "/account/password", current, password), current, nil, http.StatusOK)
		}},
		"password-elsewhere": {current: http.StatusUnauthorized, change: func(_, current string) {
			a.send(t, http.MethodPut, a.process(t, "/account/password", current, password), "", nil, http.StatusOK)
		}},
		"password-manager": {current: http.StatusUnauthorized, change: func(id, _ string) {
			a.send(t, http.MethodPut, "/users/enabled/"+id+"/password", manager, password, http.StatusOK)
		}},
		"disabling": {current: http.StatusUnauthorized, change: func(_, current string) {
			a.send(t, http.MethodPut, a.process(t, "/account/disable", current, nil), current, nil, http.StatusOK)
		}, worker: func(id string) (int, error) {
			revoked, err := a.plugin.workers().Disable(t.Context(), id)
			return len(revoked), err
		}},
		"deletion": {current: http.StatusUnauthorized, change: func(_, current string) {
			a.send(t, http.MethodPut, a.process(t, "/account/delete", current, nil), current, nil, http.StatusOK)
		}, worker: func(id string) (int, error) {
			revoked, err := a.plugin.workers().Delete(t.Context(), id)
			return len(revoked), err
		}},
	} {
		id := a.addAccount(t, name, name+"@example.com", true)
		current := a.loginWithPassword(t, name, undeliverablePassword, http.StatusCreated)
		former := a.loginWithPassword(t, name, undeliverablePassword, http.StatusCreated)

		tt.change(id, current)

		a.send(t, http.MethodGet, "/auth/tokens", former, nil, http.StatusUnauthorized)
		a.send(t, http.MethodGet, "/auth/tokens", current, nil, tt.current)
		want := 0
		if tt.current == http.StatusOK {
			want = 1
		}
		if tokens, err := model.GetAuthTokens(t.Context(), id, a.plugin.database()); err != nil || len(tokens) != want {
			t.Errorf("%s: %d sessions, %v, want %d", name, len(tokens), err, want)
		}
		if tt.worker != nil {
			if revoked, err := tt.worker(id); err != nil || revoked != 0 {
				t.Errorf("%s: the worker ends %d sessions, %v, want none", name, revoked, err)
			}
		}
	}

	a.send(t, http.MethodGet, "/account", other, nil, http.StatusOK)
	a.send(t, http.MethodGet, "/account", manager, nil, http.StatusOK)
}
