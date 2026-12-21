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

// TestPlugin_Integration_Command runs -trim-identifiers count then apply on a real MongoDB server reachable at
// $MONGO_HOST:$MONGO_PORT (localhost:27017 if unset).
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
	if _, err := database.Collection(model.UserCollection).InsertOne(t.Context(), bson.M{"username": "bob "}); err != nil {
		t.Fatalf("InsertOne() = %v", err)
	}

	for _, run := range []struct{ command, want string }{
		{TrimCount, "users: 1 documents with spaces around an identifier"},
		{TrimApply, "1 documents trimmed"},
		{TrimCount, "users: 0 documents"},
	} {
		p := NewPlugin()
		f := flags.NewFlags()
		if err := f.Parse([]string{"-trim-identifiers", run.command, "-name", "trim", "-conf-server", file}, &bytes.Buffer{}, p.RegisterFlags); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		if handled, err := p.Command(t.Context(), f, &out); !handled || err != nil || !strings.Contains(out.String(), run.want) {
			t.Errorf("-trim-identifiers %s = %v, %v, output = %q, want %q", run.command, handled, err, out.String(), run.want)
		}
	}
}
