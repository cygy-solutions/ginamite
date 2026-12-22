package account

import (
	"context"
	"testing"
)

//nolint:paralleltest // changes account.testStorage
func TestStartProcessValidateNewEmailAddress(t *testing.T) {
	setup(t)
	c, _ := newContext(nil)

	withoutProcesses()
	if _, _, err := startProcessValidateNewEmailAddress(c, testUserID, "john@example.com", "john", "en"); err == nil {
		t.Error("error = nil, want an error when the storage of the processes is not defined")
	}

	testStorage.Processes = testProcesses
	testProcesses.CreateNewVerifyEmailAddressProcessFn = func(context.Context, string, string) (string, string, error) { return "", "", errBoom }
	if _, _, err := startProcessValidateNewEmailAddress(c, testUserID, "john@example.com", "john", "en"); err == nil {
		t.Error("error = nil, want the error of the process creation")
	}

	testProcesses.CreateNewVerifyEmailAddressProcessFn = func(_ context.Context, userID, emailAddress string) (string, string, error) {
		if userID != testUserID || emailAddress != "john@example.com" {
			t.Errorf("process of %q for %q, want the address the link is sent to", userID, emailAddress)
		}

		return "id", "key", nil
	}
	id, key, err := startProcessValidateNewEmailAddress(c, testUserID, "john@example.com", "john", "en")
	if err != nil || id != "id" || key != "key" {
		t.Errorf("startProcessValidateNewEmailAddress() = %q, %q, %v, want id, key, nil", id, key, err)
	}
}
