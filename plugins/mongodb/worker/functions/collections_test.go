package functions

import (
	"context"
	"log/slog"
	"testing"

	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/common/log/logtest"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestCreateCollections(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	withOptions := options.CreateCollection().SetCapped(true)

	fns.CreateCollections(context.Background(), []CollectionToCreate{{Name: "plain"}, {Name: "configured", Options: withOptions}})

	if got := db.Created(); len(got) != 2 || got[0] != "plain" || got[1] != "configured" {
		t.Fatalf("created = %v", got)
	}
	// A nil builder must not be given to the driver, it would panic.
	if got := db.CreateOptions("plain"); len(got) != 0 {
		t.Errorf("options of plain = %v", got)
	}
	if got := db.CreateOptions("configured"); len(got) != 1 {
		t.Errorf("options of configured = %v", got)
	}

	// A failure is only logged: the other collections are created.
	db.CreateCollectionErr = errBoom
	fns.CreateCollections(context.Background(), []CollectionToCreate{{Name: "a"}, {Name: "b"}})
	if got := db.Created(); len(got) != 4 {
		t.Errorf("created = %v", got)
	}
}

//nolint:paralleltest // changes log.Main
func TestCreateCollectionsAlreadyExisting(t *testing.T) {
	const message = "(NamespaceExists) namespace 'app.puzzleTags' already exists, but with different options: { uuid: UUID(\"1\") }, requested: { collation: { locale: \"fr\" } }"

	tests := []struct {
		name         string
		err          error
		wantLevel    slog.Level
		wantMessage  string
		wantFieldErr string
	}{
		{
			name:         "a collection with other options is a warning",
			err:          mongo.CommandError{Code: 48, Name: "NamespaceExists", Message: message},
			wantLevel:    slog.LevelWarn,
			wantMessage:  "mongoDB collection already exists with other options",
			wantFieldErr: "(NamespaceExists) " + message,
		},
		{
			name:         "a wrapped error of the server is a warning",
			err:          wrap(mongo.CommandError{Code: 48, Name: "NamespaceExists", Message: message}),
			wantLevel:    slog.LevelWarn,
			wantMessage:  "mongoDB collection already exists with other options",
			wantFieldErr: "context: (NamespaceExists) " + message,
		},
		{
			name:         "another error of the server is an error",
			err:          mongo.CommandError{Code: 13, Name: "Unauthorized", Message: "not authorized"},
			wantLevel:    slog.LevelError,
			wantMessage:  "create mongoDB collection",
			wantFieldErr: "(Unauthorized) not authorized",
		},
		{
			name:         "an error of the driver is an error",
			err:          errBoom,
			wantLevel:    slog.LevelError,
			wantMessage:  "create mongoDB collection",
			wantFieldErr: "boom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hook, restore := logtest.Replace(&log.Main, slog.LevelDebug)
			defer restore()

			fns, db := withMainSession(t)
			db.CreateCollectionErr = tt.err

			fns.CreateCollections(context.Background(), []CollectionToCreate{{Name: "puzzleTags"}, {Name: "other"}})

			// The other collections are created whatever the failure.
			if got := db.Created(); len(got) != 2 {
				t.Errorf("created = %v", got)
			}

			entries := hook.AllEntries()
			if len(entries) != 2 {
				t.Fatalf("entries = %v, want one per collection", entries)
			}
			for i, entry := range entries {
				if entry.Level != tt.wantLevel || entry.Message != tt.wantMessage {
					t.Errorf("entry %d = %v %q, want %v %q", i, entry.Level, entry.Message, tt.wantLevel, tt.wantMessage)
				}
				if entry.Data["error"] != tt.wantFieldErr {
					t.Errorf("entry %d error = %v, want %q", i, entry.Data["error"], tt.wantFieldErr)
				}
			}
			if got := entries[0].Data["collection"]; got != "puzzleTags" {
				t.Errorf("collection = %v", got)
			}
		})
	}
}

func TestRemoveCollections(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("drops the collection, with its indexes", func(t *testing.T) {
		t.Parallel()

		fns, db := withMainSession(t)
		fns.RemoveCollections(ctx, []string{"a", "b"})

		for _, name := range []string{"a", "b"} {
			if got := methods(db, name); len(got) != 1 || got[0] != "Drop" {
				t.Errorf("%s: calls = %v", name, got)
			}
			// Drop removes the indexes: a DropAll before it fails on a missing collection.
			if db.Coll(name).IndexView != nil {
				t.Errorf("%s: the indexes must not be dropped apart", name)
			}
		}
	})

	t.Run("a collection that does not exist is not an error", func(t *testing.T) {
		t.Parallel()

		fns, db := withMainSession(t)
		db.Coll("a").Err = mongo.CommandError{Code: 26, Message: "ns not found"}
		db.Coll("b").Err = errBoom

		fns.RemoveCollections(ctx, []string{"a", "b"})
		if len(methods(db, "a")) != 1 || len(methods(db, "b")) != 1 {
			t.Error("every collection must be processed")
		}
	})
}

//nolint:paralleltest // changes log.Main
func TestRemoveCollectionsLogs(t *testing.T) {
	hook, restore := logtest.Replace(&log.Main, slog.LevelDebug)
	defer restore()

	fns, db := withMainSession(t)
	db.Coll("missing").Err = mongo.CommandError{Code: errorCodeNamespaceNotFound, Message: "ns not found"}
	db.Coll("failing").Err = errBoom

	// A missing collection logs nothing, another failure is an error.
	fns.RemoveCollections(context.Background(), []string{"missing", "failing"})

	entries := hook.AllEntries()
	if len(entries) != 1 || entries[0].Level != slog.LevelError || entries[0].Data["collection"] != "failing" {
		t.Fatalf("entries = %v, want one error for failing", entries)
	}
	if db.Coll("missing").IndexView != nil {
		t.Error("no DropAll must be sent")
	}
}

func TestRemoveUnusedCollections(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	fns.RemoveUnusedCollections(context.Background())

	if len(db.Created()) != 0 {
		t.Errorf("created = %v", db.Created())
	}
}

func TestCreateAllCollections(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	fns.CreateAllCollections(context.Background())

	want := []string{
		model.AuditCollection, model.AuthTokenCollection, model.DeletedUserCollection, model.DisabledUserCollection, model.ForgotPasswordProcessCollection,
		model.IPLocationCollection, model.ProcessedMessageCollection, model.UpdatePropertyProcessCollection, model.UserCollection,
	}
	got := db.Created()
	if len(got) != len(want) {
		t.Fatalf("created = %v, want %v", got, want)
	}
	for i, name := range want {
		if got[i] != name {
			t.Errorf("created[%d] = %q, want %q", i, got[i], name)
		}
	}

	// The collections with text to compare use a collation.
	for _, name := range []string{model.DeletedUserCollection, model.DisabledUserCollection, model.UserCollection} {
		if len(db.CreateOptions(name)) != 1 {
			t.Errorf("%s: the collation is expected", name)
		}
	}
	if len(db.CreateOptions(model.AuthTokenCollection)) != 0 {
		t.Error("no options are expected for the auth tokens")
	}
}

// TestStartUpLoopsCanceled checks the loops of the start up tasks: a real failure is an error per call, the
// cancellation of the work is no log, and a done context stops them before any call.
//
//nolint:paralleltest // changes log.Main
func TestStartUpLoopsCanceled(t *testing.T) {
	index := mongo.IndexModel{}
	views := func(db *mock.Database, view func() *mock.IndexView) {
		db.Coll("a").IndexView, db.Coll("b").IndexView = view(), view()
	}

	tests := []struct {
		name    string
		fail    func(db *mock.Database, err error) // makes every call of run return err
		run     func(ctx context.Context, fns *Functions)
		message string // the error logged for a real failure
	}{
		{
			name: "create collections",
			fail: func(db *mock.Database, err error) { db.CreateCollectionErr = err },
			run: func(ctx context.Context, fns *Functions) {
				fns.CreateCollections(ctx, []CollectionToCreate{{Name: "a"}, {Name: "b"}})
			},
			message: "create mongoDB collection",
		},
		{
			name:    "remove collections",
			fail:    func(db *mock.Database, err error) { db.Coll("a").Err, db.Coll("b").Err = err, err },
			run:     func(ctx context.Context, fns *Functions) { fns.RemoveCollections(ctx, []string{"a", "b"}) },
			message: "delete mongoDB collection",
		},
		{
			name: "create indexes",
			fail: func(db *mock.Database, err error) {
				views(db, func() *mock.IndexView { return &mock.IndexView{Err: err} })
			},
			run: func(ctx context.Context, fns *Functions) {
				fns.CreateIndexes(ctx, []IndexToCreate{{Collection: "a", Index: index}, {Collection: "b", Index: index}})
			},
			message: "create mongoDB index",
		},
		{
			name: "list indexes",
			fail: func(db *mock.Database, err error) {
				views(db, func() *mock.IndexView { return &mock.IndexView{Err: err} })
			},
			run: func(ctx context.Context, fns *Functions) {
				fns.RemoveIndexes(ctx, []IndexToDelete{{Collection: "a", IndexName: "a_1"}, {Collection: "b", IndexName: "a_1"}})
			},
			message: "list mongoDB indexes",
		},
		{
			name: "remove indexes",
			fail: func(db *mock.Database, err error) {
				views(db, func() *mock.IndexView { return &mock.IndexView{Names: []string{"a_1"}, DropErr: err} })
			},
			run: func(ctx context.Context, fns *Functions) {
				fns.RemoveIndexes(ctx, []IndexToDelete{{Collection: "a", IndexName: "a_1"}, {Collection: "b", IndexName: "a_1"}})
			},
			message: "delete mongoDB index",
		},
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A real failure is an error per call.
			hook, restore := logtest.Replace(&log.Main, slog.LevelDebug)
			defer restore()

			fns, db := withMainSession(t)
			tt.fail(db, errBoom)
			tt.run(context.Background(), fns)
			entries := hook.AllEntries()
			if len(entries) != 2 {
				t.Fatalf("failure: entries = %v, want one error per call", entries)
			}
			for _, entry := range entries {
				if entry.Level != slog.LevelError || entry.Message != tt.message {
					t.Errorf("failure: entry = %v %q, want error %q", entry.Level, entry.Message, tt.message)
				}
			}

			// The cancellation of a call is not logged.
			hook.Reset()
			fns, db = withMainSession(t)
			tt.fail(db, wrap(context.Canceled))
			tt.run(context.Background(), fns)
			if entries := hook.AllEntries(); len(entries) != 0 {
				t.Errorf("canceled call: entries = %v, want none", entries)
			}

			// A done context sends nothing and logs nothing.
			hook.Reset()
			fns, db = withMainSession(t)
			tt.fail(db, errBoom)
			tt.run(canceled, fns)
			if entries := hook.AllEntries(); len(entries) != 0 {
				t.Errorf("done context: entries = %v, want none", entries)
			}
			sent := len(db.Created()) + len(methods(db, "a")) + len(methods(db, "b"))
			for _, name := range []string{"a", "b"} {
				if view := db.Coll(name).IndexView; view != nil {
					sent += len(view.Created) + len(view.Dropped)
				}
			}
			if sent != 0 {
				t.Errorf("done context: %d calls sent, want none", sent)
			}
		})
	}
}

func TestIsNotFound(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		code int
		want bool
	}{
		{"code of the server", mongo.CommandError{Code: 26}, 26, true},
		{"wrapped code of the server", wrap(mongo.CommandError{Code: 27}), 27, true},
		{"other code", mongo.CommandError{Code: 11000, Message: "duplicate"}, 26, false},
		{"message of the driver", errMessage("collection not found with name [a]"), 26, true},
		{"other error", errBoom, 26, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := IsNotFound(tt.err, tt.code, "collection not found with name [a]"); got != tt.want {
				t.Errorf("IsNotFound() = %v", got)
			}
		})
	}
}
