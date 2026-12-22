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

func TestTrimIdentifiersWithoutConflict(t *testing.T) {
	t.Parallel()

	// updates returns the updates received by both collections.
	updates := func(db *mock.Database) [][]any {
		var got [][]any
		for _, collection := range []string{UserCollection, DisabledUserCollection} {
			for _, call := range db.Coll(collection).Calls() {
				if call.Method == "UpdateMany" {
					got = append(got, call.Args)
				}
			}
		}

		return got
	}
	id := func(suffix string) any { return account(t, suffix, "", "")["_id"] }
	left := func(field, collection, suffix string) LeftIdentifier {
		return LeftIdentifier{Field: field, Document: collection + "/00000000000000000000000" + suffix}
	}

	conflicts := func() *mock.Database {
		db := mock.NewDatabase("app")
		db.Coll(UserCollection).Docs = []any{
			account(t, "1", "anna", "anna@example.com"),
			account(t, "2", " Änna", "anna2@example.com"),  // the username of 1, a clean email address
			account(t, "3", "anna ", " anna3@example.com"), // the username of 1, an email address to trim
			account(t, "4", "bea", "Anna@example.com "),    // the email address of 1, a clean username
			account(t, "5", " bea", " anna2@example.com"),  // the username of 4 and the email address of 2
			account(t, "6", "   ", "carl@example.com"),     // only spaces
			account(t, "7", " dora", "dora1@example.com"),  // equal to 8 once trimmed
			account(t, "8", "dora ", "dora2@example.com"),
			account(t, "9", " emil", " emil@example.com"), // the username of the disabled a, an email address to trim
			account(t, "b", " fred ", " fred@example.com\t"),
		}
		db.Coll(DisabledUserCollection).Docs = []any{
			account(t, "a", "Émil", "emil2@example.com"),
			account(t, "c", "gina ", "gina@example.com"),
		}

		return db
	}
	wantLeft := []LeftIdentifier{
		left("privateInfos.email", UserCollection, "4"),
		left("privateInfos.email", UserCollection, "5"),
		left("username", UserCollection, "2"),
		left("username", UserCollection, "3"),
		left("username", UserCollection, "5"),
		left("username", UserCollection, "6"),
		left("username", UserCollection, "7"),
		left("username", UserCollection, "8"),
		left("username", UserCollection, "9"),
	}

	for _, apply := range []bool{false, true} {
		t.Run(map[bool]string{false: "dry run", true: "apply"}[apply], func(t *testing.T) {
			t.Parallel()

			var want [][]any
			if apply {
				want = [][]any{
					{bson.M{"_id": id("3"), "privateInfos.email": " anna3@example.com"}, bson.M{"$set": bson.M{"privateInfos.email": "anna3@example.com"}}},
					{bson.M{"_id": id("9"), "privateInfos.email": " emil@example.com"}, bson.M{"$set": bson.M{"privateInfos.email": "emil@example.com"}}},
					{
						bson.M{"_id": id("b"), "username": " fred ", "privateInfos.email": " fred@example.com\t"},
						bson.M{"$set": bson.M{"username": "fred", "privateInfos.email": "fred@example.com"}},
					},
					{bson.M{"_id": id("c"), "username": "gina "}, bson.M{"$set": bson.M{"username": "gina"}}},
				}
			}

			db := conflicts()
			report, err := TrimIdentifiersWithoutConflict(t.Context(), db, apply)
			if err != nil || report.ToTrim != 4 || report.Trimmed != int64(len(want)) || report.LeftDocuments() != 8 {
				t.Errorf("TrimIdentifiersWithoutConflict() = %+v, %v, want 4 documents to trim, %d trimmed and 8 left", report, err, len(want))
			}
			if !reflect.DeepEqual(report.Left, wantLeft) {
				t.Errorf("left = %v, want %v", report.Left, wantLeft)
			}
			if got := updates(db); !reflect.DeepEqual(got, want) {
				t.Errorf("updates = %v, want %v", got, want)
			}
		})
	}

	t.Run("username equal to an email address", func(t *testing.T) {
		t.Parallel()

		usernames := func() *mock.Database {
			db := mock.NewDatabase("app")
			db.Coll(UserCollection).Docs = []any{
				account(t, "1", "Anna@example.com ", "anna1@example.com"), // the email address of 2
				account(t, "2", "anna", "anna@example.com"),
				account(t, "3", " bea@example.com", "bea@example.com"),    // its own email address
				account(t, "4", " carl@example.com", "carl4@example.com"), // the email address of 5 once trimmed
				account(t, "5", "carl", " carl@example.com "),
				account(t, "6", " dora@example.com", "dora6@example.com"),  // the email address of the disabled 7
				account(t, "8", " emil@example.com", " emil@example.com "), // its own email address, both to trim
				account(t, "9", "fred@example.com", "fred9@example.com"),
				account(t, "b", "fred", " fred@example.com"), // an email address equal to the username of 9 is trimmed
			}
			db.Coll(DisabledUserCollection).Docs = []any{account(t, "7", "dora", "dora@example.com")}

			return db
		}

		db := usernames()
		report, err := TrimIdentifiersWithoutConflict(t.Context(), db, true)
		wantLeft := []LeftIdentifier{
			left("username", UserCollection, "1"),
			left("username", UserCollection, "4"),
			left("username", UserCollection, "6"),
		}
		if err != nil || report.ToTrim != 4 || report.Trimmed != 4 || !reflect.DeepEqual(report.Left, wantLeft) {
			t.Errorf("TrimIdentifiersWithoutConflict() = %+v, %v, want 4 documents trimmed and %v left", report, err, wantLeft)
		}
		want := [][]any{
			{bson.M{"_id": id("3"), "username": " bea@example.com"}, bson.M{"$set": bson.M{"username": "bea@example.com"}}},
			{bson.M{"_id": id("5"), "privateInfos.email": " carl@example.com "}, bson.M{"$set": bson.M{"privateInfos.email": "carl@example.com"}}},
			{
				bson.M{"_id": id("8"), "username": " emil@example.com", "privateInfos.email": " emil@example.com "},
				bson.M{"$set": bson.M{"username": "emil@example.com", "privateInfos.email": "emil@example.com"}},
			},
			{bson.M{"_id": id("b"), "privateInfos.email": " fred@example.com"}, bson.M{"$set": bson.M{"privateInfos.email": "fred@example.com"}}},
		}
		if got := updates(db); !reflect.DeepEqual(got, want) {
			t.Errorf("updates = %v, want %v", got, want)
		}

		// Unchanged without the option.
		if report, err := TrimIdentifiers(t.Context(), usernames(), true); err != nil || report.Trimmed != 7 || report.Conflicts != nil || report.Left != nil {
			t.Errorf("TrimIdentifiers() = %+v, %v, want 7 documents trimmed", report, err)
		}
	})

	t.Run("value taken after the read", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		db.Coll(UserCollection).Docs = []any{account(t, "1", " anna", "anna@example.com")}
		db.Coll(DisabledUserCollection).Count = 1
		report, err := TrimIdentifiersWithoutConflict(t.Context(), db, true)
		if want := []LeftIdentifier{left("username", UserCollection, "1")}; err != nil || report.Trimmed != 0 || !reflect.DeepEqual(report.Left, want) {
			t.Errorf("TrimIdentifiersWithoutConflict() = %+v, %v, want the username left", report, err)
		}
		if got := updates(db); got != nil {
			t.Errorf("updates = %v, want none", got)
		}
		want := bson.M{"$or": []bson.M{{"username": "anna"}, {"privateInfos.email": "anna"}}, "_id": bson.M{"$ne": id("1")}}
		if got := db.Coll(DisabledUserCollection).LastCall().Args[0]; !reflect.DeepEqual(got, want) {
			t.Errorf("filter = %v, want %v", got, want)
		}
	})

	t.Run("check error", func(t *testing.T) {
		t.Parallel()

		db := conflicts()
		db.Coll(UserCollection).Errs = map[string]error{"CountDocuments": errBoom}
		if _, err := TrimIdentifiersWithoutConflict(t.Context(), db, true); !errors.Is(err, errBoom) || updates(db) != nil {
			t.Errorf("TrimIdentifiersWithoutConflict() = %v, updates = %v, want %v and nothing written", err, updates(db), errBoom)
		}
	})
}
