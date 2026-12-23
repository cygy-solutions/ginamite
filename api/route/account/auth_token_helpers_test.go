package account

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/broker"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/queue"
)

// deleteStubs defines the functions used by deleteAuthenticationToken.
func deleteStubs(token authentication.Token, getErr, deleteErr error) func() {
	return func() {
		testTokens.detailsFn = func(context.Context, string) (authentication.Token, error) { return token, getErr }
		testTokens.deleteFn = func(context.Context, string) error { return deleteErr }
	}
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestDeleteAuthenticationToken(t *testing.T) {
	token := authentication.Token{UserID: testUserID, PrivateKey: "token-key", ExpirationDate: time.Now().Add(time.Hour)}

	t.Run("without key", func(t *testing.T) {
		runCases(t, DeleteAuthToken, []testCase{
			{name: "storage not defined", userID: testUserID, id: "t1", setup: withoutTokens, want: http.StatusInternalServerError},
			{name: "token not found", userID: testUserID, id: "t1", setup: deleteStubs(token, commonErrors.ErrNotFound, nil), want: http.StatusNotFound},
			{name: "lookup error", userID: testUserID, id: "t1", setup: deleteStubs(token, errBoom, nil), want: http.StatusInternalServerError},
			{name: "deletion error", userID: testUserID, id: "t1", setup: deleteStubs(token, nil, errBoom), want: http.StatusInternalServerError},
		})
	})

	t.Run("with key", func(t *testing.T) {
		runCases(t, DeleteAuthTokenWithKey, []testCase{
			{name: "token not found", id: "t1", key: "token-key", setup: deleteStubs(token, commonErrors.ErrNotFound, nil), want: http.StatusBadRequest},
			{name: "storage not defined", id: "t1", key: "token-key", setup: withoutTokens, want: http.StatusInternalServerError},
		})
	})
}

// TestDeleteToken_Told checks that the other servers are told of the session ended, even when its deletion fails.
//
//nolint:paralleltest // changes account.testTokens and account.testQueue
func TestDeleteToken_Told(t *testing.T) {
	token := authentication.Token{UserID: testUserID, PrivateKey: "token-key", ExpirationDate: time.Now().Add(time.Hour)}

	var messages *broker.Memory
	install := func(deleteErr error) func() {
		return all(deleteStubs(token, nil, deleteErr), func() {
			messages = broker.NewMemory()
			testQueue = queue.New(messages)
		})
	}
	told := func(want bool) func(*testing.T, string) {
		return func(t *testing.T, _ string) {
			t.Helper()

			got := slices.ContainsFunc(messages.Sent(), func(sent broker.Sent) bool {
				return sent.Topic == queue.TopicCache && strings.Contains(sent.Message, testTokenID)
			})
			if got != want {
				t.Errorf("revocation sent = %v, want %v", got, want)
			}
		}
	}

	runCases(t, DeleteAuthToken, []testCase{
		{name: "deletion", userID: testUserID, id: testTokenID, setup: install(nil), want: http.StatusOK, check: told(true)},
		{name: "deletion error", userID: testUserID, id: testTokenID, setup: install(errBoom), want: http.StatusInternalServerError, check: told(true)},
		{name: "token of another user", userID: "someone-else", id: testTokenID, setup: install(nil), want: http.StatusNotFound, check: told(false)},
	})
	runCases(t, DeleteAuthTokenWithKey, []testCase{
		{name: "deletion error with key", id: testTokenID, key: "token-key", setup: install(errBoom), want: http.StatusInternalServerError, check: told(true)},
		{name: "wrong key", id: testTokenID, key: "other", setup: install(nil), want: http.StatusBadRequest, check: told(false)},
	})
	runCases(t, Logout, []testCase{
		{name: "logout", userID: testUserID, setup: install(nil), want: http.StatusNoContent, check: told(true)},
		{name: "logout with a deletion error", userID: testUserID, setup: install(errBoom), want: http.StatusInternalServerError, check: told(true)},
	})
}

//nolint:paralleltest // changes account.testTokens
func TestCreateAuthenticationToken(t *testing.T) {
	device := authentication.Device{Type: "mobile", Name: "iPhone"}
	tests := []struct {
		name         string
		setup        func()
		afterAccount bool
		sendResponse bool
		wantErr      bool
		wantStatus   int
		isStillValid func() (bool, error)
	}{
		{"storage not defined", withoutTokens, false, true, true, http.StatusBadRequest, nil},
		{"save error", all(loginStubs, func() {
			testTokens.saveFn = func(context.Context, authentication.Details) (string, bool, error) { return "", false, errBoom }
		}), false, true, true, http.StatusBadRequest, nil},
		{"sign error", all(loginStubs, func() {
			testHooks.BuildTokenFromID = nil
		}), false, true, true, http.StatusBadRequest, nil},
		{"sign error and deletion error", all(loginStubs, func() {
			testHooks.BuildTokenFromID = nil
			testTokens.deleteFn = func(context.Context, string) error { return errBoom }
		}), false, true, true, http.StatusBadRequest, nil},
		{"success", loginStubs, false, true, false, http.StatusCreated, nil},
		{"success with known IP address", all(loginStubs, func() {
			testTokens.saveFn = func(context.Context, authentication.Details) (string, bool, error) { return testTokenID, true, nil }
		}), false, true, false, http.StatusCreated, nil},
		{"success after validating the account", loginStubs, true, true, false, http.StatusOK, nil},
		{"success in test environment", all(loginStubs, inTestEnvironment), false, true, false, http.StatusCreated, nil},
		{"success without response", loginStubs, false, false, false, http.StatusOK, nil},
		{"valid once the token is saved", loginStubs, false, true, false, http.StatusCreated, func() (bool, error) { return true, nil }},
		{"not valid once the token is saved", loginStubs, false, true, true, http.StatusBadRequest, func() (bool, error) { return false, nil }},
		{"validity unknown", loginStubs, false, true, true, http.StatusBadRequest, func() (bool, error) { return false, errBoom }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			tt.setup()

			c, recorder := newContext(nil)
			token, err := createAuthenticationToken(c, testUser, "127.0.0.1", "web", device, authentication.MethodPassword, tt.sendResponse, tt.afterAccount, tt.isStillValid)
			c.Writer.WriteHeaderNow()

			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error: %v", err, tt.wantErr)
			}
			if !tt.wantErr && token == "" {
				t.Error("token is empty, want a signed token")
			}
			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
		})
	}
}
