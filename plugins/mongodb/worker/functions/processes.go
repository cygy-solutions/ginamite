package functions

import (
	"context"

	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/document"
)

// RemoveUndatedProcesses deletes the update property and forgot password processes saved without createdAt, before
// they expired: the TTL index of createdAt never deletes them. Their users ask for a new one. A failure is logged by
// the database.
func (f *Functions) RemoveUndatedProcesses(ctx context.Context) {
	selector := bson.M{"createdAt": bson.M{"$exists": false}}
	for _, collection := range []string{model.UpdatePropertyProcessCollection, model.ForgotPasswordProcessCollection} {
		_, _ = document.DeleteDocumentsBySelector(ctx, collection, selector, f.database())
	}
}
