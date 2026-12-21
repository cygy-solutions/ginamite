package model

import (
	"errors"
	"reflect"
	"testing"

	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"
)

// account returns a document of the users with the identifiers, and its ID ending with the suffix.
func account(t *testing.T, suffix, username, email string) bson.M {
	t.Helper()

	id, err := bson.ObjectIDFromHex("00000000000000000000000" + suffix)
	if err != nil {
		t.Fatal(err)
	}

	return bson.M{"_id": id, "username": username, "privateInfos": bson.M{"email": email}}
}

func TestTrimIdentifiers(t *testing.T) {
	t.Parallel()

	// A clean account, a padded username (with a tab), a padded email address and a clean disabled account.
	clean := func(t *testing.T) *mock.Database {
		t.Helper()

		db := mock.NewDatabase("app")
		db.Coll(UserCollection).Docs = []any{
			account(t, "1", "alice", "alice@example.com"),
			account(t, "2", " bob\t", "bob@example.com"),
			account(t, "3", "carol", " carol@example.com "),
		}
		db.Coll(DisabledUserCollection).Docs = []any{account(t, "4", "dave", "dave@example.com")}

		return db
	}
	counts := []TrimCount{
		{Collection: UserCollection, Documents: 2, Usernames: 1, Emails: 1},
		{Collection: DisabledUserCollection},
	}

	t.Run("dry run", func(t *testing.T) {
		t.Parallel()

		db := clean(t)
		report, err := TrimIdentifiers(t.Context(), db, false)
		if err != nil || !reflect.DeepEqual(report, TrimReport{Counts: counts}) {
			t.Errorf("TrimIdentifiers() = %+v, %v, want %+v", report, err, counts)
		}
		for _, call := range db.Coll(UserCollection).Calls() {
			if call.Method != "Find" {
				t.Errorf("call = %+v, want only reads", call)
			}
		}
	})

	t.Run("apply", func(t *testing.T) {
		t.Parallel()

		db := clean(t)
		report, err := TrimIdentifiers(t.Context(), db, true)
		if err != nil || !reflect.DeepEqual(report, TrimReport{Counts: counts, Trimmed: 2}) {
			t.Errorf("TrimIdentifiers() = %+v, %v", report, err)
		}

		bob, carol := account(t, "2", "", "")["_id"], account(t, "3", "", "")["_id"]
		want := [][]any{
			{bson.M{"_id": bob, "username": " bob\t"}, bson.M{"$set": bson.M{"username": "bob"}}},
			{bson.M{"_id": carol, "privateInfos.email": " carol@example.com "}, bson.M{"$set": bson.M{"privateInfos.email": "carol@example.com"}}},
		}
		var got [][]any
		for _, call := range db.Coll(UserCollection).Calls() {
			if call.Method == "UpdateMany" {
				got = append(got, call.Args)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("updates = %v, want %v", got, want)
		}
		if calls := db.Coll(DisabledUserCollection).Calls(); len(calls) != 1 {
			t.Errorf("disabled users calls = %+v, want only the read", calls)
		}
	})

	t.Run("conflicts", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		db.Coll(UserCollection).Docs = []any{
			account(t, "1", " bob", "bob@example.com"),
			account(t, "2", "erin ", "  "),
			account(t, "3", " erin", "erin@example.com"),
			account(t, "5", "frank", "frank@example.com"),
			// The collections ignore the case and the accents (collation fr, strength 1).
			account(t, "7", " Gina", "gina@example.com"),
			account(t, "8", "gina", "gina2@example.com"),
			account(t, "9", "hélène ", "helene@example.com"),
		}
		// Only the conflicts made by the trim are reported: the existing duplicate frank is left as it is.
		db.Coll(DisabledUserCollection).Docs = []any{
			account(t, "4", "bob", "bob2@example.com"),
			account(t, "6", "frank", "frank@example.com"),
			account(t, "a", "Helene", "HELENE@example.com "),
		}

		report, err := TrimIdentifiers(t.Context(), db, true)
		want := []string{
			"privateInfos.email of users/000000000000000000000002: only spaces",
			"privateInfos.email of users/000000000000000000000009, disabledUsers/00000000000000000000000a: equal once trimmed",
			"username of users/000000000000000000000001, disabledUsers/000000000000000000000004: equal once trimmed",
			"username of users/000000000000000000000002, users/000000000000000000000003: equal once trimmed",
			"username of users/000000000000000000000007, users/000000000000000000000008: equal once trimmed",
			"username of users/000000000000000000000009, disabledUsers/00000000000000000000000a: equal once trimmed",
		}
		if err != nil || !reflect.DeepEqual(report.Conflicts, want) || report.Trimmed != 0 {
			t.Errorf("TrimIdentifiers() = %+v, %v, want the conflicts %q", report, err, want)
		}
		for _, call := range db.Coll(UserCollection).Calls() {
			if call.Method != "Find" {
				t.Errorf("call = %+v, want nothing written", call)
			}
		}
	})

	t.Run("read error", func(t *testing.T) {
		t.Parallel()

		db := clean(t)
		db.Coll(DisabledUserCollection).Errs = map[string]error{"Find": errBoom}
		if _, err := TrimIdentifiers(t.Context(), db, true); !errors.Is(err, errBoom) {
			t.Errorf("TrimIdentifiers() = %v, want %v", err, errBoom)
		}
	})

	t.Run("write error", func(t *testing.T) {
		t.Parallel()

		db := clean(t)
		db.Coll(UserCollection).Errs = map[string]error{"UpdateMany": errBoom}
		if _, err := TrimIdentifiers(t.Context(), db, true); !errors.Is(err, errBoom) {
			t.Errorf("TrimIdentifiers() = %v, want %v", err, errBoom)
		}
	})
}
