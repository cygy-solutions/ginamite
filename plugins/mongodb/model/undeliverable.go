package model

import (
	"context"
	"errors"
	"slices"

	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// errAddressOfTwoAccounts replaces the duplicate key error of the server, whose message holds the email address.
var errAddressOfTwoAccounts = errors.New("another account has the same email address, already not valid")

// MarkEmailAddressUndeliverable sets the email address as not valid on the account which has it, enabled or disabled,
// and keeps the account confirmed, see updateKeepingConfirmed. The address of an account never confirmed is not valid
// yet: the address reported is saved too, which tells it from an address waiting for its confirmation. It returns the
// IDs of the users changed, even with an error: none if no account has the address, or if it is already marked. Each
// account is found and changed in one operation, so two calls at the same time change it once.
//
// Both collections are always updated: an account being disabled, or enabled, is in both for a short while.
func MarkEmailAddressUndeliverable(ctx context.Context, emailAddress string, db store.Database) ([]string, error) {
	var userIDs []string
	var errs []error

	// The case does not count, the accents do, as in User.ToUser: $strcasecmp does not use the collation.
	sameAddress := bson.M{"$strcasecmp": []string{"$privateInfos.undeliverableEmail", "$privateInfos.email"}}
	// The collation ignores the accents: the lookup by the index also finds the address of someone else, $expr refuses it.
	// shortcut: $strcasecmp ignores the case of the ASCII letters only, compare in Go if "Ä" must match "ä".
	isReported := bson.M{"$strcasecmp": []any{"$privateInfos.email", bson.M{"$literal": emailAddress}}}
	filter := bson.M{
		"privateInfos.email": emailAddress,
		"$expr":              bson.M{"$eq": []any{isReported, 0}},
		"$or": []bson.M{
			{"privateInfos.isEmailValid": true},
			{"$nor": []bson.M{confirmedFilter()}, "$expr": bson.M{"$ne": []any{sameAddress, 0}}},
		},
	}
	update := append(updateKeepingConfirmed(bson.M{"privateInfos.isEmailValid": false}),
		bson.M{"$set": bson.M{"privateInfos.undeliverableEmail": "$privateInfos.email"}})
	// The account whose address is valid comes first, if two accounts share it.
	opts := options.FindOneAndUpdate().SetProjection(bson.M{"_id": 1, "userId": 1}).SetSort(bson.M{"privateInfos.isEmailValid": -1})

	for _, collection := range []string{UserCollection, DisabledUserCollection} {
		var account struct {
			ID     bson.ObjectID `bson:"_id"`
			UserID bson.ObjectID `bson:"userId"` // Only in the disabled users, whose _id is not the one of the user.
		}
		err := db.Collection(collection).FindOneAndUpdate(ctx, filter, update, opts).Decode(&account)

		if errors.Is(err, mongo.ErrNoDocuments) {
			continue
		}
		if mongo.IsDuplicateKeyError(err) {
			// The unique index is on the address and its validity: accounts older than the check of the address can share
			// one, valid for one of them only.
			err = errAddressOfTwoAccounts
		}
		if err != nil {
			log.DatabaseOperationError(ctx, err, "FindOneAndUpdate", collection)
			errs = append(errs, err)
			continue
		}

		userID := account.ID.Hex()
		if collection == DisabledUserCollection {
			userID = account.UserID.Hex()
		}
		if !slices.Contains(userIDs, userID) {
			userIDs = append(userIDs, userID)
		}
	}

	return userIDs, errors.Join(errs...)
}
