package functions

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/api/route/mail"
	"github.com/cygy-solutions/ginamite/common/texts"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"
)

// newUsers returns the storage of the users working on the database, with the default settings.
func newUsers(db *mock.Database) *Users {
	return NewUsers(func() store.Database { return db }, model.DefaultSettings)
}

func TestUsers_GetUsersForAdmin(t *testing.T) {
	t.Parallel()

	db := mock.NewDatabase("app")
	db.Coll(model.UserCollection).Docs = []any{model.User{Username: "a"}}
	db.Coll(model.DisabledUserCollection).Docs = []any{model.DisabledUser{Username: "b"}}
	users := newUsers(db)

	enabled, err := users.GetEnabledUsersForAdmin(ctx)
	if got, ok := enabled.([]model.AdminUser); err != nil || !ok || len(got) != 1 || got[0].Username != "a" {
		t.Errorf("enabled users = %+v, %v", enabled, err)
	}

	disabled, err := users.GetDisabledUsersForAdmin(ctx)
	if got, ok := disabled.([]model.AdminDisabledUser); err != nil || !ok || len(got) != 1 || got[0].Username != "b" {
		t.Errorf("disabled users = %+v, %v", disabled, err)
	}
}

var _ mail.Storage = (*Users)(nil)

func TestUsers_MarkEmailAddressUndeliverable(t *testing.T) {
	t.Parallel()

	db := mock.NewDatabase("app")
	id := bson.NewObjectID()
	db.Coll(model.UserCollection).One = mock.Result{Value: bson.M{"_id": id}}

	got, err := newUsers(db).MarkEmailAddressUndeliverable(ctx, "john@example.com")
	if err != nil || len(got) != 1 || got[0] != id.Hex() {
		t.Errorf("MarkEmailAddressUndeliverable() = %v, %v, want the ID of the user", got, err)
	}
}

func TestUsers_UpdateDescriptionByAdmin_MaxLength(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	settings := model.DefaultSettings()
	settings.UserMaxDescriptionLength = 10
	users := NewUsers(func() store.Database { return db }, func() model.Settings { return settings })

	err := users.UpdateDescriptionByAdmin(ctx, id.Hex(), "fr", strings.Repeat("é", 11))
	if !errors.Is(err, texts.TooLongError{MaxLength: 10}) {
		t.Errorf("error = %v, want the maximum length", err)
	}
	if got := calls(db, model.UserCollection); len(got) != 0 {
		t.Errorf("calls = %v, want none", got)
	}

	longest := strings.Repeat("é", 10)
	if err := users.UpdateDescriptionByAdmin(ctx, id.Hex(), "fr", longest); err != nil {
		t.Fatal(err)
	}
	checkUpdate(t, db, model.UserCollection, id, bson.M{"$set": bson.M{"publicInfos.description.fr": longest}})
}

func TestUsers_UpdatesByAdmin(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()

	tests := []struct {
		name string
		call func(users *Users, userID string) error
		want any
	}{
		{
			"UpdateDescriptionByAdmin", func(users *Users, userID string) error {
				return users.UpdateDescriptionByAdmin(ctx, userID, "FR", "bonjour")
			},
			bson.M{"$set": bson.M{"publicInfos.description.fr": "bonjour"}},
		},
		{
			"UpdateSocialByAdmin", func(users *Users, userID string) error {
				return users.UpdateSocialByAdmin(ctx, userID, "fb", "tw", "ig")
			},
			bson.M{"$set": bson.M{"publicInfos.facebook": "fb", "publicInfos.twitter": "tw", "publicInfos.instagram": "ig"}},
		},
		{
			"UpdateSettingsByAdmin", func(users *Users, userID string) error {
				return users.UpdateSettingsByAdmin(ctx, userID, "fr-FR", "Europe/Paris")
			},
			bson.M{"$set": bson.M{"settings.locale": "fr-fr", "settings.timezone": "Europe/Paris"}},
		},
		{
			"UpdateNotificationsByAdmin", func(users *Users, userID string) error {
				return users.UpdateNotificationsByAdmin(ctx, userID, []string{"a"})
			},
			bson.M{"$set": bson.M{"notifications": []string{"a"}}},
		},
		{
			// The email address is left as it is: only "verified" is set.
			"ConfirmUserByAdmin", func(users *Users, userID string) error {
				return users.ConfirmUserByAdmin(ctx, userID)
			},
			bson.M{"$set": bson.M{"verified": true}, "$unset": bson.M{"registrationInfos.source": "", "registrationInfos.device": "", "registrationInfos.method": "", "registrationInfos.email": "", "registrationInfos.code": "", "registrationInfos.codeAttempts": ""}},
		},
		{
			"RemoveAbilitiesFromUser", func(users *Users, userID string) error {
				return users.RemoveAbilitiesFromUser(ctx, userID, []string{"a"})
			},
			bson.M{"$pullAll": bson.M{"abilities": []string{"a"}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			users := newUsers(db)

			if err := tt.call(users, id.Hex()); err != nil {
				t.Fatal(err)
			}
			checkUpdate(t, db, model.UserCollection, id, tt.want)

			if err := tt.call(users, "nope"); err == nil {
				t.Error("an invalid user ID must be rejected")
			}
		})
	}
}

// Another email address deletes the pending requests of the user, before the informations are saved.
func TestUsers_UpdateInformationsByAdmin(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	newDB := func() *mock.Database {
		db := mock.NewDatabase("app")
		db.Coll(model.UserCollection).One = mock.Result{Value: bson.M{"_id": id, "privateInfos": bson.M{"email": "john@example.com"}}}

		return db
	}

	for emailAddress, wantCalls := range map[string]map[string][]string{
		"john@example.com": nil,
		"new@example.com": {
			model.UpdatePropertyProcessCollection: {"DeleteMany", "DeleteMany"}, model.ForgotPasswordProcessCollection: {"DeleteMany"},
		},
	} {
		db := newDB()
		if err := newUsers(db).UpdateInformationsByAdmin(ctx, id.Hex(), "John", "Doe", emailAddress, true); err != nil {
			t.Fatal(err)
		}
		for _, collection := range []string{model.UpdatePropertyProcessCollection, model.ForgotPasswordProcessCollection} {
			if got := calls(db, collection); !slices.Equal(got, wantCalls[collection]) {
				t.Errorf("%s: calls on %s = %v, want %v", emailAddress, collection, got, wantCalls[collection])
			}
		}
		checkUpdate(t, db, model.UserCollection, id, []bson.M{{"$set": bson.M{
			"verified":                  bson.M{"$or": []any{"$verified", "$privateInfos.isEmailValid"}},
			"privateInfos.firstName":    bson.M{"$literal": "John"},
			"privateInfos.lastName":     bson.M{"$literal": "Doe"},
			"privateInfos.email":        bson.M{"$literal": emailAddress},
			"privateInfos.isEmailValid": bson.M{"$literal": true},
		}}})
	}

	for _, collection := range []string{model.UpdatePropertyProcessCollection, model.ForgotPasswordProcessCollection} {
		db := newDB()
		db.Coll(collection).Err = errBoom
		if err := newUsers(db).UpdateInformationsByAdmin(ctx, id.Hex(), "John", "Doe", "new@example.com", true); err == nil {
			t.Errorf("%s: a failure to delete the pending requests must be reported", collection)
		}
		if slices.Contains(calls(db, model.UserCollection), "UpdateByID") {
			t.Errorf("%s: the informations are saved though the requests are not deleted", collection)
		}
	}

	for _, userID := range []string{"nope", bson.NewObjectID().Hex()} {
		if err := newUsers(mock.NewDatabase("app")).UpdateInformationsByAdmin(ctx, userID, "John", "Doe", "new@example.com", true); err == nil {
			t.Errorf("%s: an unknown user must be reported", userID)
		}
	}
}

func TestUsers_UpdatePasswordByAdmin(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	users := newUsers(db)

	if err := users.UpdatePasswordByAdmin(ctx, id.Hex(), "Password1"); err != nil {
		t.Fatal(err)
	}
	stored := db.Coll(model.UserCollection).LastCall().Args[1].(bson.M)["$set"].(bson.M)["identificationMethods.password"]
	if stored == "Password1" {
		t.Error("the password must be encrypted")
	}

	if err := users.UpdatePasswordByAdmin(ctx, "nope", "Password1"); err == nil {
		t.Error("an invalid user ID must be rejected")
	}
}

func TestUsers_Abilities(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	settings := model.DefaultSettings()
	settings.AllUserAbilities = []string{"read", "write"}
	users := NewUsers(func() store.Database { return db }, func() model.Settings { return settings })

	if err := users.SetAbilitiesToUser(ctx, id.Hex(), []string{"read", "root"}); err != nil {
		t.Fatal(err)
	}
	checkUpdate(t, db, model.UserCollection, id, bson.M{"$set": bson.M{"abilities": []string{"read"}}})

	if err := users.AddAbilitiesToUser(ctx, id.Hex(), []string{"write", "root"}); err != nil {
		t.Fatal(err)
	}
	checkUpdate(t, db, model.UserCollection, id, bson.M{"$addToSet": bson.M{"abilities": bson.M{"$each": []string{"write"}}}})

	if users.SetAbilitiesToUser(ctx, "nope", nil) == nil || users.AddAbilitiesToUser(ctx, "nope", nil) == nil {
		t.Error("an invalid user ID must be rejected")
	}
}

func TestUsers_GetTokensForAdmin(t *testing.T) {
	t.Parallel()

	userID := bson.NewObjectID()
	db := mock.NewDatabase("app")
	db.Coll(model.AuthTokenCollection).Docs = []any{model.AuthToken{Source: "web", UserID: userID}, model.AuthToken{Source: "mobile", UserID: userID}}
	users := newUsers(db)

	got, err := users.GetTokensForAdmin(ctx, userID.Hex())
	tokens, ok := got.([]*model.AdminAuthToken)
	if err != nil || !ok || len(tokens) != 2 || tokens[0].Source != "web" || tokens[1].Source != "mobile" {
		t.Errorf("got %+v, %v", got, err)
	}

	if _, err := users.GetTokensForAdmin(ctx, "nope"); err == nil {
		t.Error("an invalid user ID must be rejected")
	}
}

func TestUsers_DeleteTokenByIDByAdmin(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")

	if err := newUsers(db).DeleteTokenByIDByAdmin(ctx, id.Hex()); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, model.AuthTokenCollection, "DeleteOne", bson.D{{Key: "_id", Value: id}})
}

func TestUsers_UserAbilities(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id := bson.NewObjectID()

	db := mock.NewDatabase("app")
	db.Coll(model.UserCollection).One = mock.Result{Value: bson.M{"_id": id, "isAdmin": true, "abilities": []string{"a"}, "versionOfTermsAccepted": "v2"}}
	isAdmin, abilities, err := newUsers(db).Abilities(ctx, id.Hex())
	if err != nil || !isAdmin || len(abilities) != 1 || abilities[0] != "a" {
		t.Errorf("got %v, %v, %v", isAdmin, abilities, err)
	}

	// An unknown user has no right.
	if isAdmin, abilities, err := newUsers(mock.NewDatabase("app")).Abilities(ctx, id.Hex()); err != nil || isAdmin || abilities != nil {
		t.Errorf("unknown user: got %v, %v, %v", isAdmin, abilities, err)
	}

	// The failure of the database is reported.
	failing := mock.NewDatabase("app")
	failing.Coll(model.UserCollection).Err = errBoom
	if _, _, err := newUsers(failing).Abilities(ctx, id.Hex()); !errors.Is(err, errBoom) {
		t.Errorf("error = %v, want the error of the database", err)
	}
}
