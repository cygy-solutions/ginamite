//go:build integration

package mongodb

import (
	"context"
	"encoding/json"
	htmltemplate "html/template"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	texttemplate "text/template"
	"time"

	"github.com/cygy-solutions/ginamite"
	"github.com/cygy-solutions/ginamite/api"
	"github.com/cygy-solutions/ginamite/api/e2e"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/broker"
	"github.com/cygy-solutions/ginamite/common/config/environment"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/common/weburl"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/worker/mail"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	undeliverableSecret   = "a-test-secret-of-the-mail-check-32"
	undeliverablePassword = "a-test-password"
)

// undeliverableAPI is an API running on a MongoDB database of its own, with the collections, the collation and the
// indexes the worker creates.
type undeliverableAPI struct {
	*e2e.API

	plugin *Plugin
	broker *broker.Memory
}

// startUndeliverableAPI starts the API, with the secret of the mail check unless empty, until the end of the test. The
// functions configure change the API before it starts.
func startUndeliverableAPI(t *testing.T, secret string, configure ...func(*api.Server)) *undeliverableAPI {
	t.Helper()

	configuration := newConfiguration(Service)
	configuration.Database.Host = envOr(t, "MONGO_HOST", "localhost")
	configuration.Database.Port = envIntOr(t, "MONGO_PORT", 27017)
	configuration.Database.Database = "ginamite_undeliverable_" + uuid.NewString()[:8]
	configuration.Database.TimeOut = 10

	p := NewPlugin()
	if err := p.Connect(configuration); err != nil {
		t.Fatalf("Connect() = %v, want a session on the MongoDB server", err)
	}
	t.Cleanup(p.Close)
	t.Cleanup(func() { p.session.Client.Database(configuration.Database.Database).Drop(context.Background()) }) //nolint:errcheck // best-effort cleanup
	p.workers().CreateAllCollections(t.Context())
	p.workers().CreateAllIndexes(t.Context())

	server := ginamite.NewServer()
	if err := p.Configure(server); err != nil {
		t.Fatal(err)
	}

	messages := broker.NewMemory()
	a := server.API
	a.Queue = queue.New(messages)
	a.Localization = testLocalization(t)
	a.Config.Environment = environment.Test
	a.Config.APIVersion = "v1"
	a.Config.DefaultLocale = "en"
	a.Config.SupportedLocales = []string{"en"}
	a.Config.APIFeatures = []string{api.FeatureAuth, api.FeatureForgotPassword, api.FeatureAccount}
	a.Config.JWT.Secret = "a-test-secret-of-the-auth-tokens-32"
	a.Config.UndeliverableMail.Secret = secret
	a.Config.Server.Port = freePort(t)
	for _, f := range configure {
		f(a)
	}

	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- a.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-stopped; err != nil {
			t.Errorf("Run() = %v", err)
		}
	})

	address := (&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: a.Config.Server.Port}).String()
	waitForServer(t, address)

	return &undeliverableAPI{API: &e2e.API{URL: "http://" + address + "/v1"}, plugin: p, broker: messages}
}

// testLocalization returns a translation engine with the locale "en".
func testLocalization(t *testing.T) *localization.Engine {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "en.all.json"), []byte(`{"placeholder":"placeholder"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	engine, err := localization.Load(dir, []string{"en"})
	if err != nil {
		t.Fatal(err)
	}

	return engine
}

// portsTried counts the ports freePort tried.
var portsTried atomic.Int32

// freePort returns a port no server listens to, another one at each call. It is under the ports the system gives to the
// connections (from 32768 on Linux, 49152 on macOS), so that none takes it before the server of the test listens to it.
func freePort(t *testing.T) int {
	t.Helper()

	for range 100 {
		port := 20000 + (os.Getpid()+int(portsTried.Add(1)))%12000
		if listener, err := net.ListenTCP("tcp", &net.TCPAddr{Port: port}); err == nil {
			listener.Close() //nolint:errcheck // nothing to lose
			return port
		}
	}
	t.Fatal("no free port")

	return 0
}

// waitForServer waits until a server listens to the address.
func waitForServer(t *testing.T, address string) {
	t.Helper()

	for range 100 {
		if connection, err := net.DialTimeout("tcp", address, time.Second); err == nil {
			connection.Close() //nolint:errcheck // nothing to lose
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no server listens to %s", address)
}

// mark calls the endpoint with the secret and checks the status.
func (a *undeliverableAPI) mark(t *testing.T, secret, emailAddress string, status int) {
	t.Helper()

	request := a.NewRequest(t)
	request.Method = http.MethodPost
	request.Endpoint = "/mail/undeliverable"
	request.AuthToken = secret
	request.Body = e2e.H{"email_address": emailAddress}
	request.Expected.Code = status
	request.Do()
}

// addUser saves an enabled account with a valid email address, as the accounts created before "verified": the field is
// absent, the account is confirmed by its address only.
func (a *undeliverableAPI) addUser(t *testing.T, name string) (id, emailAddress string) {
	t.Helper()

	password, err := authentication.EncryptPassword(undeliverablePassword)
	if err != nil {
		t.Fatal(err)
	}
	emailAddress = name + "@example.com"
	user := model.NewUser()
	user.Username, user.Slug = name, name
	user.PrivateInfos.Email, user.PrivateInfos.IsEmailValid = emailAddress, true
	user.IdentificationMethods.Password = password
	user.Settings.Locale = "en"
	user.VersionOfTermsAccepted = "0" // the default version, required to change the account.
	if id, err = user.Save(t.Context(), a.plugin.database()); err != nil {
		t.Fatalf("Save() = %v", err)
	}
	a.unsetVerified(t, model.UserCollection, bson.M{"username": name})

	return id, emailAddress
}

// addDisabledUser saves an account as addUser does, then disables it.
func (a *undeliverableAPI) addDisabledUser(t *testing.T, name string) (id, emailAddress string) {
	t.Helper()

	id, emailAddress = a.addUser(t, name)
	user := &model.User{}
	if err := user.GetByID(t.Context(), id, a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	if _, err := model.NewDisabledUser(user).Save(t.Context(), a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	if err := user.Delete(t.Context(), a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	a.unsetVerified(t, model.DisabledUserCollection, bson.M{"username": name})

	return id, emailAddress
}

// unsetVerified removes the field "verified" of the document.
func (a *undeliverableAPI) unsetVerified(t *testing.T, collection string, filter bson.M) {
	t.Helper()

	result, err := a.plugin.database().Collection(collection).UpdateOne(t.Context(), filter, bson.M{"$unset": bson.M{"verified": ""}})
	if err != nil || result.ModifiedCount != 1 {
		t.Fatalf("UpdateOne() = %+v, %v", result, err)
	}
}

// documents returns the documents of the collection.
func (a *undeliverableAPI) documents(t *testing.T, collection string) []bson.M {
	t.Helper()

	cursor, err := a.plugin.database().Collection(collection).Find(t.Context(), bson.M{})
	if err != nil {
		t.Fatal(err)
	}
	documents := []bson.M{}
	if err := cursor.All(t.Context(), &documents); err != nil {
		t.Fatal(err)
	}

	return documents
}

// state returns the validity of the email address and "verified" of the only document of the collection.
func (a *undeliverableAPI) state(t *testing.T, collection string) (valid, verified bool) {
	t.Helper()

	var document struct {
		Verified     bool `bson:"verified"`
		PrivateInfos struct {
			IsEmailValid bool `bson:"isEmailValid"`
		} `bson:"privateInfos"`
	}
	if err := a.plugin.database().Collection(collection).FindOne(t.Context(), bson.M{}).Decode(&document); err != nil {
		t.Fatal(err)
	}

	return document.PrivateInfos.IsEmailValid, document.Verified
}

// login signs the user in and returns the auth token.
func (a *undeliverableAPI) login(t *testing.T, identifier string) string {
	t.Helper()

	var body map[string]any
	request := a.NewRequest(t)
	request.Method = http.MethodPost
	request.Endpoint = "/auth/login"
	request.Body = e2e.H{"identifier": identifier, "password": undeliverablePassword, "source": "web", "device": e2e.H{"type": "browser", "name": "test"}}
	request.Response = &body
	request.Created()

	token, _ := body["auth_token"].(string)
	if token == "" {
		t.Fatalf("no auth token in the response of the login: %v", reflect.ValueOf(body).MapKeys())
	}

	return token
}

// The tests below run the endpoint of the mail check end to end, over HTTP, on a real MongoDB server reachable at
// $MONGO_HOST:$MONGO_PORT (localhost:27017 if unset). Run them with "make integration".

func TestUndeliverable_Integration_EnabledAndDisabledAccounts(t *testing.T) {
	t.Parallel()

	a := startUndeliverableAPI(t, undeliverableSecret)
	id, emailAddress := a.addUser(t, "john")
	disabledID, disabledAddress := a.addDisabledUser(t, "jane")

	// The address is matched as the login matches it: the case and the spaces around do not count.
	a.mark(t, undeliverableSecret, " JOHN@Example.com ", http.StatusNoContent)
	a.mark(t, undeliverableSecret, disabledAddress, http.StatusNoContent)

	for _, collection := range []string{model.UserCollection, model.DisabledUserCollection} {
		if valid, verified := a.state(t, collection); valid || !verified {
			t.Errorf("%s: valid = %v, verified = %v, want the address not valid and the account confirmed", collection, valid, verified)
		}
	}

	// One line of the audit log by change, without the address.
	lines := a.documents(t, model.AuditCollection)
	if len(lines) != 2 {
		t.Fatalf("lines = %v, want one by change", lines)
	}
	for i, object := range []string{"user/" + id, "user/" + disabledID} {
		content, err := json.Marshal(lines[i])
		if err != nil {
			t.Fatal(err)
		}
		if lines[i]["object"] != object || lines[i]["action"] != "user.email_address.undeliverable" || !strings.Contains(string(content), `"mail_check"`) {
			t.Errorf("line = %s, want the change of %s by the mail check", content, object)
		}
		if strings.Contains(string(content), "example.com") {
			t.Errorf("line = %s, want it without the address", content)
		}
	}

	// The account, confirmed by its address only until now, still signs in.
	a.login(t, emailAddress)
}

func TestUndeliverable_Integration_NothingToChange(t *testing.T) {
	t.Parallel()

	a := startUndeliverableAPI(t, undeliverableSecret)
	_, emailAddress := a.addUser(t, "john")
	a.mark(t, undeliverableSecret, emailAddress, http.StatusNoContent)
	users, lines := a.documents(t, model.UserCollection), a.documents(t, model.AuditCollection)

	a.mark(t, undeliverableSecret, emailAddress, http.StatusNoContent)
	a.mark(t, undeliverableSecret, "nobody@example.com", http.StatusNoContent)

	if got := a.documents(t, model.UserCollection); !reflect.DeepEqual(got, users) {
		t.Errorf("users = %v, want them unchanged: %v", got, users)
	}
	if got := a.documents(t, model.AuditCollection); len(lines) != 1 || !reflect.DeepEqual(got, lines) {
		t.Errorf("lines = %v, want only the one of the first call", got)
	}
}

func TestUndeliverable_Integration_Refused(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		configured, given string
		status            int
	}{
		"no secret given":      {undeliverableSecret, "", http.StatusUnauthorized},
		"wrong secret":         {undeliverableSecret, "wrong", http.StatusUnauthorized},
		"no secret configured": {"", undeliverableSecret, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a := startUndeliverableAPI(t, tt.configured)
			_, emailAddress := a.addUser(t, "john")
			users := a.documents(t, model.UserCollection)

			a.mark(t, tt.given, emailAddress, tt.status)

			if got := a.documents(t, model.UserCollection); !reflect.DeepEqual(got, users) {
				t.Errorf("users = %v, want them unchanged: %v", got, users)
			}
			if got := a.documents(t, model.AuditCollection); len(got) != 0 {
				t.Errorf("lines = %v, want none", got)
			}
		})
	}
}

func TestUndeliverable_Integration_Mails(t *testing.T) {
	t.Parallel()

	a := startUndeliverableAPI(t, undeliverableSecret)
	_, emailAddress := a.addUser(t, "john")
	token := a.login(t, emailAddress)

	// Nothing listens to the port: a mail which is sent fails, a mail which is not sent does not.
	parsed := "confirmation"
	mailer := mail.New(mail.Settings{
		Host: "127.0.0.1", Port: freePort(t), Localization: testLocalization(t), Routes: &weburl.Configuration{},
		HTMLTemplates: htmltemplate.Must(htmltemplate.Must(htmltemplate.New(parsed + ".html").Parse("mail")).New("alert.html").Parse("mail")),
		TextTemplates: texttemplate.Must(texttemplate.Must(texttemplate.New(parsed + ".txt").Parse("mail")).New("alert.txt").Parse("mail")),
	})
	isSent := func(messageType string, payload any) bool {
		t.Helper()

		content, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		handled, err := mailer.Handle(t.Context(), messageType, content, a.plugin.workers().IsValid)
		if !handled || broker.IsPermanent(err) {
			t.Fatalf("Handle(%s) = %v, %v", messageType, handled, err)
		}

		return err != nil
	}
	notification := queue.MailNewLogin{EmailAddress: emailAddress, Username: "john", Locale: "en"}

	if !isSent(queue.MessageMailNewLogin, notification) {
		t.Fatal("the notification is not sent to a valid address")
	}
	a.mark(t, undeliverableSecret, emailAddress, http.StatusNoContent)
	if isSent(queue.MessageMailNewLogin, notification) {
		t.Error("the notification is still sent to the address")
	}

	// The user asks for the validation mail, which is sent all the same.
	var process struct{ ID, Key string }
	request := a.NewRequest(t)
	request.Method = http.MethodPost
	request.Endpoint = "/account/confirmEmailAddress"
	request.AuthToken = token
	request.Response = &process
	request.OK()

	var validation *queue.MailValidateNewEmailAddress
	for _, sent := range a.broker.Sent() {
		messageType, payload, ok := queue.ParseMessageAndPayload([]byte(sent.Message), sent.Topic)
		if !ok || messageType != queue.MessageMailValidateNewEmailAddress {
			continue
		}
		validation = &queue.MailValidateNewEmailAddress{}
		if err := queue.UnmarshalPayload(payload, validation); err != nil {
			t.Fatal(err)
		}
	}
	if validation == nil || validation.EmailAddress != emailAddress || !isSent(queue.MessageMailValidateNewEmailAddress, validation) {
		t.Fatalf("validation mail = %+v, want it sent to the address", validation)
	}

	// Once confirmed, the address is valid again.
	request = a.NewRequest(t)
	request.Method = http.MethodPut
	request.Endpoint = "/account/validateEmailAddress/" + process.ID + "/" + process.Key
	request.OK()
	if valid, _ := a.state(t, model.UserCollection); !valid || !isSent(queue.MessageMailNewLogin, notification) {
		t.Errorf("valid = %v, want the address valid again and the notifications sent", valid)
	}
}

// The mail server reports the ASCII form of an accented domain: the account with the accented address is marked, never the
// one whose address differs by an accent, which the collation of the collections takes for the same one.
func TestUndeliverable_Integration_AccentedAddress(t *testing.T) {
	t.Parallel()

	a := startUndeliverableAPI(t, undeliverableSecret)
	a.addUser(t, "ada") // ada@example.com
	// The unique index refuses both addresses in one collection: the accented one is in the other.
	a.addDisabledUser(t, "ada2")
	result, err := a.plugin.database().Collection(model.DisabledUserCollection).UpdateOne(t.Context(), bson.M{"username": "ada2"}, bson.M{"$set": bson.M{"privateInfos.email": "ada@exämple.com"}})
	if err != nil || result.ModifiedCount != 1 {
		t.Fatalf("UpdateOne() = %+v, %v", result, err)
	}

	a.mark(t, undeliverableSecret, "adá@example.com", http.StatusNoContent)
	if valid, _ := a.state(t, model.DisabledUserCollection); !valid {
		t.Error("the report of another address marks the account ada@exämple.com")
	}
	a.mark(t, undeliverableSecret, "ada@xn--exmple-cua.com", http.StatusNoContent)
	if valid, _ := a.state(t, model.DisabledUserCollection); valid {
		t.Error("the account ada@exämple.com is still valid, want it marked")
	}
	if valid, _ := a.state(t, model.UserCollection); !valid {
		t.Error("the account ada@example.com is marked, want it left valid")
	}
	if lines := a.documents(t, model.AuditCollection); len(lines) != 1 {
		t.Errorf("lines = %v, want the one of the account marked", lines)
	}
}

// Two accounts older than the check of the address can share one, valid for one of them only: the unique index refuses
// the change, whose error does not stop the change of the disabled account.
func TestUndeliverable_Integration_AddressOfTwoAccounts(t *testing.T) {
	t.Parallel()

	a := startUndeliverableAPI(t, undeliverableSecret)
	_, emailAddress := a.addUser(t, "john")
	other := model.NewUser()
	other.Username, other.Slug = "john2", "john2"
	other.PrivateInfos.Email = emailAddress
	if _, err := other.Save(t.Context(), a.plugin.database()); err != nil {
		t.Fatal(err)
	}

	_, err := model.MarkEmailAddressUndeliverable(t.Context(), emailAddress, a.plugin.database())
	if err == nil || strings.Contains(err.Error(), emailAddress) {
		t.Errorf("MarkEmailAddressUndeliverable() = %v, want an error without the address", err)
	}
	a.mark(t, undeliverableSecret, emailAddress, http.StatusInternalServerError)
}

// The email of the forgot password is sent to an account never confirmed, until the mail check reports its address.
func TestUndeliverable_Integration_ForgotPasswordNeverConfirmed(t *testing.T) {
	t.Parallel()

	// The test environment returns the key instead of sending it.
	a := startUndeliverableAPI(t, undeliverableSecret, func(s *api.Server) {
		s.Config.Environment = environment.Development
		s.Config.APIFeatures = append(s.Config.APIFeatures, api.FeatureRegistration)
	})
	const name, emailAddress, newPassword = "john", "john@example.com", "Another-test-password-2"
	if err := model.NewUser().RegisterByEmailAddress(t.Context(), name, "hash", emailAddress, "en", "v1", "code", "key", "web", "127.0.0.1", authentication.Device{}, model.RegistrationDefaults{}, a.plugin.database()); err != nil {
		t.Fatal(err)
	}

	// Nothing listens to the port: a mail which is sent fails, a mail which is not sent does not.
	const template = "confirmation_and_cancel"
	mailer := mail.New(mail.Settings{
		Host: "127.0.0.1", Port: freePort(t), Localization: testLocalization(t), Routes: &weburl.Configuration{},
		HTMLTemplates: htmltemplate.Must(htmltemplate.New(template + ".html").Parse("mail")),
		TextTemplates: texttemplate.Must(texttemplate.New(template + ".txt").Parse("mail")),
	})
	// forgot asks for the reset, checks the answer, and returns the payload of the mail and whether it is sent.
	forgot := func() (payload queue.MailForgotPasswordConfirmation, sent bool) {
		t.Helper()

		var body map[string]any
		request := a.NewRequest(t)
		request.Method = http.MethodPost
		request.Endpoint = "/forgotPassword"
		request.Body = e2e.H{"identifier": emailAddress}
		request.Response = &body
		request.OK()
		if len(body) != 1 || body["status"] == nil {
			t.Errorf("answer = %v, want the status only", body)
		}

		messages := a.broker.Sent()
		if len(messages) == 0 {
			t.Fatal("no message for the worker")
		}
		last := messages[len(messages)-1]
		messageType, content, ok := queue.ParseMessageAndPayload([]byte(last.Message), last.Topic)
		if !ok || messageType != queue.MessageMailForgotPasswordConfirmation {
			t.Fatalf("message = %q, want the one of the forgot password", messageType)
		}
		if err := queue.UnmarshalPayload(content, &payload); err != nil {
			t.Fatal(err)
		}
		handled, err := mailer.Handle(t.Context(), messageType, content, a.plugin.workers().IsValid)
		if !handled || broker.IsPermanent(err) {
			t.Fatalf("Handle() = %v, %v", handled, err)
		}

		return payload, err != nil
	}

	process, sent := forgot()
	if !sent {
		t.Error("the mail is not sent to the account never confirmed")
	}

	// The link sets the password, and leaves the account not confirmed.
	request := a.NewRequest(t)
	request.Method = http.MethodPut
	request.Endpoint = "/forgotPassword/" + process.ProcessID + "/" + process.ProcessCode
	request.Body = e2e.H{"password": newPassword}
	request.OK()
	user := model.NewUser()
	if err := user.GetByUsername(t.Context(), name, a.plugin.database()); err != nil || !authentication.ComparePassword(newPassword, user.IdentificationMethods.Password) {
		t.Errorf("the password is not the new one: %v", err)
	}
	if user.IsConfirmed() {
		t.Error("the account is confirmed by the link")
	}

	// The new password gives the confirmation email again.
	request = a.NewRequest(t)
	request.Method = http.MethodPost
	request.Endpoint = "/registration/resend"
	request.Body = e2e.H{"identifier": emailAddress, "password": newPassword}
	request.OK()

	// Reported by the mail check, twice: one line of the audit log, and no mail any more.
	before := len(a.documents(t, model.AuditCollection))
	a.mark(t, undeliverableSecret, emailAddress, http.StatusNoContent)
	a.mark(t, undeliverableSecret, emailAddress, http.StatusNoContent)
	if got := len(a.documents(t, model.AuditCollection)) - before; got != 1 {
		t.Errorf("lines = %d, want one", got)
	}
	if valid, verified := a.state(t, model.UserCollection); valid || verified {
		t.Errorf("valid = %v, verified = %v, want the account still not confirmed", valid, verified)
	}
	if _, sent := forgot(); sent {
		t.Error("the mail is sent to an undeliverable address")
	}
}

// The address of a confirmed account marked as undeliverable receives no email of the forgot password.
func TestUndeliverable_Integration_ForgotPasswordConfirmed(t *testing.T) {
	t.Parallel()

	a := startUndeliverableAPI(t, undeliverableSecret)
	id, emailAddress := a.addUser(t, "john")
	a.mark(t, undeliverableSecret, emailAddress, http.StatusNoContent)

	saved := model.NewUser()
	if err := saved.GetByID(t.Context(), id, a.plugin.database()); err != nil {
		t.Fatal(err)
	}
	if user := saved.ToUser(); !user.Confirmed || user.AwaitsConfirmation {
		t.Errorf("confirmed = %v, awaits its confirmation = %v, want confirmed only", user.Confirmed, user.AwaitsConfirmation)
	}
	if valid, err := a.plugin.workers().IsValid(t.Context(), emailAddress); err != nil || valid {
		t.Errorf("IsValid() = %v, %v, want an address which receives no mail", valid, err)
	}
}

// The address reported and the one of the account are compared the same way by the mark and by the forgot password: a
// change of the case keeps the mark, and another address awaits its confirmation until it is reported too, even if the
// collation of the collection takes it for the same one.
func TestUndeliverable_Integration_AddressChangedNeverConfirmed(t *testing.T) {
	t.Parallel()

	a := startUndeliverableAPI(t, undeliverableSecret)
	db := a.plugin.database()
	if err := model.NewUser().RegisterByEmailAddress(t.Context(), "john", "hash", "jose@example.com", "en", "v1", "code", "key", "web", "127.0.0.1", authentication.Device{}, model.RegistrationDefaults{}, db); err != nil {
		t.Fatal(err)
	}
	load := func() *model.User {
		t.Helper()

		user := model.NewUser()
		if err := user.GetByUsername(t.Context(), "john", db); err != nil {
			t.Fatal(err)
		}

		return user
	}

	a.mark(t, undeliverableSecret, "jose@example.com", http.StatusNoContent)
	for _, tt := range []struct {
		emailAddress string
		awaits       bool // Before the new address is reported.
	}{
		{"Jose@Example.com", false},
		{"jos\u00e9@example.com", true},
		{"other@example.com", true},
	} {
		if err := load().UpdateAllInformations(t.Context(), "John", "Doe", tt.emailAddress, false, db); err != nil {
			t.Fatal(err)
		}
		if got := load().ToUser().AwaitsConfirmation; got != tt.awaits {
			t.Errorf("%s: awaits its confirmation = %v, want %v", tt.emailAddress, got, tt.awaits)
		}
		a.mark(t, undeliverableSecret, tt.emailAddress, http.StatusNoContent)
		if load().ToUser().AwaitsConfirmation {
			t.Errorf("%s: awaits its confirmation, want it marked", tt.emailAddress)
		}
	}
}

// The password set by the link of the forgot password deletes the other pending requests of the account: the change of
// the email address in progress changes nothing.
func TestForgotPassword_Integration_PendingRequests(t *testing.T) {
	t.Parallel()

	a := startUndeliverableAPI(t, "")
	_, emailAddress := a.addUser(t, "john")
	_, otherAddress := a.addUser(t, "jane")

	type process struct{ ID, Key string }
	post := func(endpoint, token string, body e2e.H) (created process) {
		t.Helper()

		request := a.NewRequest(t)
		request.Method = http.MethodPost
		request.Endpoint = endpoint
		request.AuthToken = token
		request.Body = body
		request.Response = &created
		request.OK()

		return created
	}
	open := func(endpoint string, link process, body e2e.H, status int) {
		t.Helper()

		request := a.NewRequest(t)
		request.Method = http.MethodPut
		request.Endpoint = endpoint + "/" + link.ID + "/" + link.Key
		request.Body = body
		request.Expected.Code = status
		request.Do()
	}

	token := a.login(t, emailAddress)
	change := post("/account/emailAddress", token, e2e.H{"email_address": "new@example.com"})
	deletion := post("/account/delete", token, nil)
	other := post("/account/emailAddress", a.login(t, otherAddress), e2e.H{"email_address": "other@example.com"})

	open("/forgotPassword", post("/forgotPassword", "", e2e.H{"identifier": emailAddress}), e2e.H{"password": "Another-test-password-2"}, http.StatusOK)

	open("/account/emailAddress", change, nil, http.StatusBadRequest)
	open("/account/delete", deletion, nil, http.StatusBadRequest)
	user := model.NewUser()
	if err := user.GetByUsername(t.Context(), "john", a.plugin.database()); err != nil || user.PrivateInfos.Email != emailAddress {
		t.Errorf("email address = %q, %v, want it unchanged", user.PrivateInfos.Email, err)
	}

	// The requests of the other accounts are kept.
	open("/account/emailAddress", other, nil, http.StatusOK)
}
