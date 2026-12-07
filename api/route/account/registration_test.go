package account

import (
	"net/http"
	"testing"

	"github.com/cygy-solutions/ginamite/common/authentication"
)

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestRegisterWithPassword(t *testing.T) {
	runCases(t, RegisterWithPassword, []testCase{
		{name: "invalid request", body: `{}`, setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "success", body: registrationBody(), setup: registerStubs{}.install, want: http.StatusCreated},
	})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestRegisterWithFacebook(t *testing.T) {
	runCases(t, RegisterWithFacebook, []testCase{
		{name: "invalid request", body: `{}`, setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "success", body: registrationBody(), setup: func() {
			registerStubs{}.install()
			withValidator(fakeValidator{source: authentication.MethodFacebook, ok: true})()
		}, want: http.StatusCreated},
	})
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestRegisterWithGoogle(t *testing.T) {
	runCases(t, RegisterWithGoogle, []testCase{
		{name: "invalid request", body: `{}`, setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "success", body: registrationBody(), setup: func() {
			registerStubs{}.install()
			withValidator(fakeValidator{source: authentication.MethodGoogle, ok: true})()
		}, want: http.StatusCreated},
	})
}

//nolint:paralleltest // changes account.testTokens, through account.loginStubs
func TestValidateRegistration(t *testing.T) {
	runCases(t, ValidateRegistration, []testCase{
		{name: "missing parameters", setup: registrationValidationStubs{}.install, want: http.StatusBadRequest},
		{
			name: "success", id: "u", key: "registration-key", setup: all(registrationValidationStubs{}.install, loginStubs), want: http.StatusOK,
			check: audited("registration-key", "account.registration.validate", "user/u", nil),
		},
	})
}

//nolint:paralleltest // changes account.testAccounts, through account.registrationValidationStubs.install
func TestCancelRegistration(t *testing.T) {
	runCases(t, CancelRegistration, []testCase{
		{name: "missing parameters", setup: registrationValidationStubs{}.install, want: http.StatusBadRequest},
		{
			name: "success", id: "u", key: "registration-key", setup: registrationValidationStubs{}.install, want: http.StatusOK,
			check: audited("registration-key", "account.registration.cancel", "user/u", nil),
		},
	})
}
