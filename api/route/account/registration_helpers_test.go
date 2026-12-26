package account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	ctxAuthToken "github.com/cygy-solutions/ginamite/api/context/authtoken"
	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common"
	"github.com/cygy-solutions/ginamite/common/authentication"

	"github.com/gin-gonic/gin"
)

// registrationBody returns a valid registration body, the fields being overridden by the replacements.
func registrationBody(replacements ...string) string {
	body := `{"username":"Cyril","email_address":"john@example.com","password":"Abcdefghij1","token":"third-party-token",` +
		`"source":"web","device":{"type":"mobile","name":"iPhone"},"locale":"en","terms_version":"v1"}`
	for i := 0; i < len(replacements); i += 2 {
		body = strings.Replace(body, replacements[i], replacements[i+1], 1)
	}

	return body
}

// registerStubs configures the functions used by register.
type registerStubs struct {
	usernameExists, emailExists, socialExists bool
	usernameErr, emailErr, socialErr          error
	registerErr, identifierErr                error
	missing                                   string // name of the function to leave undefined.
}

func (r registerStubs) install() {
	testAccounts.DoesAccountWithUsernameExistFn = func(context.Context, string) (bool, error) { return r.usernameExists, r.usernameErr }
	testAccounts.DoesAccountWithEmailAddressExistFn = func(context.Context, string) (bool, error) { return r.emailExists, r.emailErr }
	testAccounts.DoesUserWithFacebookUserIDExistFn = func(context.Context, string) (bool, error) { return r.socialExists, r.socialErr }
	testAccounts.DoesUserWithGoogleUserIDExistFn = func(context.Context, string) (bool, error) { return r.socialExists, r.socialErr }
	testAccounts.GetUserDetailsByIdentifierFn = func(context.Context, string) (authentication.User, error) { return testUser, r.identifierErr }
	testAccounts.RegisterByEmailAddressFn = func(context.Context, string, string, string, string, string, string, string, string, string, authentication.Device) error {
		return r.registerErr
	}
	testAccounts.RegisterByThirdPartyTokenFn = func(context.Context, string, validator.TokenInfos, string, string, string, string, string, string, string, authentication.Device) error {
		return r.registerErr
	}

	switch r.missing {
	case "Accounts":
		withoutAccounts()
	}
}

// authenticates verifies the body holds an auth token that authenticates a request.
func authenticates(t *testing.T, body string) {
	t.Helper()

	var content struct {
		AuthToken string `json:"auth_token"`
	}
	if err := json.Unmarshal([]byte(body), &content); err != nil || content.AuthToken == "" {
		t.Fatalf("body %q must contain an auth token (error: %v)", body, err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+content.AuthToken)
	recorder := apitest.Serve(newRouter(func(c *gin.Context) {
		if ctxAuthToken.GetID(c) != testTokenID {
			c.Status(http.StatusUnauthorized)
			return
		}
		c.Status(http.StatusOK)
	}), req)
	if recorder.Code != http.StatusOK {
		t.Errorf("the auth token does not authenticate: status = %d", recorder.Code)
	}
}

// lacksAuthToken verifies the body holds no auth token.
func lacksAuthToken(t *testing.T, body string) {
	t.Helper()

	if strings.Contains(body, "auth_token") {
		t.Errorf("body %q must not contain an auth token", body)
	}
}

//nolint:paralleltest // changes account.testConfig
func TestRegister_Password(t *testing.T) {
	handler := func(c *gin.Context) { register(c, authentication.MethodPassword) }
	body := registrationBody()
	notConfirmed := func() { testConfig.Account.EmailAddressMustBeConfirmed = false }

	missing := func(name string) testCase {
		return testCase{name: name + " not defined", body: body, setup: registerStubs{missing: name}.install, want: http.StatusInternalServerError}
	}

	var storedUsername, storedEmailAddress string
	store := func() {
		registerStubs{}.install()
		storedUsername, storedEmailAddress = "", ""
		testAccounts.RegisterByEmailAddressFn = func(_ context.Context, username, _, emailAddress, _, _, _, _, _, _ string, _ authentication.Device) error {
			storedUsername, storedEmailAddress = username, emailAddress
			return nil
		}
	}
	storedTrimmed := func(t *testing.T, _ string) {
		t.Helper()
		if storedUsername != "Cyril" || storedEmailAddress != "john@example.com" {
			t.Errorf("stored = %q, %q, want them trimmed", storedUsername, storedEmailAddress)
		}
	}

	runCases(t, handler, []testCase{
		missing("Accounts"),
		{
			name: "padded username and email address", body: registrationBody(`"Cyril"`, `" Cyril "`, `"john@example.com"`, `" john@example.com "`), setup: store,
			want: http.StatusCreated, check: storedTrimmed,
		},
		{
			name: "spaces-only username", body: registrationBody(`"Cyril"`, `"   "`), setup: registerStubs{}.install,
			want: http.StatusBadRequest, check: contains("error.username.not_found.reason"),
		},
		{
			name: "spaces-only email address", body: registrationBody(`"john@example.com"`, `"   "`), setup: registerStubs{}.install,
			want: http.StatusBadRequest, check: contains("error.registration.email.not_found.reason"),
		},
		{name: "invalid username", body: registrationBody("Cyril", "ab"), setup: registerStubs{}.install, want: http.StatusBadRequest},
		{
			name: "own email address as username", body: registrationBody(`"Cyril"`, `" john@example.com "`), setup: registerStubs{}.install,
			want: http.StatusBadRequest, check: contains("error.username.email_address.reason", `"field":"username"`),
		},
		{
			name: "spam username with invalid characters", body: registrationBody("Cyril", "https://tinyurl.com/"), setup: all(registerStubs{}.install, forbid("tinyurl")),
			want: http.StatusPreconditionFailed, check: contains("error.registration.account.already_exists.reason"),
		},
		{name: "invalid email address", body: registrationBody("john@example.com", "john"), setup: registerStubs{}.install, want: http.StatusBadRequest},
		{
			name: "email address without a domain", body: registrationBody("john@example.com", "john@"), setup: registerStubs{}.install,
			want: http.StatusBadRequest, check: contains("error.registration.email.invalid.reason", `"field":"email_address"`),
		},
		{
			name: "email address too long", body: registrationBody("john@example.com", strings.Repeat("a", common.EmailAddressMaxLength)+"@example.com"), setup: registerStubs{}.install,
			want: http.StatusBadRequest, check: contains("error.request.parameter.text.too_long.reason", `"field":"email_address"`),
		},
		{name: "invalid password", body: registrationBody("Abcdefghij1", "weak"), setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "missing source", body: registrationBody(`"source":"web",`, ""), setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "missing device", body: registrationBody(`"device":{"type":"mobile","name":"iPhone"},`, ""), setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "missing terms version", body: registrationBody(`,"terms_version":"v1"`, ""), setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "wrong terms version", body: registrationBody(`"v1"`, `"v0"`), setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "missing locale", body: registrationBody(`"locale":"en",`, ""), setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "unsupported locale", body: registrationBody(`"locale":"en"`, `"locale":"xx"`), setup: registerStubs{}.install, want: http.StatusBadRequest},
		{name: "username taken", body: body, setup: registerStubs{usernameExists: true}.install, want: http.StatusPreconditionFailed},
		{name: "username lookup error", body: body, setup: registerStubs{usernameErr: errBoom}.install, want: http.StatusPreconditionFailed},
		{name: "email address taken", body: body, setup: registerStubs{emailExists: true}.install, want: http.StatusPreconditionFailed},
		{name: "email address lookup error", body: body, setup: registerStubs{emailErr: errBoom}.install, want: http.StatusPreconditionFailed},
		{name: "registration error", body: body, setup: registerStubs{registerErr: errBoom}.install, want: http.StatusInternalServerError},
		{name: "user lookup error", body: body, setup: registerStubs{identifierErr: errBoom}.install, want: http.StatusInternalServerError},
		{name: "success", body: body, setup: registerStubs{}.install, want: http.StatusCreated, check: contains("status")},
		{name: "no login when the confirmation is required", body: body, setup: all(registerStubs{}.install, loginStubs), want: http.StatusCreated, check: lacksAuthToken},
		{
			name: "success in test environment", body: body, setup: all(registerStubs{}.install, inTestEnvironment),
			want: http.StatusCreated, check: contains(`"key"`, `"id"`),
		},
		{
			name: "success with automatic login", body: body, setup: all(registerStubs{}.install, notConfirmed, loginStubs),
			want: http.StatusCreated, check: contains("auth_token"),
		},
	})
}

//nolint:paralleltest // changes account.testConfig
func TestRegister_ThirdParty(t *testing.T) {
	infos := validator.TokenInfos{UserID: "social-id", Email: "john@example.com"}

	for _, method := range []string{authentication.MethodFacebook, authentication.MethodGoogle} {
		handler := func(c *gin.Context) { register(c, method) }
		valid := withValidator(fakeValidator{source: method, infos: infos, ok: true})
		body := registrationBody()

		t.Run(method, func(t *testing.T) {
			runCases(t, handler, []testCase{
				{name: "missing token", body: registrationBody(`"token":"third-party-token",`, ""), setup: registerStubs{}.install, want: http.StatusBadRequest},
				{
					name: "own email address as username", body: registrationBody(`"Cyril"`, `" john@example.com "`), setup: all(registerStubs{}.install, valid),
					want: http.StatusBadRequest, check: contains("error.username.email_address.reason", `"field":"username"`),
				},
				{name: "invalid third-party token", body: body, setup: all(registerStubs{}.install, withValidator(fakeValidator{source: method})), want: http.StatusPreconditionFailed},
				{name: "email address taken", body: body, setup: all(registerStubs{emailExists: true}.install, valid), want: http.StatusPreconditionFailed},
				{name: "registration error", body: body, setup: all(registerStubs{registerErr: errBoom}.install, valid), want: http.StatusInternalServerError},
				{name: "user lookup error", body: body, setup: all(registerStubs{identifierErr: errBoom}.install, valid), want: http.StatusInternalServerError},
				{name: "success", body: body, setup: all(registerStubs{}.install, valid), want: http.StatusCreated, check: contains("status")},
				{name: "success with automatic login", body: body, setup: all(registerStubs{}.install, valid, func() {
					testConfig.Account.EmailAddressMustBeConfirmed = false
				}, loginStubs), want: http.StatusCreated, check: contains("auth_token")},
				{name: "login when the confirmation is required", body: body, setup: all(registerStubs{}.install, valid, loginStubs), want: http.StatusCreated, check: authenticates},
				{
					name: "social account already registered", body: body, setup: all(registerStubs{socialExists: true}.install, valid),
					want: http.StatusPreconditionFailed, check: contains("error.registration.account.already_exists.reason"),
				},
				{
					name: "social account lookup error", body: body, setup: all(registerStubs{socialErr: errBoom}.install, valid),
					want: http.StatusInternalServerError,
				},
			})
		})
	}
}

//nolint:paralleltest // changes account.testConfig, through account.setup
func TestRegister_WrongMethod(t *testing.T) {
	setup(t)
	registerStubs{}.install()

	c, recorder := newContext(nil)
	register(c, "unknown")
	c.Writer.WriteHeaderNow()

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}

// unknownAddress is the address of a link whose storage does not know where it was sent.
const unknownAddress = "unknown"

// applied returns a check verifying the registrations validated or cancelled, and that no line of the audit log was
// written if there is none.
func applied(want ...string) func(*testing.T, string) {
	return func(t *testing.T, _ string) {
		t.Helper()

		if !slices.Equal(registrationsApplied, want) {
			t.Errorf("registrations = %v, want %v", registrationsApplied, want)
		}
		if len(want) == 0 && len(testAudit.lines) != 0 {
			t.Errorf("lines = %+v, want none", testAudit.lines)
		}
	}
}

// registrationValidationStubs configures the functions used by validateOrCancelRegistration.
type registrationValidationStubs struct {
	userErr, detailsErr, validateErr, cancelErr error
	missing                                     string // name of the function to leave undefined.
	sentTo                                      string // the address the link was sent to, the one of the user if empty.
}

// registrationsApplied are the registrations validated or cancelled, as "action address key", since the last
// registrationValidationStubs.install.
var registrationsApplied []string

func (r registrationValidationStubs) install() {
	testAccounts.GetUserDetailsByIDFn = func(context.Context, string) (authentication.User, error) { return testUser, r.userErr }
	switch r.sentTo {
	case "":
		r.sentTo = testUser.EmailAddress
	case unknownAddress:
		r.sentTo = ""
	}
	testAccounts.GetRegistrationDetailsFn = func(context.Context, string) (*authentication.Details, error) {
		return &authentication.Details{EmailAddress: r.sentTo, Source: "web", Method: authentication.MethodPassword, Device: authentication.Device{Type: "mobile", Name: "iPhone"}}, r.detailsErr
	}
	registrationsApplied = nil
	testAccounts.ValidateUserRegistrationFn = func(_ context.Context, _, emailAddress, key string) error {
		registrationsApplied = append(registrationsApplied, "validate "+emailAddress+" "+key)
		return r.validateErr
	}
	testAccounts.CancelUserRegistrationFn = func(_ context.Context, _, emailAddress, key string) error {
		registrationsApplied = append(registrationsApplied, "cancel "+emailAddress+" "+key)
		return r.cancelErr
	}

	switch r.missing {
	case "Accounts":
		withoutAccounts()
	}
}

//nolint:paralleltest // changes account.testConfig, through account.runCases
func TestValidateOrCancelRegistration_Validate(t *testing.T) {
	runCases(t, ValidateRegistration, []testCase{
		{name: "storage of the accounts not defined", id: "u", key: "k", setup: registrationValidationStubs{missing: "Accounts"}.install, want: http.StatusBadRequest},
		{name: "missing key", id: "u", setup: registrationValidationStubs{}.install, want: http.StatusBadRequest},
		{name: "user error", id: "u", key: "k", setup: registrationValidationStubs{userErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "details error", id: "u", key: "k", setup: registrationValidationStubs{detailsErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "validation error", id: "u", key: "k", setup: registrationValidationStubs{validateErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "token creation failure", id: "u", key: "k", setup: all(registrationValidationStubs{}.install, withoutTokens), want: http.StatusBadRequest},
		{name: "success", id: "u", key: "k", setup: all(registrationValidationStubs{}.install, loginStubs), want: http.StatusOK, check: contains("auth_token")},
		{name: "address of the link", id: "u", key: "k", setup: all(registrationValidationStubs{}.install, loginStubs), want: http.StatusOK, check: applied("validate john@example.com k")},
		{name: "link sent to another address", id: "u", key: "k", setup: all(registrationValidationStubs{sentTo: "former@example.com"}.install, loginStubs), want: http.StatusBadRequest, check: applied()},
		{name: "link sent to an unknown address", id: "u", key: "k", setup: all(registrationValidationStubs{sentTo: unknownAddress}.install, loginStubs), want: http.StatusBadRequest, check: applied()},
	})
}

//nolint:paralleltest // changes account.testAccounts, through account.registrationValidationStubs.install
func TestValidateOrCancelRegistration_Cancel(t *testing.T) {
	runCases(t, CancelRegistration, []testCase{
		{name: "missing key", id: "u", setup: registrationValidationStubs{}.install, want: http.StatusBadRequest},
		{name: "user error", id: "u", key: "k", setup: registrationValidationStubs{userErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "cancellation error", id: "u", key: "k", setup: registrationValidationStubs{cancelErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "details error", id: "u", key: "k", setup: registrationValidationStubs{detailsErr: errBoom}.install, want: http.StatusBadRequest},
		{name: "success", id: "u", key: "k", setup: registrationValidationStubs{}.install, want: http.StatusOK, check: applied("cancel john@example.com k")},
		{name: "link sent to another address", id: "u", key: "k", setup: registrationValidationStubs{sentTo: "former@example.com"}.install, want: http.StatusBadRequest, check: applied()},
		{name: "link sent to an unknown address", id: "u", key: "k", setup: registrationValidationStubs{sentTo: unknownAddress}.install, want: http.StatusBadRequest, check: applied()},
	})
}
