package model

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/timezone"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestUser_RegisterByEmailAddress(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	defaultAbilities := []string{"read"}

	db := mock.NewDatabase("app")
	user := NewUser()
	device := authentication.Device{Name: "phone", Type: "mobile"}

	err := user.RegisterByEmailAddress(ctx, "John Doe", "hash", "j@example.com", "fr-fr", "v2", "code", "key", "web", "1.2.3.4", device, RegistrationDefaults{Timezone: "Europe/Paris", Notifications: []string{"new_login"}, Abilities: defaultAbilities}, db)
	if err != nil {
		t.Fatal(err)
	}

	if user.Username != "John Doe" || user.Slug != "john-doe" || user.IdentificationMethods.Password != "hash" || user.PrivateInfos.Email != "j@example.com" || user.PrivateInfos.IsEmailValid ||
		user.Verified || user.VersionOfTermsAccepted != "v2" || user.PrivateKey != "key" {
		t.Errorf("user = %+v", user)
	}
	if !slices.Equal(user.Notifications, []string{"new_login"}) {
		t.Errorf("notifications = %v", user.Notifications)
	}
	if user.Settings.Locale != "fr-fr" || user.Settings.Timezone != "Europe/Paris" {
		t.Errorf("settings = %+v", user.Settings)
	}
	reg := user.RegistrationInfos
	if reg.Code != "code" || reg.Email != "j@example.com" || reg.Source != "web" || reg.IPAddress != "1.2.3.4" || reg.Date.IsZero() || reg.Device.Name != "phone" {
		t.Errorf("registration = %+v", reg)
	}
	if !user.IsSaved() || lastCall(db, UserCollection).Method != "InsertOne" {
		t.Error("the user must be inserted")
	}

	// The default abilities are copied, not shared with the user.
	user.Abilities[0] = "root"
	if defaultAbilities[0] != "read" {
		t.Error("changing the abilities of a user changed the default abilities")
	}

	db.Coll(UserCollection).Err = errBoom
	if err := NewUser().RegisterByEmailAddress(ctx, "a", "h", "e", "fr", "v", "c", "k", "s", "ip", device, RegistrationDefaults{}, db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v", err)
	}
}

func TestRegistrationTimezone(t *testing.T) {
	t.Parallel()

	timezones := &timezone.Configuration{TimezonesByCountries: map[string][]string{"FR": {"Europe/Paris", "Europe/Other"}}}

	tests := []struct {
		name            string
		timezones       *timezone.Configuration
		defaultTimezone string
		locale          string
		want            string
	}{
		{"timezone of the country", timezones, "UTC", "fr-FR", "Europe/Paris"},
		{"default timezone", &timezone.Configuration{TimezonesByCountries: map[string][]string{}}, "UTC", "fr-fr", "UTC"},
		{"no timezones configured", nil, "UTC", "fr-fr", "UTC"},
		{"no default timezone", nil, "", "fr-fr", ""},
		{"locale without country", timezones, "UTC", "fr", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := RegistrationTimezone(tt.locale, tt.timezones, tt.defaultTimezone); got != tt.want {
				t.Errorf("RegistrationTimezone() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUser_ValidateRegistrationByEmailAddress(t *testing.T) {
	t.Parallel()

	const maxAttempts = 5
	ctx := context.Background()
	id, hex := savedID()

	newUser := func(attempts uint) *User {
		user := NewUser()
		_ = user.SetID(hex)
		user.RegistrationInfos.Code = "right"
		user.RegistrationInfos.CodeAttempts = attempts

		return user
	}

	t.Run("right code", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		if err := newUser(0).ValidateRegistrationByEmailAddress(ctx, "john@example.com", "right", maxAttempts, db); err != nil {
			t.Fatal(err)
		}

		checkCall(t, db, UserCollection, "UpdateMany",
			bson.M{"_id": id, "privateInfos.email": "john@example.com", "registrationInfos.email": "john@example.com", "registrationInfos.code": "right"},
			bson.M{"$set": bson.M{"privateInfos.isEmailValid": true, "verified": true}, "$unset": clearedRegistrationInfos()})
	})

	t.Run("right code, another address", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		db.Coll(UserCollection).UpdateResult = &mongo.UpdateResult{}
		if err := newUser(0).ValidateRegistrationByEmailAddress(ctx, "john@example.com", "right", maxAttempts, db); !IsNotFound(err) {
			t.Errorf("err = %v, want a not found error when the address is another one", err)
		}
	})

	t.Run("wrong code increments the attempts", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		if err := newUser(0).ValidateRegistrationByEmailAddress(ctx, "john@example.com", "wrong", maxAttempts, db); err == nil {
			t.Fatal("expected an error")
		}
		checkUpdate(t, db, UserCollection, id, bson.M{"$inc": bson.M{"registrationInfos.codeAttempts": 1}})
	})

	t.Run("last allowed attempt increments the attempts", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		if err := newUser(maxAttempts-2).ValidateRegistrationByEmailAddress(ctx, "john@example.com", "wrong", maxAttempts, db); err == nil {
			t.Fatal("expected an error")
		}
		if update := lastCall(db, UserCollection).Args[1].(bson.M); update["$inc"] == nil {
			t.Errorf("update = %v", update)
		}
	})

	t.Run("too many attempts clear the registration", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		if err := newUser(maxAttempts-1).ValidateRegistrationByEmailAddress(ctx, "john@example.com", "wrong", maxAttempts, db); err == nil {
			t.Fatal("expected an error")
		}
		if update := lastCall(db, UserCollection).Args[1].(bson.M); update["$unset"] == nil || update["$inc"] != nil {
			t.Errorf("update = %v", update)
		}
	})

	t.Run("update failures are only logged for a wrong code", func(t *testing.T) {
		t.Parallel()

		for _, attempts := range []uint{0, maxAttempts - 1} {
			db := mock.NewDatabase("app")
			db.Coll(UserCollection).Err = errBoom

			err := newUser(attempts).ValidateRegistrationByEmailAddress(ctx, "john@example.com", "wrong", maxAttempts, db)
			if err == nil || errors.Is(err, errBoom) {
				t.Errorf("attempts %d: err = %v, want the wrong code error", attempts, err)
			}
		}
	})

	t.Run("right code, update failure", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		db.Coll(UserCollection).Err = errBoom
		if err := newUser(0).ValidateRegistrationByEmailAddress(ctx, "john@example.com", "right", maxAttempts, db); !errors.Is(err, errBoom) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestUser_Confirm(t *testing.T) {
	t.Parallel()

	_, hex := savedID()
	user := NewUser()
	_ = user.SetID(hex)

	db := mock.NewDatabase("app")
	if err := user.Confirm(context.Background(), db); err != nil {
		t.Fatal(err)
	}

	update := lastCall(db, UserCollection).Args[1].(bson.M)
	set := update["$set"].(bson.M)
	// The email address is left as it is: only "verified" is set.
	if _, cleared := update["$unset"].(bson.M)["registrationInfos.code"]; len(set) != 1 || set["verified"] != true || !cleared {
		t.Errorf("update = %v", update)
	}

	db.Coll(UserCollection).Err = errBoom
	if err := user.Confirm(context.Background(), db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v", err)
	}
}

func TestUser_ConfirmByThirdParty(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	tokenID, expiresAt := bson.NewObjectID(), time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	tokenInfos := validator.TokenInfos{Token: "t", UserID: "123", Email: "j@example.com", FirstName: "John", LastName: "Doe"}

	newUser := func() (*User, *mock.Database) {
		user := NewUser()
		_ = user.SetID(hex)
		db := mock.NewDatabase("app")
		db.Coll(AuthTokenCollection).Docs = []any{bson.M{"_id": tokenID, "userId": id, "expiresAt": expiresAt}}

		return user, db
	}

	t.Run("the third party becomes the only login", func(t *testing.T) {
		t.Parallel()

		for _, method := range []string{authentication.MethodGoogle, authentication.MethodFacebook} {
			user, db := newUser()
			revoked, err := user.ConfirmByThirdParty(ctx, method, tokenInfos, db)
			if err != nil {
				t.Fatal(err)
			}
			if len(revoked) != 1 || !revoked[tokenID.Hex()].Equal(expiresAt) {
				t.Errorf("revoked tokens = %v", revoked)
			}

			calls := userWrites(db)
			if len(calls) != 2 {
				t.Fatalf("writes of the user = %v, want 2", calls)
			}
			// The confirmed accounts are left out of the first write.
			if filter := (bson.M{"_id": id, "$nor": []bson.M{confirmedFilter()}}); !reflect.DeepEqual(calls[0].Args[0], filter) {
				t.Errorf("filter of the first update = %v, want %v", calls[0].Args[0], filter)
			}
			first := calls[0].Args[1].(bson.M)
			if set := first["$set"].(bson.M); len(set) != 1 || set["identificationMethods.password"] != "" {
				t.Errorf("first update = %v, want only the password cleared", first)
			}
			for _, field := range []string{"facebook", "google", "twitter"} {
				if _, ok := first["$unset"].(bson.M)["identificationMethods."+field]; !ok {
					t.Errorf("first update = %v, want %s removed", first, field)
				}
			}

			checkCall(t, db, ForgotPasswordProcessCollection, "DeleteMany", bson.M{"userId": id})
			checkCall(t, db, UpdatePropertyProcessCollection, "DeleteMany", bson.D{{Key: "userId", Value: id}, {Key: "type", Value: authentication.ProcessUpdatePassword}})
			checkCall(t, db, AuthTokenCollection, "DeleteMany", bson.M{"_id": bson.M{"$in": []bson.ObjectID{tokenID}}})

			last := calls[1].Args[1].(bson.M)
			set := last["$set"].(bson.M)
			if infos, _ := set["identificationMethods."+method].(UserOAuthInfos); infos.UserID != "123" {
				t.Errorf("last update = %v, want %s linked", last, method)
			}
			if set["verified"] != true || set["privateInfos.isEmailValid"] != true || set["privateInfos.firstName"] != "John" {
				t.Errorf("last update = %v, want the account confirmed", last)
			}
			if _, ok := last["$unset"].(bson.M)["registrationInfos.code"]; !ok {
				t.Errorf("last update = %v, want the registration code cleared", last)
			}
		}
	})

	t.Run("a failure leaves the account not confirmed", func(t *testing.T) {
		t.Parallel()

		for _, collection := range []string{UserCollection, ForgotPasswordProcessCollection, UpdatePropertyProcessCollection, AuthTokenCollection} {
			user, db := newUser()
			db.Coll(collection).Err = errBoom
			if _, err := user.ConfirmByThirdParty(ctx, authentication.MethodGoogle, tokenInfos, db); !errors.Is(err, errBoom) {
				t.Errorf("%s: err = %v, want the failure", collection, err)
			}
			if calls := userWrites(db); len(calls) != 1 {
				t.Errorf("%s: writes of the user = %v, want the account not confirmed", collection, calls)
			}
		}

		user, db := newUser()
		db.Coll(UserCollection).Errs = map[string]error{"CountDocuments": errBoom}
		if _, err := user.ConfirmByThirdParty(ctx, authentication.MethodGoogle, tokenInfos, db); !errors.Is(err, errBoom) || len(userWrites(db)) != 1 {
			t.Errorf("err = %v, writes = %v, want the failure and the account not confirmed", err, userWrites(db))
		}
	})

	t.Run("the tokens are deleted before the processes and returned with a later failure", func(t *testing.T) {
		t.Parallel()

		for _, collection := range []string{ForgotPasswordProcessCollection, UpdatePropertyProcessCollection, UserCollection} {
			user, db := newUser()
			failing := &hookedDatabase{Database: db, hook: func(name string) {
				if name == collection && lastCall(db, AuthTokenCollection).Method == "DeleteMany" {
					db.Coll(name).Err = errBoom
				}
			}}
			revoked, err := user.ConfirmByThirdParty(ctx, authentication.MethodGoogle, tokenInfos, failing)
			if !errors.Is(err, errBoom) || len(revoked) != 1 {
				t.Errorf("%s: revoked tokens = %v, err = %v, want the token and the failure", collection, revoked, err)
			}
		}
	})

	t.Run("the tokens are returned with the failure of their deletion", func(t *testing.T) {
		t.Parallel()

		user, db := newUser()
		db.Coll(AuthTokenCollection).Errs = map[string]error{"DeleteMany": errBoom}
		revoked, err := user.ConfirmByThirdParty(ctx, authentication.MethodGoogle, tokenInfos, db)
		if !errors.Is(err, errBoom) || len(revoked) != 1 || !revoked[tokenID.Hex()].Equal(expiresAt) {
			t.Errorf("revoked tokens = %v, err = %v, want the token and the failure", revoked, err)
		}
		if calls := userWrites(db); len(calls) != 1 {
			t.Errorf("writes of the user = %v, want the account not confirmed", calls)
		}
	})

	t.Run("without session, no token is deleted", func(t *testing.T) {
		t.Parallel()

		user, db := newUser()
		db.Coll(AuthTokenCollection).Docs = nil
		revoked, err := user.ConfirmByThirdParty(ctx, authentication.MethodGoogle, tokenInfos, db)
		if err != nil || len(revoked) != 0 || lastCall(db, AuthTokenCollection).Method != "Find" {
			t.Errorf("revoked tokens = %v, err = %v, last call = %v", revoked, err, lastCall(db, AuthTokenCollection))
		}
	})

	// The account keeps its other logins, its tokens and its processes: the third party is only linked.
	linkedOnly := func(t *testing.T, db *mock.Database, revoked map[string]time.Time, err error) {
		t.Helper()

		if err != nil || len(revoked) != 0 {
			t.Errorf("revoked tokens = %v, err = %v, want none", revoked, err)
		}
		for _, collection := range []string{AuthTokenCollection, ForgotPasswordProcessCollection, UpdatePropertyProcessCollection} {
			if call := lastCall(db, collection); call.Method == "DeleteMany" {
				t.Errorf("%s: call = %v, want nothing deleted", collection, call)
			}
		}
		infos := UserOAuthInfos{}
		infos.FromSocialNetworkOAuthInfos(tokenInfos)
		checkUpdate(t, db, UserCollection, id, bson.M{"$set": bson.M{
			"identificationMethods.google": infos, "privateInfos.firstName": "John", "privateInfos.lastName": "Doe",
		}})
	}

	t.Run("an account confirmed since it was loaded is only linked", func(t *testing.T) {
		t.Parallel()

		user, db := newUser()
		db.Coll(UserCollection).UpdateResult = &mongo.UpdateResult{} // the first write matches no account
		hooked := &hookedDatabase{Database: db, hook: func(string) {
			if lastCall(db, UserCollection).Method == "UpdateMany" {
				db.Coll(UserCollection).UpdateResult = nil
			}
		}}
		revoked, err := user.ConfirmByThirdParty(ctx, authentication.MethodGoogle, tokenInfos, hooked)
		linkedOnly(t, db, revoked, err)
	})

	t.Run("an account confirmed by another login with a third party is only linked", func(t *testing.T) {
		t.Parallel()

		user, db := newUser()
		db.Coll(UserCollection).Count = 1
		revoked, err := user.ConfirmByThirdParty(ctx, authentication.MethodGoogle, tokenInfos, db)
		linkedOnly(t, db, revoked, err)
	})
}

// userWrites returns the writes of the users, in order.
func userWrites(db *mock.Database) []mock.Call {
	return slices.DeleteFunc(db.Coll(UserCollection).Calls(), func(call mock.Call) bool {
		return !strings.HasPrefix(call.Method, "Update")
	})
}

// hookedDatabase is a database which calls the hook with the name of a collection before each access to it.
type hookedDatabase struct {
	*mock.Database

	hook func(name string)
}

func (d *hookedDatabase) Collection(name string) store.Collection {
	d.hook(name)

	return d.Database.Collection(name)
}

func TestUser_RenewRegistrationCode(t *testing.T) {
	t.Parallel()

	id, hex := savedID()
	user := NewUser()
	_ = user.SetID(hex)

	db := mock.NewDatabase("app")
	if err := user.RenewRegistrationCode(context.Background(), "john@example.com", "new", db); err != nil {
		t.Fatal(err)
	}
	// The tries of the validation are given back with the new code.
	checkUpdate(t, db, UserCollection, id, bson.M{"$set": bson.M{"registrationInfos.email": "john@example.com", "registrationInfos.code": "new", "registrationInfos.codeAttempts": 0}})

	db.Coll(UserCollection).Err = errBoom
	if err := user.RenewRegistrationCode(context.Background(), "john@example.com", "new", db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v", err)
	}
}

func TestUser_CancelRegistrationByEmailAddress(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()

	user := NewUser()
	_ = user.SetID(hex)
	user.RegistrationInfos.Code = "right"

	db := mock.NewDatabase("app")
	if err := user.CancelRegistrationByEmailAddress(ctx, "john@example.com", "wrong", db); err == nil {
		t.Error("a wrong code must be rejected")
	}
	if calls := db.Coll(UserCollection).Calls(); len(calls) != 0 {
		t.Errorf("calls = %+v", calls)
	}

	if err := user.CancelRegistrationByEmailAddress(ctx, "john@example.com", "right", db); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, UserCollection, "DeleteMany",
		bson.M{"_id": id, "privateInfos.email": "john@example.com", "registrationInfos.email": "john@example.com", "registrationInfos.code": "right"})

	db.Coll(UserCollection).DeleteResult = &mongo.DeleteResult{}
	if err := user.CancelRegistrationByEmailAddress(ctx, "john@example.com", "right", db); !IsNotFound(err) {
		t.Errorf("err = %v, want a not found error when the address is another one", err)
	}

	db.Coll(UserCollection).Err = errBoom
	if err := user.CancelRegistrationByEmailAddress(ctx, "john@example.com", "right", db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want the failure", err)
	}
}

func TestUser_RegisterByThirdPartyToken(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	infos := validator.TokenInfos{Token: "t", UserID: "123", Email: "j@example.com", FirstName: "John", LastName: "Doe"}

	tests := []struct {
		method string
		oauth  func(u *User) UserOAuthInfos
	}{
		{authentication.MethodFacebook, func(u *User) UserOAuthInfos { return u.IdentificationMethods.Facebook }},
		{authentication.MethodGoogle, func(u *User) UserOAuthInfos { return u.IdentificationMethods.Google }},
	}

	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			user := NewUser()

			if err := user.RegisterByThirdPartyToken(ctx, "john", infos, tt.method, "fr", "v2", "code", "key", "web", "1.2.3.4", authentication.Device{}, RegistrationDefaults{}, db); err != nil {
				t.Fatal(err)
			}

			if got := tt.oauth(user); got.UserID != "123" || got.Token != "t" {
				t.Errorf("oauth infos = %+v", got)
			}
			if user.PrivateInfos.FirstName != "John" || user.PrivateInfos.LastName != "Doe" || user.PrivateInfos.Email != "j@example.com" || !user.PrivateInfos.IsEmailValid || !user.Verified {
				t.Errorf("user = %+v", user)
			}
			if user.RegistrationInfos.Method != tt.method || user.RegistrationInfos.Email != "" {
				t.Errorf("registration = %+v, want the method, and no address: no link is sent", user.RegistrationInfos)
			}
			if !slices.Contains([]string{"InsertOne"}, lastCall(db, UserCollection).Method) {
				t.Error("the user must be inserted")
			}
		})
	}

	t.Run("unknown method", func(t *testing.T) {
		t.Parallel()

		user := NewUser()
		if err := user.RegisterByThirdPartyToken(ctx, "john", infos, "twitter", "fr", "v", "c", "k", "s", "ip", authentication.Device{}, RegistrationDefaults{}, mock.NewDatabase("app")); err != nil {
			t.Fatal(err)
		}
		if user.IdentificationMethods.Facebook.UserID != "" || user.IdentificationMethods.Google.UserID != "" {
			t.Errorf("methods = %+v", user.IdentificationMethods)
		}
	})

	t.Run("error", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		db.Coll(UserCollection).Err = errBoom
		if err := NewUser().RegisterByThirdPartyToken(ctx, "john", infos, authentication.MethodGoogle, "fr", "v", "c", "k", "s", "ip", authentication.Device{}, RegistrationDefaults{}, db); !errors.Is(err, errBoom) {
			t.Errorf("err = %v", err)
		}
	})
}
