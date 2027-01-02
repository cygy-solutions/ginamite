package model

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/common/log/logtest"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

const undeliverableAddress = "john@example.com"

func TestMarkEmailAddressUndeliverable(t *testing.T) {
	t.Parallel()

	id, hexID := savedID()
	documentID, otherID := mustObjectID(), mustObjectID()

	tests := []struct {
		name     string
		enabled  bson.M // The user changed, nil if none.
		disabled bson.M
		want     []string
	}{
		{"no account", nil, nil, nil},
		{"enabled", bson.M{"_id": id}, nil, []string{hexID}},
		{"disabled: the ID is the one of the user", nil, bson.M{"_id": documentID, "userId": id}, []string{hexID}},
		{"an account being disabled is one account", bson.M{"_id": id}, bson.M{"_id": documentID, "userId": id}, []string{hexID}},
		{"two accounts", bson.M{"_id": otherID}, bson.M{"_id": documentID, "userId": id}, []string{otherID.Hex(), hexID}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			if tt.enabled != nil {
				db.Coll(UserCollection).One = mock.Result{Value: tt.enabled}
			}
			if tt.disabled != nil {
				db.Coll(DisabledUserCollection).One = mock.Result{Value: tt.disabled}
			}

			got, err := MarkEmailAddressUndeliverable(t.Context(), undeliverableAddress, db)
			if err != nil || !equal(got, tt.want) {
				t.Errorf("MarkEmailAddressUndeliverable() = %v, %v, want %v", got, err, tt.want)
			}

			// Only a valid address, or the one of an account never confirmed, is changed, and "verified" is kept in the
			// same write.
			filter := bson.M{
				"privateInfos.email": undeliverableAddress,
				"$expr":              bson.M{"$eq": []any{bson.M{"$strcasecmp": []any{"$privateInfos.email", bson.M{"$literal": undeliverableAddress}}}, 0}},
				"$or": []bson.M{
					{"privateInfos.isEmailValid": true},
					{"$nor": []bson.M{confirmedFilter()}, "$expr": bson.M{"$ne": []any{bson.M{"$strcasecmp": []string{"$privateInfos.undeliverableEmail", "$privateInfos.email"}}, 0}}},
				},
			}
			update := append(updateKeepingConfirmed(bson.M{"privateInfos.isEmailValid": false}),
				bson.M{"$set": bson.M{"privateInfos.undeliverableEmail": "$privateInfos.email"}})
			for _, collection := range []string{UserCollection, DisabledUserCollection} {
				checkCall(t, db, collection, "FindOneAndUpdate", filter, update)
				if calls := db.Coll(collection).Calls(); len(calls) != 1 {
					t.Errorf("%s: calls = %+v, want one write", collection, calls)
				}
			}
		})
	}
}

// The error of the server on a duplicate key holds the address: it is neither logged nor returned.
//
//nolint:paralleltest // changes log.Main
func TestMarkEmailAddressUndeliverable_Errors(t *testing.T) {
	id, hexID := savedID()
	duplicate := mongo.CommandError{Code: 11000, Message: `E11000 duplicate key error dup key: { privateInfos.email: "` + undeliverableAddress + `" }`}

	tests := []struct {
		name string
		err  error
		want error
	}{
		{"duplicate key", duplicate, errAddressOfTwoAccounts},
		{"database error", errBoom, errBoom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hook, restore := logtest.Replace(&log.Main, slog.LevelDebug)
			defer restore()

			db := mock.NewDatabase("app")
			db.Coll(UserCollection).Err = tt.err
			db.Coll(DisabledUserCollection).One = mock.Result{Value: bson.M{"_id": mustObjectID(), "userId": id}}

			got, err := MarkEmailAddressUndeliverable(t.Context(), undeliverableAddress, db)

			// The other collection is updated all the same.
			if !errors.Is(err, tt.want) || !equal(got, []string{hexID}) {
				t.Errorf("MarkEmailAddressUndeliverable() = %v, %v, want the disabled user and %v", got, err, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), undeliverableAddress) {
				t.Errorf("error = %v, want it without the address", err)
			}

			entries := hook.AllEntries()
			if len(entries) != 1 {
				t.Fatalf("entries = %+v, want one error", entries)
			}
			if logged := fmt.Sprintf("%+v", entries[0]); strings.Contains(logged, undeliverableAddress) {
				t.Errorf("logged = %s, want it without the address", logged)
			}
		})
	}
}
