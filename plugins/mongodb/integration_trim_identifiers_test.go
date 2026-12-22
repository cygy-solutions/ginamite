//go:build integration

package mongodb

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/flags"
	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestTrimIdentifiers_Integration trims, on a real MongoDB server reachable at $MONGO_HOST:$MONGO_PORT
// (localhost:27017 if unset), the identifiers of the users and of the disabled users, then runs again. Run it with
// "go test -tags=integration ./plugins/mongodb/...", or "make integration".
func TestTrimIdentifiers_Integration(t *testing.T) {
	t.Parallel()

	p, _ := connectIntegration(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	database := p.session.Client.Database("ginamite_trim_test_" + uuid.NewString()[:8])
	t.Cleanup(func() { database.Drop(context.Background()) }) //nolint:errcheck // best-effort cleanup
	db := store.NewDatabase(database)

	insert := func(collection string, documents ...bson.M) {
		t.Helper()
		for _, document := range documents {
			if _, err := database.Collection(collection).InsertOne(ctx, document); err != nil {
				t.Fatalf("InsertOne() = %v", err)
			}
		}
	}
	usernames := func(collection string) []string {
		t.Helper()
		cursor, err := database.Collection(collection).Find(ctx, bson.M{})
		if err != nil {
			t.Fatalf("Find() = %v", err)
		}
		var documents []struct {
			Username     string `bson:"username"`
			PrivateInfos struct {
				Email string `bson:"email"`
			} `bson:"privateInfos"`
		}
		if err := cursor.All(ctx, &documents); err != nil {
			t.Fatalf("All() = %v", err)
		}
		var values []string
		for _, document := range documents {
			values = append(values, document.Username+"|"+document.PrivateInfos.Email)
		}

		return values
	}

	insert(model.UserCollection,
		bson.M{"username": " bob ", "privateInfos": bson.M{"email": " bob@example.com\t", "isEmailValid": true}},
		bson.M{"username": "alice", "privateInfos": bson.M{"email": "alice@example.com"}},
	)
	insert(model.DisabledUserCollection, bson.M{"username": "carol\n", "privateInfos": bson.M{"email": "carol@example.com"}})

	report, err := model.TrimIdentifiers(ctx, db, true)
	if err != nil || report.Trimmed != 2 || len(report.Conflicts) != 0 {
		t.Fatalf("TrimIdentifiers() = %+v, %v, want 2 documents trimmed", report, err)
	}
	if got, want := usernames(model.UserCollection), []string{"bob|bob@example.com", "alice|alice@example.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("users = %q, want %q", got, want)
	}
	if got, want := usernames(model.DisabledUserCollection), []string{"carol|carol@example.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("disabled users = %q, want %q", got, want)
	}

	// A second run finds nothing; a conflict writes nothing.
	if report, err := model.TrimIdentifiers(ctx, db, true); err != nil || report.Trimmed != 0 || report.Counts[0].Documents != 0 {
		t.Errorf("TrimIdentifiers() again = %+v, %v, want nothing to trim", report, err)
	}
	insert(model.UserCollection, bson.M{"username": " alice", "privateInfos": bson.M{"email": "dave@example.com "}})
	if report, err := model.TrimIdentifiers(ctx, db, true); err != nil || len(report.Conflicts) != 1 || report.Trimmed != 0 {
		t.Errorf("TrimIdentifiers() with a conflict = %+v, %v, want one conflict and nothing written", report, err)
	}
	if got := usernames(model.UserCollection); got[2] != " alice|dave@example.com " {
		t.Errorf("users = %q, want the conflicting document unchanged", got)
	}
}

// TestTrimIdentifiersWithoutConflict_Integration trims, on a real MongoDB server with the collation and the indexes the
// worker creates, the identifiers without a conflict, then checks how the accounts left in conflict log in: by their
// other identifier, if it has no conflict.
func TestTrimIdentifiersWithoutConflict_Integration(t *testing.T) {
	t.Parallel()

	configuration := newConfiguration(Service)
	configuration.Database.Host = envOr(t, "MONGO_HOST", "localhost")
	configuration.Database.Port = envIntOr(t, "MONGO_PORT", 27017)
	configuration.Database.Database = "ginamite_trim_conflicts_" + uuid.NewString()[:8]
	configuration.Database.TimeOut = 10

	p := NewPlugin()
	if err := p.Connect(configuration); err != nil {
		t.Fatalf("Connect() = %v, want a session on the MongoDB server", err)
	}
	t.Cleanup(p.Close)
	t.Cleanup(func() { p.session.Client.Database(configuration.Database.Database).Drop(context.Background()) }) //nolint:errcheck // best-effort cleanup
	p.workers().CreateAllCollections(t.Context())
	p.workers().CreateAllIndexes(t.Context())
	db := p.database()

	// The encrypted password names the account, to know which one an identifier finds.
	insert := func(collection, name, username, email string) {
		t.Helper()

		if _, err := db.Collection(collection).InsertOne(t.Context(), bson.M{
			"userId": bson.NewObjectID(), "username": username, "privateInfos": bson.M{"email": email, "isEmailValid": true},
			"identificationMethods": bson.M{"password": name},
		}); err != nil {
			t.Fatalf("InsertOne(%s) = %v", name, err)
		}
	}
	insert(model.UserCollection, "holder", "anna", "anna@example.com")
	insert(model.UserCollection, "username", " Änna", "anna2@example.com")
	insert(model.UserCollection, "username, email to trim", "anna ", " anna3@example.com")
	insert(model.UserCollection, "email", "bea", "Anna@example.com ")
	insert(model.UserCollection, "both", " bea", " anna2@example.com")
	insert(model.UserCollection, "only spaces", "   ", "carl@example.com")
	insert(model.UserCollection, "same 1", " dora", "dora1@example.com")
	insert(model.UserCollection, "same 2", "dora ", "dora2@example.com")
	insert(model.UserCollection, "username of a disabled user", " emil", " emil@example.com")
	insert(model.UserCollection, "no conflict", " fred ", " fred@example.com\t")
	insert(model.UserCollection, "email of another", "Bob@example.com ", "bob2@example.com")
	insert(model.UserCollection, "email owner", "bob", "bob@example.com")
	insert(model.UserCollection, "email of a disabled user", " emil2@example.com", "emil3@example.com")
	insert(model.UserCollection, "own email", " gina@example.com", "gina@example.com")
	insert(model.DisabledUserCollection, "disabled", "Émil", "emil2@example.com")

	if report, err := model.TrimIdentifiers(t.Context(), db, true); err != nil || report.Trimmed != 0 || len(report.Conflicts) == 0 {
		t.Fatalf("TrimIdentifiers() = %+v, %v, want the conflicts and nothing written", report, err)
	}

	report, err := model.TrimIdentifiersWithoutConflict(t.Context(), db, true)
	if err != nil || report.ToTrim != 4 || report.Trimmed != 4 || len(report.Left) != 11 || report.LeftDocuments() != 10 {
		t.Fatalf("TrimIdentifiersWithoutConflict() = %+v, %v, want 4 documents trimmed, and 11 identifiers left in 10", report, err)
	}
	for _, apply := range []bool{false, true} {
		again, err := model.TrimIdentifiersWithoutConflict(t.Context(), db, apply)
		if err != nil || again.ToTrim != 0 || again.Trimmed != 0 || !reflect.DeepEqual(again.Left, report.Left) {
			t.Errorf("TrimIdentifiersWithoutConflict(%t) again = %+v, %v, want nothing to trim and the same identifiers left", apply, again, err)
		}
	}

	var users []model.User
	cursor, err := db.Collection(model.UserCollection).Find(t.Context(), bson.M{})
	if err != nil {
		t.Fatalf("Find() = %v", err)
	}
	if err := cursor.All(t.Context(), &users); err != nil {
		t.Fatalf("All() = %v", err)
	}
	stored := map[string]string{}
	for _, user := range users {
		stored[user.IdentificationMethods.Password] = user.Username + "|" + user.PrivateInfos.Email
	}
	if want := map[string]string{
		"holder":                      "anna|anna@example.com",
		"username":                    " Änna|anna2@example.com",
		"username, email to trim":     "anna |anna3@example.com",
		"email":                       "bea|Anna@example.com ",
		"both":                        " bea| anna2@example.com",
		"only spaces":                 "   |carl@example.com",
		"same 1":                      " dora|dora1@example.com",
		"same 2":                      "dora |dora2@example.com",
		"username of a disabled user": " emil|emil@example.com",
		"no conflict":                 "fred|fred@example.com",
		"email of another":            "Bob@example.com |bob2@example.com",
		"email owner":                 "bob|bob@example.com",
		"email of a disabled user":    " emil2@example.com|emil3@example.com",
		"own email":                   "gina@example.com|gina@example.com",
	}; !reflect.DeepEqual(stored, want) {
		t.Errorf("users = %q, want %q", stored, want)
	}

	server := ginamite.NewServer()
	if err := p.Configure(server); err != nil {
		t.Fatal(err)
	}
	// The login looks up the trimmed identifier. No identifier finds the account "both".
	for identifier, want := range map[string]string{
		"anna":              "holder",
		"anna@example.com":  "holder",
		"anna2@example.com": "username",
		"anna3@example.com": "username, email to trim",
		"bea":               "email",
		"carl@example.com":  "only spaces",
		"dora":              "",
		"dora1@example.com": "same 1",
		"dora2@example.com": "same 2",
		"emil":              "",
		"emil@example.com":  "username of a disabled user",
		"fred":              "no conflict",
		"fred@example.com":  "no conflict",
		"bob":               "email owner",
		"bob@example.com":   "email owner",
		"bob2@example.com":  "email of another",
		"emil3@example.com": "email of a disabled user",
		"gina@example.com":  "own email",
	} {
		_, found, err := server.API.Account.Accounts.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser(t.Context(), identifier)
		if found != want || (want == "") != commonErrors.IsNotFound(err) {
			t.Errorf("login by %q finds the account %q, %v, want %q", identifier, found, err, want)
		}
	}
}

// TestPlugin_Integration_Command runs -trim-identifiers count then apply, without and with -trim-skip-conflicts, on a
// real MongoDB server reachable at $MONGO_HOST:$MONGO_PORT (localhost:27017 if unset).
//
//nolint:paralleltest // changes log.Main, through Plugin.Command
func TestPlugin_Integration_Command(t *testing.T) {
	oldLog := log.Main
	t.Cleanup(func() { log.Main = oldLog })

	name := "ginamite_trim_test_" + uuid.NewString()[:8]
	file := filepath.Join(t.TempDir(), "server.yaml")
	content := fmt.Sprintf("database:\n  service: mongodb\n  host: %s\n  port: %d\n  database: %s\n  time_out: 10\n",
		envOr(t, "MONGO_HOST", "localhost"), envIntOr(t, "MONGO_PORT", 27017), name)
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	p, _ := connectIntegration(t)
	database := p.session.Client.Database(name)
	t.Cleanup(func() { database.Drop(context.Background()) }) //nolint:errcheck // best-effort cleanup

	for _, run := range []struct {
		username string // inserted before the run, if any
		command  string
		options  []string
		want     string
	}{
		{"bob ", TrimCount, nil, "users: 1 documents with spaces around an identifier"},
		{"", TrimApply, nil, "1 documents trimmed"},
		{"", TrimCount, nil, "users: 0 documents"},
		{" bob", TrimCount, []string{"-trim-skip-conflicts"}, "1 identifiers left in 1 documents\n0 documents to trim\n"},
		{"carol ", TrimApply, []string{"-trim-skip-conflicts"}, "1 identifiers left in 1 documents\n1 documents trimmed\n"},
	} {
		if run.username != "" {
			if _, err := database.Collection(model.UserCollection).InsertOne(t.Context(), bson.M{"username": run.username}); err != nil {
				t.Fatalf("InsertOne() = %v", err)
			}
		}

		p := NewPlugin()
		f := flags.NewFlags()
		if err := f.Parse(append(run.options, "-trim-identifiers", run.command, "-name", "trim", "-conf-server", file), &bytes.Buffer{}, p.RegisterFlags); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		if handled, err := p.Command(t.Context(), f, &out); !handled || err != nil || !strings.Contains(out.String(), run.want) {
			t.Errorf("-trim-identifiers %s = %v, %v, output = %q, want %q", run.command, handled, err, out.String(), run.want)
		}
	}
}
