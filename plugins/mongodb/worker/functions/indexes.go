package functions

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	// errorCodeIndexOptionsConflict is the code of the MongoDB error returned when an index of the same name exists
	// with other options.
	errorCodeIndexOptionsConflict = 85

	// errorCodeIndexKeySpecsConflict is the code of the MongoDB error returned when an index of the same name exists
	// with other keys or another specification.
	errorCodeIndexKeySpecsConflict = 86
)

// CreateIndexes creates the indexes of the collections. An index whose name is already used by an index with another
// definition, created by an older version, is dropped and created again with its new definition. It stops once ctx is
// done.
func (f *Functions) CreateIndexes(ctx context.Context, indexes []IndexToCreate) {
	db := f.database()

	for _, index := range indexes {
		if ctx.Err() != nil {
			return
		}

		view := db.Collection(index.Collection).Indexes()

		_, err := view.CreateOne(ctx, index.Index)
		if name := indexName(index.Index); err != nil && name != "" && isIndexConflict(err) {
			if err = replaceIndex(ctx, view, index.Collection, name, index.Index, err); err == nil {
				log.Info("mongoDB index replaced",
					"collection", index.Collection,
					"index", name,
				)
			}
		}
		if err != nil && !isCanceled(ctx, err) {
			log.Error("create mongoDB index",
				"error", err.Error(),
				"collection", index.Collection,
			)
		}
	}
}

// replaceIndex drops the index of the name and creates the index of the model. The server also refuses an index whose
// keys have an index of another name: the name is then missing, so no drop is sent (MongoDB would log a warning) and
// the error of the creation, createErr, is returned.
func replaceIndex(ctx context.Context, view store.IndexView, collection, name string, index mongo.IndexModel, createErr error) error {
	if !slices.Contains(listIndexNames(ctx, view, collection), name) {
		return createErr
	}

	if err := view.DropOne(ctx, name); err != nil {
		return fmt.Errorf("drop the index %q with another definition: %w", name, err)
	}

	_, err := view.CreateOne(ctx, index)

	return err
}

// indexName returns the name set in the options of the index, or "" if the driver generates it.
func indexName(index mongo.IndexModel) string {
	if index.Options == nil {
		return ""
	}

	opts := &options.IndexOptions{}
	for _, set := range index.Options.List() {
		if err := set(opts); err != nil {
			return ""
		}
	}
	if opts.Name == nil {
		return ""
	}

	return *opts.Name
}

// isIndexConflict reports whether the error of the driver means that an index of the same name exists with another
// definition.
func isIndexConflict(err error) bool {
	var serverError mongo.ServerError

	return errors.As(err, &serverError) &&
		(serverError.HasErrorCode(errorCodeIndexOptionsConflict) || serverError.HasErrorCode(errorCodeIndexKeySpecsConflict))
}

// RemoveIndexes removes indexes from the collections. Only the indexes that exist are dropped: MongoDB logs a warning
// for each drop of a missing index. The indexes of a collection that cannot be listed are not dropped. It stops once
// ctx is done.
func (f *Functions) RemoveIndexes(ctx context.Context, indexes []IndexToDelete) {
	db := f.database()
	existing := map[string][]string{} // the names of the indexes of each collection, listed once

	for _, index := range indexes {
		if ctx.Err() != nil {
			return
		}

		view := db.Collection(index.Collection).Indexes()

		names, listed := existing[index.Collection]
		if !listed {
			names = listIndexNames(ctx, view, index.Collection)
			existing[index.Collection] = names
		}
		if !slices.Contains(names, index.IndexName) {
			continue
		}

		err := view.DropOne(ctx, index.IndexName)
		// The index may be dropped by another worker since the listing.
		if err != nil && !isCanceled(ctx, err) && !IsNotFound(err, errorCodeIndexNotFound, fmt.Sprintf("index not found with name [%s]", index.IndexName)) {
			log.Error("delete mongoDB index",
				"error", err.Error(),
				"collection", index.Collection,
				"index", index.IndexName,
			)
		}
	}
}

// listIndexNames returns the names of the indexes of the collection, none if they cannot be listed (logged, unless
// the work is canceled).
func listIndexNames(ctx context.Context, view store.IndexView, collection string) []string {
	specs, err := view.ListSpecifications(ctx)
	if err != nil {
		if !isCanceled(ctx, err) {
			log.Error("list mongoDB indexes",
				"error", err.Error(),
				"collection", collection,
			)
		}

		return nil
	}

	names := make([]string, len(specs))
	for i, spec := range specs {
		names[i] = spec.Name
	}

	return names
}

// CreateAllIndexes checks the indexes of the collections. An index whose options changed is dropped then created
// again, such as the unique index of the IP of IPLocation or the TTL index of its updatedAt: the constraint is missing
// for a short while, harmless for a cache, but a duplicate inserted in that window makes the creation fail, which is
// only logged.
func (f *Functions) CreateAllIndexes(ctx context.Context) {
	indexes := []IndexToCreate{
		// Indexes of the collection "audit": the lines are read latest first, of a manager or of an object.
		{
			Collection: model.AuditCollection,
			Index: mongo.IndexModel{
				Keys:    bson.D{{Key: "date", Value: -1}},
				Options: options.Index().SetName("date_-1_1"),
			},
		},
		{
			Collection: model.AuditCollection,
			Index: mongo.IndexModel{
				Keys:    bson.D{{Key: "manager", Value: 1}, {Key: "date", Value: -1}},
				Options: options.Index().SetName("manager_1_date_-1_1"),
			},
		},
		{
			Collection: model.AuditCollection,
			Index: mongo.IndexModel{
				Keys:    bson.D{{Key: "object", Value: 1}, {Key: "date", Value: -1}},
				Options: options.Index().SetName("object_1_date_-1_1"),
			},
		},

		// Indexes of the collection "authTokens".
		{
			Collection: model.AuthTokenCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "userId",
						Value: 1,
					},
					{
						Key:   "createdAt",
						Value: -1,
					},
				},
				Options: options.Index().
					SetName("userId_1_createdAt_-1_1"),
			},
		},
		{
			Collection: model.AuthTokenCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "expiresAt",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("expiresAt_1_1"),
			},
		},

		// Indexes of the collection "deletedUsers".
		{
			Collection: model.DeletedUserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "userId",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("userId_1_1").
					SetUnique(true),
			},
		},

		// Indexes of the collection "disabledUsers".
		{
			Collection: model.DisabledUserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "userId",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("userId_1_1").
					SetUnique(true),
			},
		},
		{
			Collection: model.DisabledUserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "username",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("username_1_1").
					SetUnique(true),
			},
		},
		{
			Collection: model.DisabledUserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "privateInfos.email",
						Value: 1,
					},
					{
						Key:   "privateInfos.isEmailValid",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("privateInfos.email_1_privateInfos.isEmailValid_1_1").
					SetUnique(true),
			},
		},
		{
			Collection: model.DisabledUserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "identificationMethods.facebook.userId",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("identificationMethods.facebook.userId_1_1").
					SetUnique(true).
					SetPartialFilterExpression(bson.M{
						"identificationMethods.facebook.userId": bson.M{"$exists": true},
					}),
			},
		},
		{
			Collection: model.DisabledUserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "identificationMethods.google.userId",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("identificationMethods.google.userId_1_1").
					SetUnique(true).
					SetPartialFilterExpression(bson.M{
						"identificationMethods.google.userId": bson.M{"$exists": true},
					}),
			},
		},

		// Indexes of the collection "forgotPassword": a process expires model.ProcessTTL after its creation. The unique
		// index of userId had the TTL, which never expired anything: it is replaced.
		{
			Collection: model.ForgotPasswordProcessCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "userId",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("userId_1_1").
					SetUnique(true),
			},
		},
		{
			Collection: model.ForgotPasswordProcessCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "createdAt",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("createdAt_1_1").
					SetExpireAfterSeconds(model.ProcessTTL),
			},
		},

		// Indexes of the collection "IPLocation".
		{
			Collection: model.IPLocationCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "IP",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("IP_1_1").
					SetUnique(true),
			},
		},
		// The locations are kept LocationCacheDuration (geoip.cache_duration, one day by default): the geoip API has no
		// quota, and its sources change. A new duration replaces the index.
		{
			Collection: model.IPLocationCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "updatedAt",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("updatedAt_1_1").
					SetExpireAfterSeconds(expireAfterSeconds(f.locationCacheDuration())),
			},
		},

		// Index of the collection "processedMessages": the handled messages are forgotten after some days.
		{
			Collection: model.ProcessedMessageCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "createdAt",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("createdAt_1_1").
					SetExpireAfterSeconds(model.ProcessedMessageTTL),
			},
		},

		// Indexes of the collection "updateProperty": a process expires model.ProcessTTL after its creation.
		{
			Collection: model.UpdatePropertyProcessCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "userId",
						Value: 1,
					},
					{
						Key:   "type",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("userId_1_type_1_1").
					SetUnique(true),
			},
		},
		{
			Collection: model.UpdatePropertyProcessCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "createdAt",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("createdAt_1_1").
					SetExpireAfterSeconds(model.ProcessTTL),
			},
		},

		// Indexes of the collection "users".
		{
			Collection: model.UserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "username",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("username_1_1").
					SetUnique(true),
			},
		},
		{
			Collection: model.UserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "privateInfos.email",
						Value: 1,
					},
					{
						Key:   "privateInfos.isEmailValid",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("privateInfos.email_1_privateInfos.isEmailValid_1_1").
					SetUnique(true),
			},
		},
		{
			Collection: model.UserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "isAnonymous",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("isAnonymous_1_1"),
			},
		},
		{
			Collection: model.UserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "identificationMethods.facebook.userId",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("identificationMethods.facebook.userId_1_1").
					SetUnique(true).
					SetPartialFilterExpression(bson.M{
						"identificationMethods.facebook.userId": bson.M{"$exists": true},
					}),
			},
		},
		{
			Collection: model.UserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "identificationMethods.google.userId",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("identificationMethods.google.userId_1_1").
					SetUnique(true).
					SetPartialFilterExpression(bson.M{
						"identificationMethods.google.userId": bson.M{"$exists": true},
					}),
			},
		},
		{
			Collection: model.UserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "_id",
						Value: 1,
					},
					{
						Key:   "notifications",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("_id_1_notifications_1_1"),
			},
		},
		{
			Collection: model.UserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "abilities",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("abilities_1_1"),
			},
		},
		{
			Collection: model.UserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "lastLogin",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("lastLogin_1_1").
					SetSparse(true),
			},
		},
		{
			Collection: model.UserCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "registrationInfos.date",
						Value: 1,
					},
					{
						Key:   "lastLogin",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("registrationInfos.date_1_lastLogin_1_1"),
			},
		},

		// Indexes of the collection "contact".
		{
			Collection: model.ContactCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "createdAt",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("createdAt_1_1"),
			},
		},

		// Indexes of the collection "notifications".
		{
			Collection: model.NotificationCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "userId",
						Value: 1,
					},
					{
						Key:   "createdAt",
						Value: -1,
					},
				},
				Options: options.Index().
					SetName("userId_1_createdAt_-1_1"),
			},
		},
		{
			Collection: model.NotificationCollection,
			Index: mongo.IndexModel{
				Keys: bson.D{
					{
						Key:   "userId",
						Value: 1,
					},
					{
						Key:   "read",
						Value: 1,
					},
				},
				Options: options.Index().
					SetName("userId_1_read_1_1"),
			},
		},
	}

	f.CreateIndexes(ctx, indexes)
}

// RemoveUnusedIndexes removes some indexes from the collections.
func (f *Functions) RemoveUnusedIndexes(ctx context.Context) {
	indexes := []IndexToDelete{
		// Indexes of the collection "authTokens".
		{
			Collection: model.AuthTokenCollection,
			IndexName:  "userId_1_createdAt_-1",
		},
		{
			Collection: model.AuthTokenCollection,
			IndexName:  "expiresAt_1",
		},

		// Indexes of the collection "deletedUsers".
		{
			Collection: model.DeletedUserCollection,
			IndexName:  "userId_1",
		},

		// Indexes of the collection "disabledUsers".
		{
			Collection: model.DisabledUserCollection,
			IndexName:  "privateInfos.email_1_1",
		},

		// Indexes of the collection "forgotPassword".
		{
			Collection: model.ForgotPasswordProcessCollection,
			IndexName:  "userId_1",
		},

		// Indexes of the collection "IPLocation".
		{
			Collection: model.IPLocationCollection,
			IndexName:  "IP_1",
		},

		// Indexes of the collection "notifications".
		{
			Collection: model.NotificationCollection,
			IndexName:  "userId_1_unread_1_1",
		},

		// Indexes of the collection "updateProperty".
		{
			Collection: model.UpdatePropertyProcessCollection,
			IndexName:  "userId_1_type_1",
		},
		{
			Collection: model.UpdatePropertyProcessCollection,
			IndexName:  "userIdtype_1",
		},
		{
			Collection: model.UpdatePropertyProcessCollection,
			IndexName:  "userIdtype_1_1",
		},

		// Indexes of the collection "users".
		{
			Collection: model.UserCollection,
			IndexName:  "username_1_enabled_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "privateInfos.email_1_enabled_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "isAnonymous_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "identificationMethods.facebook.userId_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "identificationMethods.google.userId_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "notifications_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "abilities_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "username_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "privateInfos.email_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "privateInfos.email_1_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "_id_1_notifications_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "username_1_enabled_1_1",
		},
		{
			Collection: model.UserCollection,
			IndexName:  "privateInfos.email_1_enabled_1_1",
		},
	}

	f.RemoveIndexes(ctx, indexes)
}

// expireAfterSeconds returns the duration in seconds for a TTL index, at most math.MaxInt32.
func expireAfterSeconds(d time.Duration) int32 {
	seconds := int64(d / time.Second)
	if seconds > math.MaxInt32 {
		return math.MaxInt32
	}

	return int32(seconds) //nolint:gosec // bounded above by math.MaxInt32, and the durations are positive
}
