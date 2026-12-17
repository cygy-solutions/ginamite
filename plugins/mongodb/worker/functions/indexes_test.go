package functions

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestCreateIndexes(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	index := mongo.IndexModel{Keys: bson.D{{Key: "a", Value: 1}}}

	fns.CreateIndexes(context.Background(), []IndexToCreate{{Collection: "one", Index: index}, {Collection: "two", Index: index}})
	for _, name := range []string{"one", "two"} {
		if view := db.Coll(name).IndexView; view == nil || len(view.Created) != 1 {
			t.Errorf("%s: the index must be created", name)
		}
	}

	// A failure is only logged.
	db.Coll("one").IndexView.Err = errBoom
	fns.CreateIndexes(context.Background(), []IndexToCreate{{Collection: "one", Index: index}})
	if len(db.Coll("one").IndexView.Created) != 2 {
		t.Error("the index must be created again")
	}
}

func TestCreateIndexes_Conflict(t *testing.T) {
	t.Parallel()

	named := mongo.IndexModel{Keys: bson.D{{Key: "a", Value: 1}}, Options: options.Index().SetName("a_1").SetUnique(true)}
	unnamed := mongo.IndexModel{Keys: bson.D{{Key: "a", Value: 1}}, Options: options.Index().SetUnique(true)}
	keySpecs := mongo.CommandError{Code: errorCodeIndexKeySpecsConflict, Message: "An existing index has the same name"}
	optionsConflict := mongo.CommandError{Code: errorCodeIndexOptionsConflict, Message: "Index already exists with different options"}

	existing := []string{"_id_", "a_1"}

	tests := []struct {
		name        string
		index       mongo.IndexModel
		names       []string
		createErrs  []error
		dropErr     error
		err         error
		wantDropped int
		wantCreated int
	}{
		{"key specs conflict replaced", named, existing, []error{keySpecs}, nil, nil, 1, 2},
		{"options conflict replaced", named, existing, []error{optionsConflict}, nil, nil, 1, 2},
		{"index created again with an error", named, existing, []error{keySpecs, errBoom}, nil, nil, 1, 2},
		{"no name to drop", unnamed, existing, []error{keySpecs}, nil, nil, 0, 1},
		// The keys have an index of another name: the name is missing, no drop is sent.
		{"missing name not dropped", named, []string{"_id_", "a_1_old"}, []error{optionsConflict}, nil, nil, 0, 1},
		{"drop failed", named, existing, []error{keySpecs}, errBoom, nil, 1, 1},
		{"listing failed", named, existing, []error{keySpecs}, nil, errBoom, 0, 1},
		{"other error", named, existing, []error{errBoom}, nil, nil, 0, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fns, db := withMainSession(t)
			view := &mock.IndexView{Names: tt.names, CreateErrs: tt.createErrs, DropErr: tt.dropErr, Err: tt.err}
			db.Coll("one").IndexView = view

			fns.CreateIndexes(context.Background(), []IndexToCreate{{Collection: "one", Index: tt.index}})
			if len(view.Dropped) != tt.wantDropped || len(view.Created) != tt.wantCreated {
				t.Fatalf("dropped = %v, created %d indexes", view.Dropped, len(view.Created))
			}
			if tt.wantDropped == 1 && view.Dropped[0] != "a_1" {
				t.Errorf("dropped = %v, want a_1", view.Dropped)
			}
		})
	}
}

func TestIndexName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		index mongo.IndexModel
		want  string
	}{
		{"no options", mongo.IndexModel{}, ""},
		{"generated name", mongo.IndexModel{Options: options.Index().SetUnique(true)}, ""},
		{"name set", mongo.IndexModel{Options: options.Index().SetUnique(true).SetName("a_1")}, "a_1"},
	}

	for _, tt := range tests {
		if got := indexName(tt.index); got != tt.want {
			t.Errorf("%s: indexName() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestRemoveIndexes(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	db.Coll("one").IndexView = &mock.IndexView{Names: []string{"_id_", "a_1", "kept_1"}}
	db.Coll("two").IndexView = &mock.IndexView{Names: []string{"_id_"}}

	// Only the indexes that exist are dropped: no command is sent for a missing one.
	fns.RemoveIndexes(context.Background(), []IndexToDelete{
		{Collection: "one", IndexName: "a_1"},
		{Collection: "one", IndexName: "missing_1"},
		{Collection: "two", IndexName: "b_1"},
	})
	if got := db.Coll("one").IndexView.Dropped; !slices.Equal(got, []string{"a_1"}) {
		t.Errorf("one: dropped = %v, want [a_1]", got)
	}
	if got := db.Coll("two").IndexView.Dropped; len(got) != 0 {
		t.Errorf("two: dropped = %v, want none", got)
	}

	// The indexes of a collection that cannot be listed are not dropped, the other collections are processed.
	db.Coll("two").IndexView = &mock.IndexView{Names: []string{"b_1"}, Err: errBoom}
	fns.RemoveIndexes(context.Background(), []IndexToDelete{
		{Collection: "two", IndexName: "b_1"},
		{Collection: "two", IndexName: "c_1"},
		{Collection: "one", IndexName: "kept_1"},
	})
	if got := db.Coll("two").IndexView.Dropped; len(got) != 0 {
		t.Errorf("two: dropped = %v, want none", got)
	}
	if got := db.Coll("one").IndexView.Dropped; !slices.Equal(got, []string{"a_1", "kept_1"}) {
		t.Errorf("one: dropped = %v, want [a_1 kept_1]", got)
	}
}

func TestCreateAllIndexes(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	fns.CreateAllIndexes(context.Background())

	// Each collection of the plugin has indexes, and every index has keys.
	for _, name := range []string{model.AuditCollection, model.AuthTokenCollection, model.UserCollection, model.DisabledUserCollection, model.UpdatePropertyProcessCollection, model.ForgotPasswordProcessCollection, model.IPLocationCollection, model.ProcessedMessageCollection} {
		view := db.Coll(name).IndexView
		if view == nil || len(view.Created) == 0 {
			t.Errorf("%s: no index created", name)
			continue
		}

		for _, index := range view.Created {
			if index.Keys == nil {
				t.Errorf("%s: an index has no keys", name)
			}
		}
	}
}

func TestRemoveUnusedIndexes(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	db.Coll(model.UserCollection).IndexView = &mock.IndexView{Names: []string{"_id_", "isAnonymous_1", "username_1", "username_1_1"}}
	fns.RemoveUnusedIndexes(context.Background())

	if got := db.Coll(model.UserCollection).IndexView.Dropped; !slices.Equal(got, []string{"isAnonymous_1", "username_1"}) {
		t.Errorf("dropped = %v, want the unused indexes of the users that exist", got)
	}
}

func TestExpireAfterSeconds(t *testing.T) {
	t.Parallel()

	tests := map[time.Duration]int32{24 * time.Hour: 86400, 1500 * time.Millisecond: 1, 1 << 62: math.MaxInt32}
	for d, want := range tests {
		if got := expireAfterSeconds(d); got != want {
			t.Errorf("expireAfterSeconds(%s) = %d, want %d", d, got, want)
		}
	}
}

// ttlOf returns the expireAfterSeconds of the index of the name created in the collection, or nil.
func ttlOf(t *testing.T, db *mock.Database, collection, name string) *int32 {
	t.Helper()

	for _, index := range db.Coll(collection).IndexView.Created {
		opts := &options.IndexOptions{}
		for _, set := range index.Options.List() {
			if err := set(opts); err != nil {
				t.Fatal(err)
			}
		}
		if opts.Name != nil && *opts.Name == name {
			return opts.ExpireAfterSeconds
		}
	}
	t.Fatalf("no index %s in %s", name, collection)

	return nil
}

func TestCreateAllIndexes_ProcessTTL(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	fns.CreateAllIndexes(context.Background())

	// The processes expire on their date of creation, never on another field.
	for _, collection := range []string{model.UpdatePropertyProcessCollection, model.ForgotPasswordProcessCollection} {
		for _, index := range db.Coll(collection).IndexView.Created {
			opts := &options.IndexOptions{}
			for _, set := range index.Options.List() {
				if err := set(opts); err != nil {
					t.Fatal(err)
				}
			}
			keys, _ := index.Keys.(bson.D)
			if isDate := len(keys) == 1 && keys[0].Key == "createdAt"; isDate != (opts.ExpireAfterSeconds != nil) {
				t.Errorf("%s: index %s has keys %v and a TTL %v", collection, *opts.Name, keys, opts.ExpireAfterSeconds)
			}
		}
		if got := ttlOf(t, db, collection, "createdAt_1_1"); got == nil || *got != 7200 {
			t.Errorf("%s: expireAfterSeconds = %v, want 7200", collection, got)
		}
	}
}

func TestRemoveUnusedIndexes_ProcessTTL(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	db.Coll(model.UpdatePropertyProcessCollection).IndexView = &mock.IndexView{Names: []string{"userIdtype_1_1"}}
	fns.RemoveUnusedIndexes(context.Background())

	if !slices.Contains(db.Coll(model.UpdatePropertyProcessCollection).IndexView.Dropped, "userIdtype_1_1") {
		t.Error("the TTL index of userIdtype must be dropped")
	}
}

func TestCreateAllIndexes_LocationCacheDuration(t *testing.T) {
	t.Parallel()

	for duration, want := range map[time.Duration]int32{0: 86400, time.Hour: 3600} {
		fns, db := withMainSession(t)
		fns.LocationCacheDuration = duration
		fns.CreateAllIndexes(context.Background())

		if got := ttlOf(t, db, model.IPLocationCollection, "updatedAt_1_1"); got == nil || *got != want {
			t.Errorf("duration %s: expireAfterSeconds = %v, want %d", duration, got, want)
		}
		if got := ttlOf(t, db, model.IPLocationCollection, "IP_1_1"); got != nil {
			t.Errorf("IP_1_1 has a TTL of %d", *got)
		}
	}
}
