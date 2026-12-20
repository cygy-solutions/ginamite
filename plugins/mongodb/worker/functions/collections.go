package functions

import (
	"context"
	"errors"
	"fmt"

	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// CreateCollections creates the collections. It stops once ctx is done.
func (f *Functions) CreateCollections(ctx context.Context, collections []CollectionToCreate) {
	db := f.database()

	for _, collection := range collections {
		if ctx.Err() != nil {
			return
		}

		// A nil builder must not be given to the driver: it would panic when listing its options.
		var opts []options.Lister[options.CreateCollectionOptions]
		if collection.Options != nil {
			opts = append(opts, collection.Options)
		}

		err := db.CreateCollection(ctx, collection.Name, opts...)
		switch {
		case err == nil, isCanceled(ctx, err):
		case isNamespaceExists(err):
			// The server accepts the creation of a collection that exists with the same options, so this one has
			// other options, such as an older collation. The collection works: it is left as it is, because
			// recreating it would move its data and its indexes at each start of every worker.
			log.Warn("mongoDB collection already exists with other options",
				"error", err.Error(),
				"collection", collection.Name,
			)
		default:
			log.Error("create mongoDB collection",
				"error", err.Error(),
				"collection", collection.Name,
			)
		}
	}
}

// isNamespaceExists reports whether the error of the driver is the one of the server for a collection that already
// exists with other options.
func isNamespaceExists(err error) bool {
	var commandError mongo.CommandError

	return errors.As(err, &commandError) && commandError.HasErrorCode(errorCodeNamespaceExists)
}

// RemoveCollections removes the collections, with their indexes. A collection that is already gone is skipped. It
// stops once ctx is done.
func (f *Functions) RemoveCollections(ctx context.Context, collections []string) {
	db := f.database()

	for _, collection := range collections {
		if ctx.Err() != nil {
			return
		}

		err := db.Collection(collection).Drop(ctx)
		if err != nil && !isCanceled(ctx, err) && !IsNotFound(err, errorCodeNamespaceNotFound, fmt.Sprintf("collection not found with name [%s]", collection)) {
			log.Error("delete mongoDB collection",
				"error", err.Error(),
				"collection", collection,
			)
		}
	}
}

// RemoveUnusedCollections removes the unused collections.
func (f *Functions) RemoveUnusedCollections(ctx context.Context) {
	collectionsToRemove := []string{}
	f.RemoveCollections(ctx, collectionsToRemove)
}

// CreateAllCollections creates the collections.
func (f *Functions) CreateAllCollections(ctx context.Context) {
	collectionOptions := options.CreateCollection().
		SetCollation(&options.Collation{
			Locale:          "fr",
			Strength:        1,
			NumericOrdering: false,
		})

	collections := []CollectionToCreate{
		{
			Name: model.AuditCollection,
		},
		{
			Name: model.AuthTokenCollection,
		},
		{
			Name:    model.DeletedUserCollection,
			Options: collectionOptions,
		},
		{
			Name:    model.DisabledUserCollection,
			Options: collectionOptions,
		},
		{
			Name: model.ForgotPasswordProcessCollection,
		},
		{
			Name: model.IPLocationCollection,
		},
		{
			Name: model.ProcessedMessageCollection,
		},
		{
			Name: model.UpdatePropertyProcessCollection,
		},
		{
			Name:    model.UserCollection,
			Options: collectionOptions,
		},
	}

	f.CreateCollections(ctx, collections)
}

const (
	// errorCodeNamespaceExists is the code of the MongoDB error returned for a collection that exists with other
	// options.
	errorCodeNamespaceExists = 48

	// errorCodeNamespaceNotFound is the code of the MongoDB error returned for a collection that does not exist.
	errorCodeNamespaceNotFound = 26

	// errorCodeIndexNotFound is the code of the MongoDB error returned for an index that does not exist.
	errorCodeIndexNotFound = 27
)

// isCanceled reports whether the error comes from the cancellation of the work, such as a worker stopped during its
// start: it is not logged as an error.
func isCanceled(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled)
}

// IsNotFound reports whether the error of the driver means that the collection or the index does not exist: it has
// the code of the server, or the message of the driver.
func IsNotFound(err error, code int, message string) bool {
	var commandError mongo.CommandError
	if errors.As(err, &commandError) && commandError.HasErrorCode(code) {
		return true
	}

	return err.Error() == message
}
