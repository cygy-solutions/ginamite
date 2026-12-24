package model

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/document"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"

	jwt "github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestAuthToken_Document(t *testing.T) {
	t.Parallel()

	testDocument(t, AuthTokenCollection, func() document.Document { return NewAuthToken() })
}

func TestNewAuthToken(t *testing.T) {
	t.Parallel()

	if token := NewAuthToken(); token.CreatedAt.IsZero() {
		t.Error("the creation date must be set")
	}
}

func TestAuthToken_Updates(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	token := NewAuthToken()
	_ = token.SetID(hex)

	t.Run("UpdateProperties", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		if err := token.UpdateProperties(ctx, "phone", true, []string{"a"}, db); err != nil {
			t.Fatal(err)
		}
		checkUpdate(t, db, AuthTokenCollection, id, bson.M{"$set": bson.M{
			"device.name":                               "phone",
			"device.notificationSettings.enabled":       true,
			"device.notificationSettings.notifications": []string{"a"},
		}})
	})

	t.Run("UpdateExpirationDate", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		date := time.Now().Add(time.Hour)
		if err := token.UpdateExpirationDate(ctx, date, db); err != nil {
			t.Fatal(err)
		}
		checkUpdate(t, db, AuthTokenCollection, id, bson.M{"$set": bson.M{"expiresAt": date}})
	})

	t.Run("UpdateLocation", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		location := IPLocation{IP: "1.2.3.4", City: "Paris"}
		if err := token.UpdateLocation(ctx, location, db); err != nil {
			t.Fatal(err)
		}

		set := lastCall(db, AuthTokenCollection).Args[1].(bson.M)["$set"].(bson.M)["location"].(IPLocation)
		if set.IP != "1.2.3.4" || set.City != "Paris" || !bson.IsObjectIDProvided(set.ID) {
			t.Errorf("location = %+v, a new ID is expected", set)
		}
		if bson.IsObjectIDProvided(location.ID) {
			t.Error("the location of the caller must not be modified")
		}
	})
}

func TestAuthToken_Token(t *testing.T) {
	t.Parallel()

	userID, userHex := savedID()
	now := time.Now()

	token := &AuthToken{UserID: userID, Source: "web", Method: "password", Key: "k", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	got := token.ToToken()
	if got.UserID != userHex || got.PrivateKey != "k" || got.Source != "web (password)" || !got.CreationDate.Equal(now) || !got.ExpirationDate.Equal(now.Add(time.Hour)) {
		t.Errorf("ToToken() = %+v", got)
	}

	var back AuthToken
	if err := back.FromToken(authentication.Token{UserID: userHex, Source: "web", PrivateKey: "k", CreationDate: now, ExpirationDate: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if back.UserID != userID || back.Source != "web" || back.Key != "k" || !back.CreatedAt.Equal(now) || !back.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Errorf("FromToken() = %+v", back)
	}

	if err := back.FromToken(authentication.Token{UserID: "nope"}); err == nil {
		t.Error("an invalid user ID must be rejected")
	}
}

func TestGetAuthTokens(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	userID, userHex := savedID()

	db := mock.NewDatabase("app")
	db.Coll(AuthTokenCollection).Docs = []any{AuthToken{Source: "a", UserID: userID}, AuthToken{Source: "b", UserID: userID}}

	tokens, err := GetAuthTokens(ctx, userHex, db)
	if err != nil || len(tokens) != 2 || tokens[1].Source != "b" {
		t.Fatalf("got %+v, %v", tokens, err)
	}
	checkCall(t, db, AuthTokenCollection, "Find", bson.M{"userId": userID})
	if sort := mock.FindOptions(lastCall(db, AuthTokenCollection).Opts).Sort; sort == nil {
		t.Error("the tokens must be sorted")
	}

	if tokens, err := GetAuthTokens(ctx, "nope", db); err == nil || tokens == nil {
		t.Errorf("an invalid ID must fail with an empty list: %v, %v", tokens, err)
	}

	db.Coll(AuthTokenCollection).Err = errBoom
	if _, err := GetAuthTokens(ctx, userHex, db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v", err)
	}
}

func TestUserFromAuthToken(t *testing.T) {
	t.Parallel()

	_, hex := savedID()

	tests := []struct {
		name    string
		claims  jwt.Claims
		wantErr bool
		want    User
	}{
		{
			"all claims",
			jwt.MapClaims{"sub": hex, "nickname": "john", "locale": "fr-fr", "timezone": "Europe/Paris"},
			false,
			User{Username: "john", Settings: UserSettings{Locale: "fr-fr", Timezone: "Europe/Paris"}},
		},
		{"no claims", jwt.MapClaims{}, false, User{}},
		{"invalid subject", jwt.MapClaims{"sub": "nope"}, true, User{}},
		{"claims of the wrong type", jwt.MapClaims{"sub": 12, "nickname": 3, "locale": true, "timezone": []string{}}, false, User{}},
		{"not a map", jwt.RegisteredClaims{}, true, User{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			user, err := UserFromAuthToken(&jwt.Token{Claims: tt.claims})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if err != nil {
				return
			}

			if user.Username != tt.want.Username || user.Settings != tt.want.Settings {
				t.Errorf("user = %+v", user)
			}
			if _, isMap := tt.claims.(jwt.MapClaims); isMap && tt.claims.(jwt.MapClaims)["sub"] == hex && user.ID.Hex() != hex {
				t.Errorf("ID = %q", user.ID.Hex())
			}
		})
	}
}

func TestDeleteAuthTokens(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()

	t.Run("by ID", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		if err := DeleteAuthTokenByID(ctx, hex, db); err != nil {
			t.Fatal(err)
		}
		checkCall(t, db, AuthTokenCollection, "DeleteOne", bson.D{{Key: "_id", Value: id}})

		if err := DeleteAuthTokenByID(ctx, "nope", db); err == nil {
			t.Error("an invalid ID must be rejected")
		}

		db.Coll(AuthTokenCollection).DeleteResult = &mongo.DeleteResult{}
		if err := DeleteAuthTokenByID(ctx, hex, db); !errors.Is(err, mongo.ErrNoDocuments) {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("by user", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		db.Coll(AuthTokenCollection).DeleteResult = &mongo.DeleteResult{DeletedCount: 3}

		n, err := DeleteAuthTokensByUser(ctx, hex, db)
		if err != nil || n != 3 {
			t.Errorf("got %d, %v", n, err)
		}
		checkCall(t, db, AuthTokenCollection, "DeleteMany", bson.M{"userId": id})

		if _, err := DeleteAuthTokensByUser(ctx, "nope", db); err == nil {
			t.Error("an invalid ID must be rejected")
		}
	})

	t.Run("expired", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		before := time.Now()

		if _, err := DeleteExpiredAuthTokens(ctx, db); err != nil {
			t.Fatal(err)
		}

		filter := lastCall(db, AuthTokenCollection).Args[0].(bson.M)["expiresAt"].(bson.M)["$lt"].(time.Time)
		if filter.Before(before) {
			t.Errorf("filter date = %v, want now", filter)
		}
	})
}

func TestRevokeAuthTokens(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	tokenID, expiresAt := bson.NewObjectID(), time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)

	db := mock.NewDatabase("app")
	db.Coll(AuthTokenCollection).Docs = []any{bson.M{"_id": tokenID, "userId": id, "expiresAt": expiresAt}}
	revoked, err := RevokeAuthTokens(ctx, hex, db)
	if err != nil || len(revoked) != 1 || !revoked[tokenID.Hex()].Equal(expiresAt) {
		t.Errorf("RevokeAuthTokens() = %v, %v, want the token and its expiration date", revoked, err)
	}
	checkCall(t, db, AuthTokenCollection, "DeleteMany", bson.M{"userId": id})

	// The tokens are not deleted if they can not be listed.
	db = mock.NewDatabase("app")
	db.Coll(AuthTokenCollection).Errs = map[string]error{"Find": errBoom}
	if _, err := RevokeAuthTokens(ctx, hex, db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want the failure of the list", err)
	}
	if call := lastCall(db, AuthTokenCollection); call.Method != "Find" {
		t.Errorf("last call = %s, want the tokens kept", call.Method)
	}

	// The tokens are returned with the failure of their deletion.
	db = mock.NewDatabase("app")
	db.Coll(AuthTokenCollection).Docs = []any{bson.M{"_id": tokenID, "userId": id, "expiresAt": expiresAt}}
	db.Coll(AuthTokenCollection).Errs = map[string]error{"DeleteMany": errBoom}
	if revoked, err := RevokeAuthTokens(ctx, hex, db); !errors.Is(err, errBoom) || len(revoked) != 1 || !revoked[tokenID.Hex()].Equal(expiresAt) {
		t.Errorf("RevokeAuthTokens() = %v, %v, want the token and the failure of the deletion", revoked, err)
	}
}

func TestRevokeOtherAuthTokens(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	kept, other := bson.NewObjectID(), bson.NewObjectID()
	expiresAt := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	document := func(tokenID bson.ObjectID) any {
		return bson.M{"_id": tokenID, "userId": id, "expiresAt": expiresAt}
	}

	tests := []struct {
		name    string
		docs    []any
		errs    map[string]error
		want    []bson.ObjectID
		deletes bool
	}{
		{name: "other session", docs: []any{document(kept), document(other)}, want: []bson.ObjectID{other}, deletes: true},
		{name: "only the session kept", docs: []any{document(kept)}},
		{name: "session kept already deleted", docs: []any{document(other)}, want: []bson.ObjectID{other}, deletes: true},
		{name: "no session"},
		// The tokens are not deleted if they can not be listed, and are returned with the failure of their deletion.
		{name: "list error", docs: []any{document(other)}, errs: map[string]error{"Find": errBoom}},
		{name: "deletion error", docs: []any{document(kept), document(other)}, errs: map[string]error{"DeleteMany": errBoom}, want: []bson.ObjectID{other}, deletes: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			db.Coll(AuthTokenCollection).Docs = tt.docs
			db.Coll(AuthTokenCollection).Errs = tt.errs

			revoked, err := RevokeOtherAuthTokens(ctx, hex, kept.Hex(), db)
			if (tt.errs == nil && err != nil) || (tt.errs != nil && !errors.Is(err, errBoom)) {
				t.Errorf("err = %v, want %v", err, tt.errs)
			}
			if len(revoked) != len(tt.want) {
				t.Errorf("revoked = %v, want %v", revoked, tt.want)
			}
			for _, tokenID := range tt.want {
				if !revoked[tokenID.Hex()].Equal(expiresAt) {
					t.Errorf("revoked = %v, want %v and its expiration date", revoked, tokenID)
				}
			}
			if tt.deletes {
				checkCall(t, db, AuthTokenCollection, "DeleteMany", bson.M{"_id": bson.M{"$in": tt.want}})
			} else if call := lastCall(db, AuthTokenCollection); call.Method != "Find" {
				t.Errorf("last call = %s, want no deletion", call.Method)
			}
		})
	}
}

func TestIsValidAuthToken(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()

	tests := []struct {
		count int64
		want  bool
	}{{0, false}, {1, true}}
	for _, tt := range tests {
		db := mock.NewDatabase("app")
		db.Coll(AuthTokenCollection).Count = tt.count

		got, err := IsValidAuthToken(ctx, hex, db)
		if err != nil || got != tt.want {
			t.Errorf("count %d: got %v, %v", tt.count, got, err)
		}

		filter := lastCall(db, AuthTokenCollection).Args[0].(bson.D)
		if filter[0].Value != id || filter[1].Key != "expiresAt" {
			t.Errorf("filter = %v", filter)
		}
	}

	if _, err := IsValidAuthToken(ctx, "nope", mock.NewDatabase("app")); err == nil {
		t.Error("an invalid ID must be rejected")
	}
}
