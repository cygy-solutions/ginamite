package account

import (
	"context"
	"net/http"
	"testing"

	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/api/functions"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"

	"github.com/gin-gonic/gin"
)

//nolint:paralleltest // changes account.testAccounts
func TestLoginWithThirdParty(t *testing.T) {
	const body = `{"token":"third-party-token",` + loginDevice + `}`
	infos := validator.TokenInfos{UserID: "social-id", Email: "john@example.com"}

	for _, method := range []string{authentication.MethodFacebook, authentication.MethodGoogle} {
		valid := withValidator(fakeValidator{source: method, infos: infos, ok: true})
		bySocialID := func(user authentication.User, err error) func() {
			return func() {
				fn := func(context.Context, string) (authentication.User, error) { return user, err }
				if method == authentication.MethodFacebook {
					testAccounts.GetUserDetailsByFacebookUserIDFn = fn
				} else {
					testAccounts.GetUserDetailsByGoogleUserIDFn = fn
				}
			}
		}
		byIdentifier := func(user authentication.User, err error) func() {
			return func() {
				testAccounts.GetUserDetailsByIdentifierFn = func(context.Context, string) (authentication.User, error) { return user, err }
			}
		}
		save := func(err error) func() {
			return func() {
				fn := func(context.Context, string, validator.TokenInfos) error { return err }
				if method == authentication.MethodFacebook {
					testAccounts.SaveFacebookUserTokenDetailsToUserFn = fn
				} else {
					testAccounts.SaveGoogleUserTokenDetailsToUserFn = fn
				}
			}
		}
		notFound := commonErrors.ErrNotFound
		handler := func(c *gin.Context) { loginWithThirdParty(c, newTokenValidator(c, method)) }

		// The accounts confirmed by the login, and the tokens of the third party saved.
		var confirmed, saved []string
		confirm := func(err error) func() {
			return func() {
				testAccounts.ConfirmUserFn = func(_ context.Context, userID string) error {
					confirmed = append(confirmed, userID)
					return err
				}
			}
		}
		trackSave := func() {
			confirmed, saved = nil, nil
			fn := func(_ context.Context, userID string, _ validator.TokenInfos) error {
				saved = append(saved, userID)
				return nil
			}
			testAccounts.SaveFacebookUserTokenDetailsToUserFn, testAccounts.SaveGoogleUserTokenDetailsToUserFn = fn, fn
		}
		otherAddress := withValidator(fakeValidator{source: method, infos: validator.TokenInfos{UserID: "social-id", Email: "other@example.com"}, ok: true})
		noConfirmationRequired := func() { testConfig.Account.EmailAddressMustBeConfirmed = false }
		refused := func(t *testing.T, body string) {
			t.Helper()
			contains("error.login.email_address_not_confirmed.reason")(t, body)
			if len(confirmed) != 0 || len(saved) != 0 {
				t.Errorf("confirmed = %v, saved = %v, want the account untouched", confirmed, saved)
			}
		}
		byEmail := func(user authentication.User) func() {
			return all(bySocialID(authentication.User{}, notFound), byIdentifier(user, nil))
		}
		// onMongoDB looks the users up with the accounts of MongoDB, by the ID of the third party then by the email
		// address, on a database whose users are all the document, or which has no user if it is nil.
		onMongoDB := func(document bson.M) func() {
			return func() {
				db := mock.NewDatabase("app")
				if document != nil {
					db.Coll(model.UserCollection).One = mock.Result{Value: document}
				}
				accounts := functions.NewAccounts(func() store.Database { return db }, nil, nil, nil)
				testAccounts.GetUserDetailsByFacebookUserIDFn = accounts.GetUserDetailsByFacebookUserID
				testAccounts.GetUserDetailsByGoogleUserIDFn = accounts.GetUserDetailsByGoogleUserID
				testAccounts.GetUserDetailsByIdentifierFn = accounts.GetUserDetailsByIdentifier
			}
		}
		knownID := bson.NewObjectID()
		knownUser := bson.M{"_id": knownID, "username": "john", "privateInfos": bson.M{"email": "john@example.com", "isEmailValid": true}}
		untouched := func(t *testing.T, _ string) {
			t.Helper()
			if len(confirmed) != 0 || len(saved) != 0 {
				t.Errorf("confirmed = %v, saved = %v, want the accounts untouched", confirmed, saved)
			}
		}

		t.Run(method, func(t *testing.T) {
			if method == authentication.MethodGoogle {
				runCases(t, handler, []testCase{
					{name: "an account not confirmed is confirmed by the same email address", body: body, setup: all(valid, byEmail(unconfirmedUser), trackSave, confirm(nil), loginStubs), want: http.StatusCreated, check: func(t *testing.T, body string) {
						t.Helper()
						contains("auth_token")(t, body)
						if len(confirmed) != 1 || confirmed[0] != testUserID || len(saved) != 1 {
							t.Errorf("confirmed = %v, saved = %v, want the account confirmed once", confirmed, saved)
						}
					}},
					{name: "an account not confirmed linked to Google is confirmed too", body: body, setup: all(valid, bySocialID(unconfirmedUser, nil), save(nil), confirm(nil), loginStubs), want: http.StatusCreated},
					{name: "an account not confirmed is not confirmed by another email address", body: body, setup: all(otherAddress, bySocialID(unconfirmedUser, nil), trackSave, confirm(nil), loginStubs), want: http.StatusForbidden, check: refused},
					{name: "confirmation failure", body: body, setup: all(valid, byEmail(unconfirmedUser), save(nil), confirm(errBoom), loginStubs), want: http.StatusBadRequest},
					{name: "MongoDB: an account not confirmed is confirmed by the same email address", body: body, setup: all(valid, onMongoDB(nil), byIdentifier(unconfirmedUser, nil), trackSave, confirm(nil), loginStubs), want: http.StatusCreated, check: func(t *testing.T, _ string) {
						t.Helper()
						if len(confirmed) != 1 || confirmed[0] != testUserID || len(saved) != 1 || saved[0] != testUserID {
							t.Errorf("confirmed = %v, saved = %v, want the account linked and confirmed once", confirmed, saved)
						}
					}},
				})
			} else {
				runCases(t, handler, []testCase{
					{name: "an account not confirmed is refused with the confirmation error", body: body, setup: all(valid, byEmail(unconfirmedUser), trackSave, confirm(nil), loginStubs), want: http.StatusForbidden, check: refused},
					{name: "MongoDB: an account not confirmed is refused with the confirmation error", body: body, setup: all(valid, onMongoDB(nil), byIdentifier(unconfirmedUser, nil), trackSave, confirm(nil), loginStubs), want: http.StatusForbidden, check: refused},
				})
			}

			// The lookups of MongoDB: an unknown ID of the third party is not a saved user (#81).
			runCases(t, handler, []testCase{
				{name: "MongoDB: an unknown account is not found", body: body, setup: all(valid, onMongoDB(nil), trackSave, confirm(nil), loginStubs), want: http.StatusNotFound, check: untouched},
				{name: "MongoDB: a known user logs in", body: body, setup: all(valid, onMongoDB(knownUser), trackSave, confirm(nil), loginStubs), want: http.StatusCreated, check: func(t *testing.T, body string) {
					t.Helper()
					contains("auth_token")(t, body)
					if len(saved) != 1 || saved[0] != knownID.Hex() || len(confirmed) != 0 {
						t.Errorf("confirmed = %v, saved = %v, want the token of the third party saved to %s", confirmed, saved, knownID.Hex())
					}
				}},
			})

			runCases(t, handler, []testCase{
				{name: "an account not confirmed logs in when the confirmation is not required", body: body, setup: all(valid, byEmail(unconfirmedUser), trackSave, confirm(nil), loginStubs, noConfirmationRequired), want: http.StatusCreated, check: func(t *testing.T, _ string) {
					t.Helper()
					if len(confirmed) != 0 {
						t.Errorf("confirmed = %v, want none", confirmed)
					}
				}},
			})

			runCases(t, handler, []testCase{
				{name: "missing token", body: `{` + loginDevice + `}`, setup: valid, want: http.StatusBadRequest},
				{name: "missing source", body: `{"token":"x","device":{"type":"mobile","name":"iPhone"}}`, setup: valid, want: http.StatusBadRequest},
				{name: "missing device", body: `{"token":"x","source":"web"}`, setup: valid, want: http.StatusBadRequest},
				{name: "invalid third-party token", body: body, setup: withValidator(fakeValidator{source: method}), want: http.StatusBadRequest},
				{name: "storage of the accounts not defined", body: body, setup: all(valid, withoutAccounts), want: http.StatusBadRequest},
				{name: "lookup error", body: body, setup: all(valid, bySocialID(authentication.User{}, errBoom)), want: http.StatusBadRequest},
				{name: "identifier error", body: body, setup: all(valid, bySocialID(authentication.User{}, notFound), byIdentifier(authentication.User{}, errBoom)), want: http.StatusBadRequest},
				{name: "unknown user", body: body, setup: all(valid, bySocialID(authentication.User{}, notFound), byIdentifier(authentication.User{}, notFound)), want: http.StatusNotFound},
				{name: "save error", body: body, setup: all(valid, bySocialID(testUser, nil), save(errBoom)), want: http.StatusBadRequest},
				{name: "token creation failure", body: body, setup: all(valid, bySocialID(testUser, nil), save(nil), withoutTokens), want: http.StatusBadRequest},
				{name: "success with the social network ID", body: body, setup: all(valid, bySocialID(testUser, nil), save(nil), loginStubs), want: http.StatusCreated, check: contains("auth_token")},
				{name: "success with the email address", body: body, setup: all(valid, bySocialID(authentication.User{}, notFound), byIdentifier(testUser, nil), save(nil), loginStubs), want: http.StatusCreated},
			})
		})
	}
}

//nolint:paralleltest // changes account.testStorage, through account.withValidator
func TestLoginWithFacebookAndGoogle(t *testing.T) {
	for name, handler := range map[string]gin.HandlerFunc{"facebook": LoginWithFacebook, "google": LoginWithGoogle} {
		t.Run(name, func(t *testing.T) {
			runCases(t, handler, []testCase{
				{name: "missing token", body: `{}`, want: http.StatusBadRequest},
				{name: "invalid third-party token", body: `{"token":"x",` + loginDevice + `}`, setup: withValidator(fakeValidator{}), want: http.StatusBadRequest},
			})
		})
	}
}

//nolint:paralleltest // changes account.testConfig, through account.setup
func TestCanNotLoginError(t *testing.T) {
	setup(t)

	c, recorder := newContext(nil)
	canNotLoginError(c, errBoom)
	c.Writer.WriteHeaderNow()

	if recorder.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if len(c.Errors) != 1 {
		t.Errorf("errors = %v, want the reported error", c.Errors)
	}
}
