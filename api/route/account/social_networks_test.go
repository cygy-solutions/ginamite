package account

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/common"
)

//nolint:paralleltest // changes account.testAccounts
func TestUpdateSocialNetworks(t *testing.T) {
	body := `{"facebook":"` + common.FacebookPrefix + `me","twitter":"` + common.TwitterPrefix + `me","instagram":"` + common.InstagramPrefix + `me"}`
	update := func(err error) func() {
		return func() {
			testAccounts.UpdateUserSocialNetworksFn = func(context.Context, string, string, string, string) error { return err }
		}
	}

	runCases(t, UpdateSocialNetworks, []testCase{
		{name: "storage of the accounts not defined", userID: testUserID, body: body, setup: withoutAccounts, want: http.StatusInternalServerError},
		{name: "invalid facebook", userID: testUserID, body: `{"facebook":"me"}`, setup: update(nil), want: http.StatusBadRequest},
		{name: "invalid twitter", userID: testUserID, body: `{"twitter":"me"}`, setup: update(nil), want: http.StatusBadRequest},
		{name: "invalid instagram", userID: testUserID, body: `{"instagram":"me"}`, setup: update(nil), want: http.StatusBadRequest},
		{name: "update error", userID: testUserID, body: body, setup: update(errBoom), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, body: body, setup: update(nil), want: http.StatusOK},
		{name: "success without network", userID: testUserID, body: `{}`, setup: update(nil), want: http.StatusOK},
	})
}

//nolint:paralleltest // changes account.testAccounts
func TestUpdateSocialNetworks_Texts(t *testing.T) {
	for i, network := range []struct{ name, prefix string }{
		{"facebook", common.FacebookPrefix},
		{"twitter", common.TwitterPrefix},
		{"instagram", common.InstagramPrefix},
	} {
		var stored string
		store := func() {
			testAccounts.UpdateUserSocialNetworksFn = func(_ context.Context, _, facebook, twitter, instagram string) error {
				stored = []string{facebook, twitter, instagram}[i]
				return nil
			}
		}
		storedAs := func(want string) func(*testing.T, string) {
			return func(t *testing.T, _ string) {
				t.Helper()
				if stored != want {
					t.Errorf("stored = %q, want %q", stored, want)
				}
			}
		}
		body := func(url string) string { return `{"` + network.name + `":"` + url + `"}` }
		field := `"field":"` + network.name + `"`
		longest := network.prefix + strings.Repeat("é", common.SocialNetworkMaxLength-len(network.prefix))

		t.Run(network.name, func(t *testing.T) {
			runCases(t, UpdateSocialNetworks, []testCase{
				{name: "spaces around", userID: testUserID, body: body(" " + network.prefix + `me\n`), setup: store, want: http.StatusOK, check: storedAs(network.prefix + "me")},
				{name: "longest", userID: testUserID, body: body(longest), setup: store, want: http.StatusOK, check: storedAs(longest)},
				{name: "blank", userID: testUserID, body: body(` \u200b `), setup: store, want: http.StatusOK, check: storedAs("")},
				{name: "too long", userID: testUserID, body: body(longest + "é"), setup: store, want: http.StatusBadRequest, check: contains("error.request.parameter.text.too_long.reason", field)},
				{name: "other prefix", userID: testUserID, body: body("https://example.com/me"), setup: store, want: http.StatusBadRequest, check: contains("error.account.social."+network.name+".prefix.reason", field)},
				{name: "prefix alone", userID: testUserID, body: body(network.prefix + " "), setup: store, want: http.StatusBadRequest, check: contains("error.request.parameter.url.only_prefix.reason", field)},
				{name: "invisible after the prefix", userID: testUserID, body: body(network.prefix + `\u200b`), setup: store, want: http.StatusBadRequest, check: contains("error.request.parameter.url.only_prefix.reason", field)},
			})
		})
	}
}
