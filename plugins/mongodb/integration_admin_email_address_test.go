//go:build integration

package mongodb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite"
	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/route/account"
	"github.com/cygy-solutions/ginamite/api/route/user"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/ctxkey"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// TestAdminUpdateInformations_Integration updates the email address of an account by a users manager on a real MongoDB
// server, in a database of its own with the collation and the indexes the worker creates.
func TestAdminUpdateInformations_Integration(t *testing.T) {
	t.Parallel()

	configuration := newConfiguration(Service)
	configuration.Database.Host = envOr(t, "MONGO_HOST", "localhost")
	configuration.Database.Port = envIntOr(t, "MONGO_PORT", 27017)
	configuration.Database.Database = "ginamite_admin_email_" + uuid.NewString()[:8]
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
	accounts := server.API.Account.Accounts

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "en.all.json"), []byte(`{"placeholder":"placeholder"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	engine, err := localization.Load(dir, []string{"en"})
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(ctxkey.Localization.Inject(engine), ctxLocale.Inject("en", []string{"en"}), user.Inject(server.API.Users), account.Inject(&server.API.Account))
	router.PUT("/:id", user.AdminUpdateInformations)

	register := func(name string) string {
		t.Helper()

		if err := accounts.RegisterByEmailAddress(t.Context(), name, "hash", name+"@example.com", "en", "v1", "code", "key", "web", "1.2.3.4", authentication.Device{}); err != nil {
			t.Fatalf("RegisterByEmailAddress() = %v", err)
		}
		registered, err := accounts.GetUserDetailsByIdentifier(t.Context(), name)
		if err != nil {
			t.Fatalf("GetUserDetailsByIdentifier() = %v", err)
		}

		return registered.ID
	}
	john := register("john")
	register("jane")
	if _, err := accounts.DisableUserByID(t.Context(), register("jack")); err != nil {
		t.Fatalf("DisableUserByID() = %v", err)
	}

	// The updates are made in this order on the same account: a refused one leaves the address of the one before.
	stored := "john@example.com"
	for _, tt := range []struct {
		name, emailAddress string
		valid              bool
		want               int
	}{
		{"enabled account", "jane@example.com", false, http.StatusPreconditionFailed},
		{"enabled account, valid address", "jane@example.com", true, http.StatusPreconditionFailed},
		{"enabled account, another case and spaces", " Jane@Example.COM ", false, http.StatusPreconditionFailed},
		{"disabled account", "jack@example.com", false, http.StatusPreconditionFailed},
		{"disabled account, another case", "JACK@example.com", true, http.StatusPreconditionFailed},
		{"own address", "john@example.com", false, http.StatusOK},
		{"own address, another case", "John@example.com", true, http.StatusOK},
		{"own address, an accent", "jöhn@example.com", true, http.StatusOK},
		{"free address", "john.doe@example.com", true, http.StatusOK},
	} {
		body, err := json.Marshal(map[string]any{"first_name": tt.name, "email_address": tt.emailAddress, "valid_email_address": tt.valid})
		if err != nil {
			t.Fatal(err)
		}
		before := &model.User{}
		if err := before.GetByID(t.Context(), john, p.database()); err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/"+john, strings.NewReader(string(body))))
		after := &model.User{}
		if err := after.GetByID(t.Context(), john, p.database()); err != nil {
			t.Fatal(err)
		}

		want := before.PrivateInfos
		if tt.want == http.StatusOK {
			stored = tt.emailAddress
			want = model.UserPrivateInfos{FirstName: tt.name, Email: stored, IsEmailValid: tt.valid}
		} else if !strings.Contains(recorder.Body.String(), `"field":"email_address"`) {
			t.Errorf("%s: body = %s, want the field email_address", tt.name, recorder.Body.String())
		}
		if recorder.Code != tt.want || after.PrivateInfos != want || after.PrivateInfos.Email != stored {
			t.Errorf("%s: status = %d, stored = %+v, want %d and %+v", tt.name, recorder.Code, after.PrivateInfos, tt.want, want)
		}
	}
}
