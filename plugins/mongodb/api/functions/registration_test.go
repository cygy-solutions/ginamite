package functions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestRegisterByEmailAddress(t *testing.T) {
	t.Parallel()

	db := mock.NewDatabase("app")
	c, a := context.Background(), accountsOn(db)

	err := a.RegisterByEmailAddress(c, "john", "hash", "j@example.com", "fr", "v2", "code", "key", "web", "1.2.3.4", authentication.Device{Name: "phone"})
	if err != nil {
		t.Fatal(err)
	}

	saved := db.Coll(model.UserCollection).LastCall().Args[0].(*model.User)
	if saved.Username != "john" || saved.IdentificationMethods.Password != "hash" || saved.RegistrationInfos.Code != "code" || saved.RegistrationInfos.Email != "j@example.com" || saved.RegistrationInfos.Device.Name != "phone" {
		t.Errorf("user = %+v", saved)
	}

	db.Coll(model.UserCollection).Err = errBoom
	if err := a.RegisterByEmailAddress(c, "a", "b", "c", "fr", "v", "c", "k", "s", "ip", authentication.Device{}); err == nil {
		t.Error("a failure to save the user must be reported")
	}
}

func TestRegisterByThirdPartyToken(t *testing.T) {
	t.Parallel()

	db := mock.NewDatabase("app")
	c, a := context.Background(), accountsOn(db)

	infos := validator.TokenInfos{Token: "t", UserID: "123", Email: "j@example.com", FirstName: "John"}
	err := a.RegisterByThirdPartyToken(c, "john", infos, authentication.MethodGoogle, "fr", "v2", "code", "key", "web", "1.2.3.4", authentication.Device{})
	if err != nil {
		t.Fatal(err)
	}

	saved := db.Coll(model.UserCollection).LastCall().Args[0].(*model.User)
	if saved.IdentificationMethods.Google.UserID != "123" || !saved.Verified || saved.PrivateInfos.Email != "j@example.com" {
		t.Errorf("user = %+v", saved)
	}
}

func TestValidateUserRegistration(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	newContext := func(infos bson.M) (*mock.Database, func(key string) error) {
		db := mock.NewDatabase("app")
		doc := bson.M{"_id": id, "registrationInfos": bson.M{"code": "right"}}
		for k, v := range infos {
			doc[k] = v
		}
		db.Coll(model.UserCollection).One = mock.Result{Value: doc}
		c, a := context.Background(), accountsOn(db)

		return db, func(key string) error { return a.ValidateUserRegistration(c, id.Hex(), "john@example.com", key) }
	}

	t.Run("right key", func(t *testing.T) {
		t.Parallel()

		db, validate := newContext(nil)
		if err := validate("right"); err != nil {
			t.Fatal(err)
		}
		if set := db.Coll(model.UserCollection).LastCall().Args[1].(bson.M)["$set"].(bson.M); set["verified"] != true {
			t.Errorf("set = %v", set)
		}
	})

	t.Run("wrong key", func(t *testing.T) {
		t.Parallel()

		_, validate := newContext(nil)
		if err := validate("wrong"); err == nil {
			t.Error("a wrong key must be rejected")
		}
	})

	t.Run("already verified", func(t *testing.T) {
		t.Parallel()

		db, validate := newContext(bson.M{"verified": true})
		if err := validate("right"); err == nil {
			t.Error("a verified user must be rejected")
		}
		if got := calls(db, model.UserCollection); len(got) != 1 {
			t.Errorf("calls = %v, want only the lookup", got)
		}
	})

	// The accounts created before "verified" existed have a valid email address and no "verified": they are confirmed.
	t.Run("legacy account with a valid email address", func(t *testing.T) {
		t.Parallel()

		_, validate := newContext(bson.M{"privateInfos": bson.M{"isEmailValid": true}})
		if err := validate("right"); err == nil {
			t.Error("a legacy confirmed account must be rejected")
		}
	})

	t.Run("unknown user and invalid ID", func(t *testing.T) {
		t.Parallel()

		c, a := context.Background(), accountsOn(mock.NewDatabase("app"))
		if err := a.ValidateUserRegistration(c, id.Hex(), "john@example.com", "right"); err == nil {
			t.Error("an unknown user must be reported")
		}
		if err := a.ValidateUserRegistration(c, "nope", "john@example.com", "right"); err == nil {
			t.Error("an invalid ID must be rejected")
		}
	})
}

func TestCancelUserRegistration(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	var deleted []string

	newContext := func(infos bson.M) (*mock.Database, func(key string) error) {
		db := mock.NewDatabase("app")
		doc := bson.M{"_id": id, "registrationInfos": bson.M{"code": "right"}}
		for k, v := range infos {
			doc[k] = v
		}
		db.Coll(model.UserCollection).One = mock.Result{Value: doc}
		c, a := context.Background(), accountsOn(db)
		a.deleteUser = func(userID string) { deleted = append(deleted, userID) }

		return db, func(key string) error { return a.CancelUserRegistration(c, id.Hex(), "john@example.com", key) }
	}

	t.Run("right key", func(t *testing.T) {
		t.Parallel()

		db, cancel := newContext(nil)

		if err := cancel("right"); err != nil {
			t.Fatal(err)
		}
		checkCall(t, db, model.UserCollection, "DeleteMany")

		// The workers delete the data of the user.
		if len(deleted) != 1 || deleted[0] != id.Hex() {
			t.Errorf("deleted users = %v, want [%s]", deleted, id.Hex())
		}
	})

	t.Run("another address", func(t *testing.T) {
		t.Parallel()

		db, cancel := newContext(nil)
		db.Coll(model.UserCollection).DeleteResult = &mongo.DeleteResult{}
		if err := cancel("right"); !commonErrors.IsNotFound(err) {
			t.Errorf("err = %v, want a not found error", err)
		}
	})

	t.Run("wrong key", func(t *testing.T) {
		t.Parallel()

		db, cancel := newContext(nil)
		if err := cancel("wrong"); err == nil {
			t.Error("a wrong key must be rejected")
		}
		if got := calls(db, model.UserCollection); len(got) != 1 {
			t.Errorf("calls = %v, want only the lookup", got)
		}
	})

	t.Run("already verified", func(t *testing.T) {
		t.Parallel()

		_, cancel := newContext(bson.M{"verified": true})
		if err := cancel("right"); err == nil {
			t.Error("a verified user must be rejected")
		}
	})

	t.Run("invalid ID", func(t *testing.T) {
		t.Parallel()

		c, a := context.Background(), accountsOn(mock.NewDatabase("app"))
		if err := a.CancelUserRegistration(c, "nope", "john@example.com", "right"); err == nil {
			t.Error("an invalid ID must be rejected")
		}
	})
}

func TestRenewRegistrationCode(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	newAccounts := func(infos bson.M) (*mock.Database, *Accounts) {
		db := mock.NewDatabase("app")
		doc := bson.M{"_id": id, "registrationInfos": bson.M{"code": "old", "codeAttempts": 3}}
		for k, v := range infos {
			doc[k] = v
		}
		db.Coll(model.UserCollection).One = mock.Result{Value: doc}

		return db, accountsOn(db)
	}

	t.Run("account not confirmed", func(t *testing.T) {
		t.Parallel()

		db, a := newAccounts(nil)
		if err := a.RenewRegistrationCode(context.Background(), id.Hex(), "john@example.com", "new"); err != nil {
			t.Fatal(err)
		}
		checkUpdate(t, db, model.UserCollection, id, bson.M{"$set": bson.M{"registrationInfos.email": "john@example.com", "registrationInfos.code": "new", "registrationInfos.codeAttempts": 0}})
	})

	t.Run("account confirmed", func(t *testing.T) {
		t.Parallel()

		for name, infos := range map[string]bson.M{
			"verified": {"verified": true},
			"legacy":   {"privateInfos": bson.M{"isEmailValid": true}},
		} {
			db, a := newAccounts(infos)
			if err := a.RenewRegistrationCode(context.Background(), id.Hex(), "john@example.com", "new"); err == nil {
				t.Errorf("%s: the code of an account confirmed must not be renewed", name)
			}
			if got := calls(db, model.UserCollection); len(got) != 1 {
				t.Errorf("%s: calls = %v, want only the lookup", name, got)
			}
		}
	})

	t.Run("invalid ID, unknown user and update failure", func(t *testing.T) {
		t.Parallel()

		c := context.Background()
		if err := accountsOn(mock.NewDatabase("app")).RenewRegistrationCode(c, "nope", "john@example.com", "new"); err == nil {
			t.Error("an invalid ID must be rejected")
		}
		if err := accountsOn(mock.NewDatabase("app")).RenewRegistrationCode(c, id.Hex(), "john@example.com", "new"); err == nil {
			t.Error("an unknown user must be reported")
		}

		db, a := newAccounts(nil)
		db.Coll(model.UserCollection).Errs = map[string]error{"UpdateByID": errBoom}
		if err := a.RenewRegistrationCode(c, id.Hex(), "john@example.com", "new"); !errors.Is(err, errBoom) {
			t.Errorf("err = %v, want the update failure", err)
		}
	})
}

func TestConfirmUserByThirdParty(t *testing.T) {
	t.Parallel()

	id, tokenID, expiresAt := bson.NewObjectID(), bson.NewObjectID(), time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	infos := validator.TokenInfos{Token: "t", UserID: "123", Email: "j@example.com"}
	c, db := context.Background(), mock.NewDatabase("app")
	a := accountsOn(db)

	if _, err := a.ConfirmUserByThirdParty(c, id.Hex(), authentication.MethodGoogle, infos); err == nil {
		t.Error("an unknown user must be rejected")
	}
	if _, err := a.ConfirmUserByThirdParty(c, "nope", authentication.MethodGoogle, infos); err == nil {
		t.Error("an invalid ID must be rejected")
	}

	db.Coll(model.UserCollection).One = mock.Result{Value: bson.M{"_id": id}}
	db.Coll(model.AuthTokenCollection).Docs = []any{bson.M{"_id": tokenID, "userId": id, "expiresAt": expiresAt}}
	revoked, err := a.ConfirmUserByThirdParty(c, id.Hex(), authentication.MethodGoogle, infos)
	if err != nil {
		t.Fatal(err)
	}
	if len(revoked) != 1 || !revoked[tokenID.Hex()].Equal(expiresAt) {
		t.Errorf("revoked tokens = %v, want the one of the user", revoked)
	}
	update := db.Coll(model.UserCollection).LastCall().Args[1].(bson.M)
	set := update["$set"].(bson.M)
	if google, _ := set["identificationMethods.google"].(model.UserOAuthInfos); google.UserID != "123" || set["verified"] != true || update["$unset"] == nil {
		t.Errorf("update = %v, want the account linked and confirmed, and the registration cleared", update)
	}
}

func TestIsUserConfirmed(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	a := accountsOn(db)

	db.Coll(model.UserCollection).Count = 1
	if ok, err := a.IsUserConfirmed(context.Background(), id.Hex()); err != nil || !ok {
		t.Errorf("IsUserConfirmed() = %v, %v, want true", ok, err)
	}
}

func TestGetRegistrationDetails(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	db.Coll(model.UserCollection).One = mock.Result{Value: bson.M{"_id": id, "registrationInfos": bson.M{"source": "web", "method": "password", "email": "j@example.com", "device": bson.M{"name": "phone"}}}}
	c, a := context.Background(), accountsOn(db)

	details, err := a.GetRegistrationDetails(c, id.Hex())
	if err != nil || details.Source != "web" || details.Method != "password" || details.Device.Name != "phone" || details.EmailAddress != "j@example.com" {
		t.Errorf("got %+v, %v", details, err)
	}

	if _, err := a.GetRegistrationDetails(c, "nope"); err == nil {
		t.Error("an invalid ID must be rejected")
	}

	a = accountsOn(mock.NewDatabase("app"))
	if _, err := a.GetRegistrationDetails(c, id.Hex()); err == nil {
		t.Error("an unknown user must be reported")
	}
}
