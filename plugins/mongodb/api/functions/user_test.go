package functions

import (
	"context"
	"errors"
	"testing"

	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"
)

func userDocument(id bson.ObjectID) bson.M {
	return bson.M{
		"_id": id, "username": "john", "privateKey": "key",
		"privateInfos":          bson.M{"email": "j@example.com", "isEmailValid": true},
		"settings":              bson.M{"locale": "fr"},
		"identificationMethods": bson.M{"password": "hash"},
	}
}

func TestGetUserDetailsByIdentifier(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()

	tests := []struct {
		identifier string
		filter     bson.M
	}{
		{"j@example.com", bson.M{"privateInfos.email": "j@example.com"}},
		{"john", bson.M{"username": "john"}},
	}
	for _, tt := range tests {
		t.Run(tt.identifier, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			db.Coll(model.UserCollection).One = mock.Result{Value: userDocument(id)}
			c, a := context.Background(), accountsOn(db)

			user, err := a.GetUserDetailsByIdentifier(c, tt.identifier)
			if err != nil || user.ID != id.Hex() || user.Username != "john" || user.EmailAddress != "j@example.com" {
				t.Errorf("got %+v, %v", user, err)
			}
			checkCall(t, db, model.UserCollection, "FindOne", tt.filter)
		})
	}

	c, a := context.Background(), accountsOn(mock.NewDatabase("app"))
	if _, err := a.GetUserDetailsByIdentifier(c, "nobody"); err == nil {
		t.Error("an unknown user must be reported")
	}
}

func TestGetEncryptedPasswordByUserID(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	db.Coll(model.UserCollection).One = mock.Result{Value: userDocument(id)}
	c, a := context.Background(), accountsOn(db)

	if password, err := a.GetEncryptedPasswordByUserID(c, id.Hex()); err != nil || password != "hash" {
		t.Errorf("got %q, %v, want the encrypted password", password, err)
	}

	a = accountsOn(mock.NewDatabase("app"))
	if _, err := a.GetEncryptedPasswordByUserID(c, id.Hex()); err == nil {
		t.Error("an unknown user must be reported")
	}
	if _, err := a.GetEncryptedPasswordByUserID(c, "nope"); err == nil {
		t.Error("an invalid user ID must be reported")
	}
}

func TestGetUserDetailsByID(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()

	t.Run("from the database", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		db.Coll(model.UserCollection).One = mock.Result{Value: userDocument(id)}
		c, a := context.Background(), accountsOn(db)

		user, err := a.GetUserDetailsByID(c, id.Hex())
		if err != nil || user.Username != "john" {
			t.Errorf("got %+v, %v", user, err)
		}
	})

	t.Run("errors", func(t *testing.T) {
		t.Parallel()

		c, a := context.Background(), accountsOn(mock.NewDatabase("app"))
		if _, err := a.GetUserDetailsByID(c, "nope"); err == nil {
			t.Error("an invalid ID must be rejected")
		}
		if _, err := a.GetUserDetailsByID(c, id.Hex()); err == nil {
			t.Error("an unknown user must be reported")
		}
	})
}

func TestGetUserDetailsBySocialNetworkID(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()

	tests := []struct {
		name   string
		call   func(a *Accounts, c context.Context) (authentication.User, error)
		filter bson.M
	}{
		{"facebook", func(a *Accounts, c context.Context) (authentication.User, error) {
			return a.GetUserDetailsByFacebookUserID(c, "10157123")
		}, bson.M{"identificationMethods.facebook.userId": "10157123"}},
		{"google", func(a *Accounts, c context.Context) (authentication.User, error) {
			return a.GetUserDetailsByGoogleUserID(c, "11800")
		}, bson.M{"identificationMethods.google.userId": "11800"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			db.Coll(model.UserCollection).One = mock.Result{Value: userDocument(id)}
			c, a := context.Background(), accountsOn(db)

			if user, err := tt.call(a, c); err != nil || user.ID != id.Hex() || user.Username != "john" {
				t.Errorf("got %+v, %v", user, err)
			}
			checkCall(t, db, model.UserCollection, "FindOne", tt.filter)

			// An unknown user is an empty user, not one with the zero ObjectID, which the login would take for a saved
			// user and refuse as not confirmed instead of looking it up by email address.
			if user, err := tt.call(accountsOn(mock.NewDatabase("app")), c); !commonErrors.IsNotFound(err) || user != (authentication.User{}) {
				t.Errorf("unknown user: got %+v, %v, want an empty user and a not found error", user, err)
			}

			db.Coll(model.UserCollection).Err = errBoom
			if user, err := tt.call(a, c); !errors.Is(err, errBoom) || user != (authentication.User{}) {
				t.Errorf("got %+v, %v, want an empty user and the error", user, err)
			}
		})
	}
}

func TestGetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	db.Coll(model.UserCollection).One = mock.Result{Value: userDocument(id)}
	c, a := context.Background(), accountsOn(db)

	user, password, err := a.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser(c, "john")
	if err != nil || user.ID != id.Hex() || password != "hash" {
		t.Errorf("got %+v, %q, %v", user, password, err)
	}
	// The document is the one of a legacy account (valid email address, no "verified"): it is confirmed, so it logs in.
	if !user.Confirmed {
		t.Error("a legacy account with a valid email address is not confirmed")
	}

	// An account not confirmed, whose email address is not valid, is not.
	document := userDocument(id)
	document["privateInfos"] = bson.M{"email": "j@example.com", "isEmailValid": false}
	db.Coll(model.UserCollection).One = mock.Result{Value: document}
	if user, _, err := a.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser(c, "john"); err != nil || user.Confirmed {
		t.Errorf("an account not confirmed: got %+v, %v", user, err)
	}

	a = accountsOn(mock.NewDatabase("app"))
	if _, _, err := a.GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser(c, "nobody"); !commonErrors.IsNotFound(err) {
		t.Errorf("err = %v", err)
	}
}

func TestDeleteUserByID(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	c, a := context.Background(), accountsOn(db)

	if err := a.DeleteUserByID(c, id.Hex()); err != nil {
		t.Fatal(err)
	}

	// The deletion is recorded before the user is deleted.
	deleted := db.Coll(model.DeletedUserCollection).LastCall().Args[0].(*model.DeletedUser)
	if deleted.UserID != id {
		t.Errorf("deleted user = %+v", deleted)
	}
	checkCall(t, db, model.UserCollection, "DeleteOne", bson.D{{Key: "_id", Value: id}})

	if err := a.DeleteUserByID(c, "nope"); err == nil {
		t.Error("an invalid ID must be rejected")
	}

	db = mock.NewDatabase("app")
	db.Coll(model.DeletedUserCollection).Err = errBoom
	a = accountsOn(db)
	if err := a.DeleteUserByID(c, id.Hex()); err == nil {
		t.Error("a failure to record the deletion must be reported")
	}
	if got := calls(db, model.UserCollection); len(got) != 0 {
		t.Errorf("the user must not be deleted: %v", got)
	}
}

func TestDisableUserByID(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	db.Coll(model.UserCollection).One = mock.Result{Value: userDocument(id)}
	c, a := context.Background(), accountsOn(db)

	user, err := a.DisableUserByID(c, id.Hex())
	if err != nil || user.ID != id.Hex() {
		t.Fatalf("got %+v, %v", user, err)
	}

	disabled := db.Coll(model.DisabledUserCollection).LastCall().Args[0].(*model.DisabledUser)
	if disabled.UserID != id || disabled.Username != "john" {
		t.Errorf("disabled user = %+v", disabled)
	}
	checkCall(t, db, model.UserCollection, "DeleteOne", bson.D{{Key: "_id", Value: id}})

	// Errors: the user is kept if it can not be disabled.
	db = mock.NewDatabase("app")
	a = accountsOn(db)
	if _, err := a.DisableUserByID(c, id.Hex()); err == nil {
		t.Error("an unknown user must be reported")
	}

	db = mock.NewDatabase("app")
	db.Coll(model.UserCollection).One = mock.Result{Value: userDocument(id)}
	db.Coll(model.DisabledUserCollection).Err = errBoom
	a = accountsOn(db)
	if _, err := a.DisableUserByID(c, id.Hex()); err == nil {
		t.Error("a failure to save the disabled user must be reported")
	}
	if got := calls(db, model.UserCollection); len(got) != 1 {
		t.Errorf("calls = %v: the user must not be deleted", got)
	}
}

func TestEnableUserByID(t *testing.T) {
	t.Parallel()

	id, userID := bson.NewObjectID(), bson.NewObjectID()
	db := mock.NewDatabase("app")
	db.Coll(model.DisabledUserCollection).One = mock.Result{Value: bson.M{"_id": id, "userId": userID, "username": "john", "privateKey": "key"}}
	c, a := context.Background(), accountsOn(db)

	user, err := a.EnableUserByID(c, id.Hex())
	if err != nil || user.ID != userID.Hex() || user.Username != "john" {
		t.Fatalf("got %+v, %v", user, err)
	}

	restored := db.Coll(model.UserCollection).LastCall().Args[0].(*model.User)
	if restored.ID != userID || restored.PrivateKey != "key" {
		t.Errorf("restored user = %+v", restored)
	}
	checkCall(t, db, model.DisabledUserCollection, "DeleteOne", bson.D{{Key: "_id", Value: id}})

	// Errors.
	a = accountsOn(mock.NewDatabase("app"))
	if _, err := a.EnableUserByID(c, id.Hex()); err == nil {
		t.Error("an unknown disabled user must be reported")
	}

	db.Coll(model.UserCollection).Err = errBoom
	a = accountsOn(db)
	if _, err := a.EnableUserByID(c, id.Hex()); err == nil {
		t.Error("a failure to restore the user must be reported")
	}
}

func TestUpdateEncryptedPasswordByUserID(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	c, a := context.Background(), accountsOn(db)

	if err := a.UpdateEncryptedPasswordByUserID(c, id.Hex(), "$6$former", "$argon2id$hash"); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, model.UserCollection, "UpdateMany",
		bson.M{"_id": id, "identificationMethods.password": "$6$former"},
		bson.M{"$set": bson.M{"identificationMethods.password": "$argon2id$hash"}})

	if err := a.UpdateEncryptedPasswordByUserID(c, "nope", "$6$former", "$argon2id$hash"); err == nil {
		t.Error("an invalid ID must be rejected")
	}
}
