package model

import (
	"context"
	"errors"
	"testing"

	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestUser_Updates(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	user := NewUser()
	_ = user.SetID(hex)
	user.PublicInfos.Image = testImage()

	tests := []struct {
		name string
		call func(db *mock.Database) error
		want any
	}{
		// The updates of the email address keep a legacy account (valid address, "verified" unset) confirmed: "verified"
		// is computed from the address as it was, in the same write.
		{"UpdateAllInformations", func(db *mock.Database) error {
			return user.UpdateAllInformations(ctx, "John", "Doe", "j@example.com", false, db)
		}, []bson.M{{"$set": bson.M{
			"verified":                  bson.M{"$or": []any{"$verified", "$privateInfos.isEmailValid"}},
			"privateInfos.firstName":    bson.M{"$literal": "John"},
			"privateInfos.lastName":     bson.M{"$literal": "Doe"},
			"privateInfos.email":        bson.M{"$literal": "j@example.com"},
			"privateInfos.isEmailValid": bson.M{"$literal": false},
		}}}},
		{
			"UpdateInfos", func(db *mock.Database) error { return user.UpdateInfos(ctx, "John", "Doe", db) },
			bson.M{"$set": bson.M{"privateInfos.firstName": "John", "privateInfos.lastName": "Doe"}},
		},
		{
			"UpdateSettings", func(db *mock.Database) error { return user.UpdateSettings(ctx, "FR-fr", "Europe/Paris", db) },
			bson.M{"$set": bson.M{"settings.locale": "fr-fr", "settings.timezone": "Europe/Paris"}},
		},
		{
			"UpdatePublicProfile", func(db *mock.Database) error { return user.UpdatePublicProfile(ctx, "FR", "bonjour", db) },
			bson.M{"$set": bson.M{"publicInfos.description.fr": "bonjour"}},
		},
		{
			"UpdateSocialNetworks", func(db *mock.Database) error { return user.UpdateSocialNetworks(ctx, "fb", "tw", "ig", db) },
			bson.M{"$set": bson.M{"publicInfos.facebook": "fb", "publicInfos.twitter": "tw", "publicInfos.instagram": "ig"}},
		},
		{
			"AcceptVersionOfTerms", func(db *mock.Database) error { return user.AcceptVersionOfTerms(ctx, "v3", db) },
			bson.M{"$set": bson.M{"versionOfTermsAccepted": "v3"}},
		},
		{
			"UpdatePassword already encrypted", func(db *mock.Database) error { return user.UpdatePassword(ctx, "hash", true, db) },
			bson.M{"$set": bson.M{"identificationMethods.password": "hash"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			if err := tt.call(db); err != nil {
				t.Fatal(err)
			}
			checkUpdate(t, db, UserCollection, id, tt.want)
		})
	}
}

// The hash of a new password waits for its turn within the context of the request: nothing is saved once it ended.
func TestUser_UpdatePassword_ContextDone(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	db := mock.NewDatabase("app")
	user := User{ID: bson.NewObjectID()}

	if err := user.UpdatePassword(ctx, "Password1", false, db); !errors.Is(err, authentication.ErrBusy) {
		t.Errorf("error = %v, want ErrBusy", err)
	}
	if calls := db.Coll(UserCollection).Calls(); len(calls) != 0 {
		t.Errorf("calls = %v, want none", calls)
	}
}

func TestUser_UpdatePassword(t *testing.T) {
	t.Parallel()

	_, hex := savedID()
	user := NewUser()
	_ = user.SetID(hex)

	db := mock.NewDatabase("app")
	if err := user.UpdatePassword(context.Background(), "Password1", false, db); err != nil {
		t.Fatal(err)
	}

	stored := lastCall(db, UserCollection).Args[1].(bson.M)["$set"].(bson.M)["identificationMethods.password"].(string)
	if stored == "Password1" || !authentication.ComparePassword("Password1", stored) {
		t.Errorf("the password must be stored encrypted, got %q", stored)
	}
}

func TestUser_UpdateEmailAddress(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	user := NewUser()
	_ = user.SetID(hex)

	// A legacy account (valid address, "verified" unset) stays confirmed: "verified" is copied in the same write.
	db := mock.NewDatabase("app")
	if err := user.UpdateEmailAddress(ctx, "john@example.com", "new@example.com", db); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, UserCollection, "UpdateMany",
		bson.M{"_id": id, "privateInfos.email": "john@example.com"},
		[]bson.M{{"$set": bson.M{
			"verified":                  bson.M{"$or": []any{"$verified", "$privateInfos.isEmailValid"}},
			"privateInfos.email":        bson.M{"$literal": "new@example.com"},
			"privateInfos.isEmailValid": bson.M{"$literal": true},
		}}, {"$unset": "registrationInfos.email"}})

	db.Coll(UserCollection).UpdateResult = &mongo.UpdateResult{}
	if err := user.UpdateEmailAddress(ctx, "john@example.com", "new@example.com", db); !IsNotFound(err) {
		t.Errorf("err = %v, want a not found error when the address is not the former one", err)
	}
}

func TestUser_SetEmailAddressValid(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	user := NewUser()
	_ = user.SetID(hex)

	db := mock.NewDatabase("app")
	if err := user.SetEmailAddressValid(ctx, "john@example.com", db); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, UserCollection, "UpdateMany",
		bson.M{"_id": id, "privateInfos.email": "john@example.com"},
		bson.M{"$set": bson.M{"privateInfos.isEmailValid": true}, "$unset": bson.M{"registrationInfos.email": ""}})

	db.Coll(UserCollection).UpdateResult = &mongo.UpdateResult{}
	if err := user.SetEmailAddressValid(ctx, "john@example.com", db); !IsNotFound(err) {
		t.Errorf("err = %v, want a not found error when the address is another one", err)
	}
}

func TestUser_ReplaceEncryptedPassword(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	user := NewUser()
	_ = user.SetID(hex)

	db := mock.NewDatabase("app")
	if err := user.ReplaceEncryptedPassword(ctx, "former", "new", db); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, UserCollection, "UpdateMany",
		bson.M{"_id": id, "identificationMethods.password": "former"},
		bson.M{"$set": bson.M{"identificationMethods.password": "new"}})

	db.Coll(UserCollection).UpdateResult = &mongo.UpdateResult{}
	if err := user.ReplaceEncryptedPassword(ctx, "former", "new", db); !IsNotFound(err) {
		t.Errorf("err = %v, want a not found error when the password is another one", err)
	}

	db.Coll(UserCollection).Err = errBoom
	if err := user.ReplaceEncryptedPassword(ctx, "former", "new", db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want the failure", err)
	}
}

func TestUser_UpdateImage(t *testing.T) {
	t.Parallel()

	id, hex := savedID()
	user := NewUser()
	_ = user.SetID(hex)
	user.PublicInfos.Image = testImage()
	user.PublicInfos.Image.Full.Size1x.Path = "/images/full1.png"

	db := mock.NewDatabase("app")
	if err := user.UpdateImage(context.Background(), db); err != nil {
		t.Fatal(err)
	}

	call := lastCall(db, UserCollection)
	if call.Args[0] != id {
		t.Fatalf("call = %+v", call)
	}

	set := call.Args[1].(bson.M)["$set"].(bson.M)
	if len(set) != 12 || set["publicInfos.image.full.size1x.path"] != "/images/full1.png" || set["publicInfos.image.full.size1x.url"] != "full1" ||
		set["publicInfos.image.small.size2x.url"] != "small2" || set["publicInfos.image.thumb.size1x.url"] != "thumb1" {
		t.Errorf("set = %v", set)
	}
}
