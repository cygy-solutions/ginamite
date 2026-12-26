package account

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/common"
)

//nolint:paralleltest // changes account.testAccounts
func TestGetInfos(t *testing.T) {
	details := func(v any, err error) func() {
		return func() {
			testAccounts.GetOwnedAccountDetailsFn = func(context.Context, string) (any, error) { return v, err }
		}
	}

	runCases(t, GetInfos, []testCase{
		{name: "storage of the accounts not defined", userID: testUserID, setup: withoutAccounts, want: http.StatusInternalServerError},
		{name: "error", userID: testUserID, setup: details(nil, errBoom), want: http.StatusInternalServerError},
		{name: "no details", userID: testUserID, setup: details(nil, nil), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, setup: details(map[string]string{"username": "john"}, nil), want: http.StatusOK, check: contains("profile", "john")},
	})
}

//nolint:paralleltest // changes account.testAccounts
func TestUpdateInfos(t *testing.T) {
	const body = `{"first_name":"John","last_name":"Doe"}`
	update := func(err error) func() {
		return func() {
			testAccounts.UpdatedAccountInfosFn = func(context.Context, string, string, string) error { return err }
		}
	}

	runCases(t, UpdateInfos, []testCase{
		{name: "storage of the accounts not defined", userID: testUserID, body: body, setup: withoutAccounts, want: http.StatusInternalServerError},
		{name: "missing first name", userID: testUserID, body: `{"last_name":"Doe"}`, setup: update(nil), want: http.StatusBadRequest},
		{name: "missing last name", userID: testUserID, body: `{"first_name":"John"}`, setup: update(nil), want: http.StatusBadRequest},
		{name: "update error", userID: testUserID, body: body, setup: update(errBoom), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, body: body, setup: update(nil), want: http.StatusOK},
	})
}

//nolint:paralleltest // changes account.testAccounts
func TestUpdateInfos_Texts(t *testing.T) {
	var stored string
	store := func() {
		stored = ""
		testAccounts.UpdatedAccountInfosFn = func(_ context.Context, _, firstName, lastName string) error {
			stored = firstName + "|" + lastName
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
	body := func(firstName, lastName string) string {
		return `{"first_name":"` + firstName + `","last_name":"` + lastName + `"}`
	}
	longest := strings.Repeat("é", common.NameMaxLength)

	runCases(t, UpdateInfos, []testCase{
		{name: "spaces around", userID: testUserID, body: body(` John \n`, `\tVan  Doe `), setup: store, want: http.StatusOK, check: storedAs("John|Van  Doe")},
		{name: "longest names, spaces around", userID: testUserID, body: body(" "+longest+" ", " "+longest+" "), setup: store, want: http.StatusOK, check: storedAs(longest + "|" + longest)},
		{name: "blank first name", userID: testUserID, body: body("   ", "Doe"), setup: store, want: http.StatusBadRequest, check: contains("error.account.infos.update.first_name.not_found.reason", `"field":"first_name"`)},
		{name: "invisible last name", userID: testUserID, body: body("John", `\u200b`), setup: store, want: http.StatusBadRequest, check: contains("error.account.infos.update.last_name.not_found.reason", `"field":"last_name"`)},
		{name: "first name too long", userID: testUserID, body: body(longest+"é", "Doe"), setup: store, want: http.StatusBadRequest, check: contains("error.request.parameter.text.too_long.reason", `"field":"first_name"`)},
		{name: "last name too long", userID: testUserID, body: body("John", longest+"é"), setup: store, want: http.StatusBadRequest, check: contains("error.request.parameter.text.too_long.reason", `"field":"last_name"`)},
	})
}

//nolint:paralleltest // changes account.testAccounts
func TestUpdateSettings(t *testing.T) {
	const body = `{"locale":"en","timezone":"Europe/Paris"}`
	update := func(err error) func() {
		return func() {
			testAccounts.UpdatedAccountSettingsFn = func(context.Context, string, string, string) error { return err }
		}
	}

	runCases(t, UpdateSettings, []testCase{
		{name: "storage of the accounts not defined", userID: testUserID, body: body, setup: withoutAccounts, want: http.StatusInternalServerError},
		{name: "missing locale", userID: testUserID, body: `{"timezone":"Europe/Paris"}`, setup: update(nil), want: http.StatusBadRequest},
		{name: "missing timezone", userID: testUserID, body: `{"locale":"en"}`, setup: update(nil), want: http.StatusBadRequest},
		{name: "unsupported locale", userID: testUserID, body: `{"locale":"xx","timezone":"Europe/Paris"}`, setup: update(nil), want: http.StatusBadRequest},
		{name: "unsupported timezone", userID: testUserID, body: `{"locale":"en","timezone":"Mars/Base"}`, setup: update(nil), want: http.StatusBadRequest},
		{name: "update error", userID: testUserID, body: body, setup: update(errBoom), want: http.StatusInternalServerError},
		{name: "success", userID: testUserID, body: body, setup: update(nil), want: http.StatusOK},
	})
}
