//go:build integration

package mongodb

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/api"
	"github.com/cygy-solutions/ginamite/api/e2e"
	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/broker"
	"github.com/cygy-solutions/ginamite/common/config"
	authErrors "github.com/cygy-solutions/ginamite/common/errors/auth"
	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/common/response"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// thirdPartyValidator accepts the tokens "user ID|email address" as the ones of the third party of the method.
type thirdPartyValidator string

func (v thirdPartyValidator) SourceName() string { return string(v) }

func (v thirdPartyValidator) VerifyTokenAndExtractInfos(token string) (validator.TokenInfos, bool) {
	userID, emailAddress, ok := strings.Cut(token, "|")

	return validator.TokenInfos{Token: token, UserID: userID, Email: emailAddress, FirstName: "Third", LastName: "Party"}, ok
}

// thirdPartyAPI is an API whose accounts log in with a password, with Google or with Facebook.
type thirdPartyAPI struct {
	*undeliverableAPI
}

// startThirdPartyAPI starts the API, with the setting account.email_address_must_be_confirmed, until the end of the
// test.
func startThirdPartyAPI(t *testing.T, mustBeConfirmed bool) *thirdPartyAPI {
	t.Helper()

	var server *api.Server
	a := &thirdPartyAPI{startUndeliverableAPI(t, "", func(s *api.Server) {
		server = s
		s.Config.APIFeatures = append(s.Config.APIFeatures, api.FeatureRegistration, api.FeatureGoogle, api.FeatureFacebook)
		s.Config.Google.ClientID, s.Config.Facebook.AppID, s.Config.Facebook.AppSecret = "test", "test", "test"
		s.Config.APIRateLimiter.Limits = config.RateLimitsConfiguration{}
		s.Config.Account.EmailAddressMustBeConfirmed = mustBeConfirmed
		s.Account.NewTokenValidator = func(_ *gin.Context, method string) validator.TokenValidator {
			return thirdPartyValidator(method)
		}
	})}
	// The API handles the revocations it sends to the other servers.
	a.broker.Start(server.CreateConsumers())

	return a
}

// addAccount saves an account with a password, a registration code and data of its own.
func (a *thirdPartyAPI) addAccount(t *testing.T, name, emailAddress string, confirmed bool) (id string) {
	t.Helper()

	password, err := authentication.EncryptPassword(undeliverablePassword)
	if err != nil {
		t.Fatal(err)
	}
	user := model.NewUser()
	user.Username, user.Slug = name, name
	user.PrivateInfos.Email, user.PrivateInfos.FirstName, user.PrivateInfos.LastName = emailAddress, "John", "Doe"
	user.PublicInfos.Description = map[string]string{"en": "description"}
	user.IdentificationMethods.Password = password
	user.RegistrationInfos.Code = "code"
	user.Settings.Locale = "en"
	user.VersionOfTermsAccepted = config.NewConfiguration().Terms.Version
	user.Verified = confirmed
	if id, err = user.Save(t.Context(), a.plugin.database()); err != nil {
		t.Fatalf("Save() = %v", err)
	}

	return id
}

// user loads the account.
func (a *thirdPartyAPI) user(t *testing.T, id string) *model.User {
	t.Helper()

	user := &model.User{}
	if err := user.GetByID(t.Context(), id, a.plugin.database()); err != nil {
		t.Fatalf("GetByID() = %v", err)
	}

	return user
}

// send sends the request and checks the status. It returns the body of a successful response.
func (a *thirdPartyAPI) send(t *testing.T, method, endpoint, authToken string, body e2e.H, status int) map[string]any {
	t.Helper()

	received := map[string]any{}
	request := a.NewRequest(t)
	request.Method, request.Endpoint, request.AuthToken, request.Body = method, endpoint, authToken, body
	request.Response = &received
	request.Expected.Code = status
	request.Do()

	return received
}

// loginWithPassword logs in with the password and checks the status: http.StatusBadRequest is the answer to a wrong
// password. It returns the auth token.
func (a *thirdPartyAPI) loginWithPassword(t *testing.T, identifier, password string, status int) string {
	t.Helper()

	body := map[string]any{}
	request := a.NewRequest(t)
	request.Method, request.Endpoint, request.Response = http.MethodPost, "/auth/login", &body
	request.Body = e2e.H{"identifier": identifier, "password": password, "source": "web", "device": e2e.H{"type": "browser", "name": "test"}}
	request.Expected.Code = status
	if status == http.StatusBadRequest {
		request.Expected.Error = response.Error{Domain: authErrors.Domain, Code: authErrors.CanNotLogin}
	}
	request.Do()
	token, _ := body["auth_token"].(string)

	return token
}

// loginWith logs in with the third party of the method and checks the status. It returns the auth token.
func (a *thirdPartyAPI) loginWith(t *testing.T, method, thirdPartyID, emailAddress string, status int) string {
	t.Helper()

	body := a.send(t, http.MethodPost, "/auth/login/"+method, "", e2e.H{
		"token": thirdPartyID + "|" + emailAddress, "source": "web", "device": e2e.H{"type": "browser", "name": "test"},
	}, status)
	token, _ := body["auth_token"].(string)

	return token
}

// process starts a process confirmed by email and returns the path which validates it.
func (a *thirdPartyAPI) process(t *testing.T, endpoint, authToken string, body e2e.H) string {
	t.Helper()

	process := a.send(t, http.MethodPost, endpoint, authToken, body, http.StatusOK)
	id, _ := process["id"].(string)
	key, _ := process["key"].(string)
	if id == "" || key == "" {
		t.Fatalf("%s: no process in the response", endpoint)
	}

	return endpoint + "/" + id + "/" + key
}

// The tests below run the login with Google and with Facebook end to end, over HTTP, on a real MongoDB server reachable
// at $MONGO_HOST:$MONGO_PORT (localhost:27017 if unset). Run them with "make integration".

// TestThirdParty_Integration_Confirmation checks that the third party which confirms an account becomes its only login,
// until a password is set again.
func TestThirdParty_Integration_Confirmation(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		mustBeConfirmed bool
		method          string
	}{
		"Google":                               {true, authentication.MethodGoogle},
		"Google, confirmation not mandatory":   {false, authentication.MethodGoogle},
		"Facebook, confirmation not mandatory": {false, authentication.MethodFacebook},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			const emailAddress, newPassword = "john@example.com", "Another-test-password-1"
			a := startThirdPartyAPI(t, tt.mustBeConfirmed)
			id := a.addAccount(t, "john", emailAddress, false)
			otherID := a.addAccount(t, "jane", "jane@example.com", true)
			otherToken := a.loginWithPassword(t, "jane", undeliverablePassword, http.StatusCreated)
			before := a.user(t, id)

			// What the account has before the login: a forgot password, and sessions and changes if it can log in.
			forgotPassword := a.process(t, "/forgotPassword", "", e2e.H{"identifier": emailAddress})
			var token, changePassword, changeEmailAddress string
			if tt.mustBeConfirmed {
				a.loginWithPassword(t, emailAddress, undeliverablePassword, http.StatusForbidden)
			} else {
				token = a.loginWithPassword(t, emailAddress, undeliverablePassword, http.StatusCreated)
				a.send(t, http.MethodGet, "/account", token, nil, http.StatusOK)
				changePassword = a.process(t, "/account/password", token, e2e.H{"password": newPassword})
				changeEmailAddress = a.process(t, "/account/emailAddress", token, e2e.H{"email_address": "new@example.com"})
			}

			thirdPartyToken := a.loginWith(t, tt.method, "third-party-id", emailAddress, http.StatusCreated)
			a.send(t, http.MethodGet, "/account", thirdPartyToken, nil, http.StatusOK)

			// The former password, sessions, codes and processes.
			for _, identifier := range []string{emailAddress, "john"} {
				a.loginWithPassword(t, identifier, undeliverablePassword, http.StatusBadRequest)
			}
			if token != "" {
				a.send(t, http.MethodGet, "/account", token, nil, http.StatusUnauthorized)
				a.send(t, http.MethodGet, "/auth/tokens", token, nil, http.StatusUnauthorized)
				if !slices.ContainsFunc(a.broker.Sent(), func(sent broker.Sent) bool {
					return sent.Topic == queue.TopicCache && strings.Contains(sent.Message, queue.MessageCacheInvalidAuthToken)
				}) {
					t.Error("the revocation of the session is not sent to the other servers")
				}
				a.send(t, http.MethodPut, changePassword, "", nil, http.StatusBadRequest)
				a.send(t, http.MethodPut, changeEmailAddress, "", nil, http.StatusBadRequest)
			}
			a.send(t, http.MethodPut, "/registration/"+id+"/code", "", nil, http.StatusBadRequest)
			a.send(t, http.MethodPut, forgotPassword, "", e2e.H{"password": newPassword}, http.StatusBadRequest)

			// The account is confirmed and keeps everything else.
			after := a.user(t, id)
			if !after.Verified || !after.PrivateInfos.IsEmailValid || after.IdentificationMethods.Password != "" {
				t.Errorf("verified = %v, valid email address = %v, want a confirmed account without password", after.Verified, after.PrivateInfos.IsEmailValid)
			}
			after.PrivateInfos.IsEmailValid = false
			if after.Username != before.Username || after.PrivateInfos != before.PrivateInfos || after.PrivateKey != before.PrivateKey ||
				!reflect.DeepEqual(after.PublicInfos, before.PublicInfos) || !reflect.DeepEqual(after.Settings, before.Settings) {
				t.Errorf("account = %+v, want the data of %+v", after, before)
			}

			// The other accounts are untouched.
			a.send(t, http.MethodGet, "/account", otherToken, nil, http.StatusOK)
			if other := a.user(t, otherID); other.IdentificationMethods.Password == "" {
				t.Error("the password of another account was removed")
			}

			// The forgot password sets a new password, which the next logins with the third party keep.
			validate := a.process(t, "/forgotPassword", "", e2e.H{"identifier": emailAddress})
			a.send(t, http.MethodPut, validate, "", e2e.H{"password": newPassword}, http.StatusOK)
			a.loginWithPassword(t, emailAddress, undeliverablePassword, http.StatusBadRequest)
			passwordToken := a.loginWithPassword(t, emailAddress, newPassword, http.StatusCreated)
			a.loginWith(t, tt.method, "third-party-id", emailAddress, http.StatusCreated)
			a.loginWithPassword(t, emailAddress, newPassword, http.StatusCreated)
			a.send(t, http.MethodGet, "/account", passwordToken, nil, http.StatusOK)
			a.send(t, http.MethodGet, "/account", thirdPartyToken, nil, http.StatusOK)
		})
	}
}

// TestThirdParty_Integration_ProfilePassword checks that an account without password sets one from its profile.
func TestThirdParty_Integration_ProfilePassword(t *testing.T) {
	t.Parallel()

	const newPassword = "Another-test-password-1"
	a := startThirdPartyAPI(t, true)
	a.addAccount(t, "john", "john@example.com", false)

	token := a.loginWith(t, authentication.MethodGoogle, "google-id", "john@example.com", http.StatusCreated)
	validate := a.process(t, "/account/password", token, e2e.H{"password": newPassword})
	a.send(t, http.MethodPut, validate, "", nil, http.StatusOK)
	a.loginWithPassword(t, "john", newPassword, http.StatusCreated)
}

// TestThirdParty_Integration_ConfirmedAccount checks that an account already confirmed keeps its password and its
// sessions when a third party is linked to it.
func TestThirdParty_Integration_ConfirmedAccount(t *testing.T) {
	t.Parallel()

	for _, mustBeConfirmed := range []bool{true, false} {
		a := startThirdPartyAPI(t, mustBeConfirmed)
		for _, method := range []string{authentication.MethodGoogle, authentication.MethodFacebook} {
			emailAddress := method + "@example.com"
			a.addAccount(t, method, emailAddress, true)
			token := a.loginWithPassword(t, emailAddress, undeliverablePassword, http.StatusCreated)

			a.loginWith(t, method, method+"-id", emailAddress, http.StatusCreated)

			a.send(t, http.MethodGet, "/account", token, nil, http.StatusOK)
			a.loginWithPassword(t, emailAddress, undeliverablePassword, http.StatusCreated)

			// The account linked is found by the ID of the third party, whatever the address.
			a.loginWith(t, method, method+"-id", "other@example.com", http.StatusCreated)
			a.loginWith(t, method, method+"-id", "", http.StatusCreated)
		}
	}
}

// TestThirdParty_Integration_EmailAddress checks that an account is found by its exact email address only, the case and
// the spaces around it apart, whatever the collation of the collection.
func TestThirdParty_Integration_EmailAddress(t *testing.T) {
	t.Parallel()

	for _, mustBeConfirmed := range []bool{true, false} {
		a := startThirdPartyAPI(t, mustBeConfirmed)
		a.addAccount(t, "nobody", "", true)

		for _, method := range []string{authentication.MethodGoogle, authentication.MethodFacebook} {
			for _, confirmed := range []bool{true, false} {
				name := method + "-confirmed"
				if !confirmed {
					name = method + "-not-confirmed"
				}
				id := a.addAccount(t, name, name+"@example.com", confirmed)
				before := a.document(t, id)

				for _, emailAddress := range []string{strings.Replace(name, "o", "ö", 1) + "@example.com", name + "@éxample.com", "", " "} {
					a.loginWith(t, method, name+"-id", emailAddress, http.StatusNotFound)
				}
				if after := a.document(t, id); !reflect.DeepEqual(after, before) {
					t.Errorf("%s: account = %v, want it unchanged: %v", name, after, before)
				}

				status := http.StatusCreated
				if mustBeConfirmed && !confirmed && method == authentication.MethodFacebook {
					status = http.StatusForbidden
				}
				a.loginWith(t, method, name+"-id", " "+strings.ToUpper(name)+"@Example.com ", status)
			}
		}
	}
}

// document returns the account as it is stored.
func (a *thirdPartyAPI) document(t *testing.T, id string) bson.M {
	t.Helper()

	for _, document := range a.documents(t, model.UserCollection) {
		if objectID, ok := document["_id"].(bson.ObjectID); ok && objectID.Hex() == id {
			return document
		}
	}
	t.Fatalf("no account %s", id)

	return nil
}
