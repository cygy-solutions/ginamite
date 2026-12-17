//go:build integration

package functions

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/common/log/logtest"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// integrationDatabase returns a new database of the real MongoDB server reachable at $MONGO_HOST:$MONGO_PORT
// (localhost:27017 if unset), dropped at the end of the test.
func integrationDatabase(t *testing.T) *mongo.Database {
	t.Helper()

	host, port := os.Getenv("MONGO_HOST"), os.Getenv("MONGO_PORT")
	if host == "" {
		host = "localhost"
	}
	if port == "" {
		port = "27017"
	}

	client, err := mongo.Connect(options.Client().ApplyURI(fmt.Sprintf("mongodb://%s:%s", host, port)).SetTimeout(10 * time.Second))
	if err != nil {
		t.Fatalf("Connect() = %v", err)
	}
	t.Cleanup(func() { client.Disconnect(context.Background()) }) //nolint:errcheck // best-effort cleanup

	db := client.Database("ginamite_integration_test_" + uuid.NewString()[:8])
	t.Cleanup(func() { db.Drop(context.Background()) }) //nolint:errcheck // best-effort cleanup

	return db
}

// TestCreateIndexes_Integration_Conflict creates, on a real MongoDB server reachable at $MONGO_HOST:$MONGO_PORT
// (localhost:27017 if unset), indexes whose name is used by an index of an older definition, and checks that they are
// replaced. Run it with "go test -tags=integration ./plugins/mongodb/...", or "make integration".
func TestCreateIndexes_Integration_Conflict(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := integrationDatabase(t)

	// The old indexes: a partial filter on another field (other specification), and no unique option (other options).
	old := []mongo.IndexModel{
		{Keys: bson.D{{Key: "google", Value: 1}}, Options: options.Index().SetName("google_1_1").SetUnique(true).
			SetPartialFilterExpression(bson.M{"facebook": bson.M{"$exists": true}})},
		{Keys: bson.D{{Key: "email", Value: 1}}, Options: options.Index().SetName("email_1_1")},
	}
	if _, err := db.Collection("users").Indexes().CreateMany(ctx, old); err != nil {
		t.Fatalf("CreateMany() = %v", err)
	}

	fns := New(func() store.Database { return store.NewDatabase(db) })
	fns.CreateIndexes(ctx, []IndexToCreate{
		{Collection: "users", Index: mongo.IndexModel{Keys: bson.D{{Key: "google", Value: 1}}, Options: options.Index().
			SetName("google_1_1").SetUnique(true).SetPartialFilterExpression(bson.M{"google": bson.M{"$exists": true}})}},
		{Collection: "users", Index: mongo.IndexModel{Keys: bson.D{{Key: "email", Value: 1}}, Options: options.Index().
			SetName("email_1_1").SetUnique(true)}},
	})

	cursor, err := db.Collection("users").Indexes().List(ctx)
	if err != nil {
		t.Fatalf("List() = %v", err)
	}
	var indexes []bson.M
	if err := cursor.All(ctx, &indexes); err != nil {
		t.Fatalf("All() = %v", err)
	}
	byName := map[string]bson.M{}
	for _, index := range indexes {
		byName[index["name"].(string)] = index
	}

	// The nested documents are decoded as bson.D.
	filter, _ := byName["google_1_1"]["partialFilterExpression"].(bson.D)
	if len(filter) != 1 || filter[0].Key != "google" {
		t.Errorf("partial filter of google_1_1 = %v, want it on google", filter)
	}
	if unique, _ := byName["email_1_1"]["unique"].(bool); !unique {
		t.Errorf("email_1_1 = %v, want it unique", byName["email_1_1"])
	}
}

// TestStartUp_Integration_ProcessTTL migrates, on a real MongoDB server, the processes of the versions whose TTL
// indexes were on a string, twice, and checks the indexes and the documents left.
func TestStartUp_Integration_ProcessTTL(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := integrationDatabase(t)

	userID := bson.NewObjectID()
	old := map[string]mongo.IndexModel{
		model.ForgotPasswordProcessCollection: {Keys: bson.D{{Key: "userId", Value: 1}}, Options: options.Index().SetUnique(true).SetExpireAfterSeconds(7200).SetName("userId_1_1")},
		model.UpdatePropertyProcessCollection: {Keys: bson.D{{Key: "userIdtype", Value: 1}}, Options: options.Index().SetUnique(true).SetExpireAfterSeconds(7200).SetName("userIdtype_1_1")},
	}
	for collection, index := range old {
		if _, err := db.Collection(collection).Indexes().CreateOne(ctx, index); err != nil {
			t.Fatalf("%s: CreateOne() = %v", collection, err)
		}
		undated := bson.M{"userId": userID, "userIdtype": userID.Hex() + "password"}
		dated := bson.M{"userId": bson.NewObjectID(), "userIdtype": "other", "createdAt": time.Now()}
		if _, err := db.Collection(collection).InsertMany(ctx, []any{undated, dated}); err != nil {
			t.Fatalf("%s: InsertMany() = %v", collection, err)
		}
	}

	fns := New(func() store.Database { return store.NewDatabase(db) })
	// The order of the start-up of the worker, see startUpTasks of the plugin.
	for range 2 {
		fns.CreateAllIndexes(ctx)
		fns.RemoveUnusedIndexes(ctx)
		fns.CreateAllIndexes(ctx)
		fns.RemoveUndatedProcesses(ctx)
	}

	for collection := range old {
		cursor, err := db.Collection(collection).Indexes().List(ctx)
		if err != nil {
			t.Fatalf("%s: List() = %v", collection, err)
		}
		var indexes []bson.M
		if err := cursor.All(ctx, &indexes); err != nil {
			t.Fatalf("%s: All() = %v", collection, err)
		}
		ttls := 0
		for _, index := range indexes {
			name := index["name"].(string)
			_, hasTTL := index["expireAfterSeconds"]
			if name == "userIdtype_1_1" || hasTTL != (name == "createdAt_1_1") {
				t.Errorf("%s: index %v, want the only TTL on createdAt", collection, index)
			}
			if hasTTL {
				ttls++
			}
		}
		if ttls != 1 {
			t.Errorf("%s: %d TTL indexes, want createdAt_1_1", collection, ttls)
		}

		if count, err := db.Collection(collection).CountDocuments(ctx, bson.M{}); err != nil || count != 1 {
			t.Errorf("%s: CountDocuments() = %d, %v, want the dated process only", collection, count, err)
		}
	}
}

// TestStartUp_Integration_Rename renames, on a real MongoDB server, a unique index without changing its keys, in the
// order of the start-up of the worker, and checks that the new index exists after one start.
func TestStartUp_Integration_Rename(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := integrationDatabase(t)

	keys := bson.D{{Key: "slug", Value: 1}}
	if _, err := db.Collection("tags").Indexes().CreateOne(ctx, mongo.IndexModel{Keys: keys, Options: options.Index().SetName("slug_1").SetUnique(true)}); err != nil {
		t.Fatalf("CreateOne() = %v", err)
	}

	names := func() map[string]bool {
		cursor, err := db.Collection("tags").Indexes().List(ctx)
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		var indexes []bson.M
		if err := cursor.All(ctx, &indexes); err != nil {
			t.Fatalf("All() = %v", err)
		}
		names := map[string]bool{}
		for _, index := range indexes {
			names[index["name"].(string)] = true
		}
		return names
	}

	fns := New(func() store.Database { return store.NewDatabase(db) })
	created := []IndexToCreate{{Collection: "tags", Index: mongo.IndexModel{Keys: keys, Options: options.Index().SetName("slug_1_1").SetUnique(true)}}}
	fns.CreateIndexes(ctx, created)
	// The server refuses the new index while the old one exists.
	if got := names(); got["slug_1_1"] || !got["slug_1"] {
		t.Fatalf("indexes after the first creation = %v, want slug_1 only", got)
	}

	// A missing index, or one of a missing collection, is skipped.
	fns.RemoveIndexes(ctx, []IndexToDelete{
		{Collection: "tags", IndexName: "missing_1"},
		{Collection: "tags", IndexName: "slug_1"},
		{Collection: "missing", IndexName: "slug_1"},
	})
	fns.CreateIndexes(ctx, created)

	if got := names(); !got["slug_1_1"] || got["slug_1"] {
		t.Errorf("indexes = %v, want slug_1_1 and not slug_1", got)
	}
}

// TestDelete_Integration_AuditLines deletes, on a real MongoDB server, one of two users with audit lines, and checks
// that only the values of the lines of the deleted user are removed.
func TestDelete_Integration_AuditLines(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := integrationDatabase(t)

	deleted, kept := bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
	date := time.Now().Truncate(time.Millisecond).UTC()
	lines := []any{
		model.AuditLine{Manager: kept, Action: "user.informations.update", Object: "user/" + deleted, Values: map[string]any{"first_name": "Jane", "email_address": "jane@example.com"}, Date: date},
		model.AuditLine{ByKey: true, Action: "account.update_email.validate", Object: "user/" + deleted, Values: map[string]any{"email_address": "jane@example.org"}, Date: date},
		model.AuditLine{Manager: deleted, Action: "user.description.update", Object: "user/" + kept, Values: map[string]any{"description": "John's"}, Date: date},
		model.AuditLine{Manager: deleted, Action: "contact.update", Object: "contact/1", Values: map[string]any{"done": true}, Date: date},
	}
	if _, err := db.Collection(model.AuditCollection).InsertMany(ctx, lines); err != nil {
		t.Fatalf("InsertMany() = %v", err)
	}

	fns := New(func() store.Database { return store.NewDatabase(db) })
	if _, err := fns.Delete(ctx, deleted); err != nil {
		t.Fatalf("Delete() = %v", err)
	}

	var got []model.AuditLine
	cursor, err := db.Collection(model.AuditCollection).Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		t.Fatalf("Find() = %v", err)
	}
	if err := cursor.All(ctx, &got); err != nil || len(got) != len(lines) {
		t.Fatalf("lines = %+v, %v", got, err)
	}
	for i, line := range got {
		want := lines[i].(model.AuditLine)
		if line.Object == "user/"+deleted {
			want.Values = nil // Only the values of the deleted user are removed.
		}
		line.ID = bson.ObjectID{}
		if line.Date = line.Date.UTC(); !reflect.DeepEqual(line, want) {
			t.Errorf("line %d = %+v, want %+v", i, line, want)
		}
	}
}

// TestCreateCollections_Integration_Existing creates, on a real MongoDB server, a collection that exists without the
// collation requested, and checks that the server answers with the code expected, that it is a warning, that the
// collection and its documents are kept, and that creating it again with the same options is silent.
func TestCreateCollections_Integration_Existing(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := integrationDatabase(t)

	hook, restore := logtest.Replace(&log.Main, slog.LevelDebug)
	defer restore()

	if err := db.CreateCollection(ctx, "tags"); err != nil {
		t.Fatalf("CreateCollection() = %v", err)
	}
	if _, err := db.Collection("tags").InsertOne(ctx, bson.M{"name": "one"}); err != nil {
		t.Fatalf("InsertOne() = %v", err)
	}

	collation := options.CreateCollection().SetCollation(&options.Collation{Locale: "fr", Strength: 1, NumericOrdering: true})
	fns := New(func() store.Database { return store.NewDatabase(db) })

	fns.CreateCollections(ctx, []CollectionToCreate{{Name: "tags", Options: collation}, {Name: "fresh", Options: collation}})
	fns.CreateCollections(ctx, []CollectionToCreate{{Name: "fresh", Options: collation}})

	entries := hook.AllEntries()
	if len(entries) != 1 || entries[0].Level != slog.LevelWarn || entries[0].Data["collection"] != "tags" {
		t.Errorf("entries = %v, want one warning for tags", entries)
	}

	count, err := db.Collection("tags").CountDocuments(ctx, bson.M{})
	if err != nil || count != 1 {
		t.Errorf("CountDocuments() = %d, %v, want the document kept", count, err)
	}

	names, err := db.ListCollectionNames(ctx, bson.M{})
	if err != nil || len(names) != 2 {
		t.Errorf("ListCollectionNames() = %v, %v, want tags and fresh", names, err)
	}
}
