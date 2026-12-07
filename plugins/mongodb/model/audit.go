package model

import (
	"context"
	"time"

	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/document"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
)

// AuditCollection is the name of the collection of the audit log.
const AuditCollection = "audit"

// AuditLine is a change of the audit log: who made it (a manager, or a key), the action, the object, the values and
// the time.
type AuditLine struct {
	ID      bson.ObjectID  `json:"id,omitempty" bson:"_id,omitempty"`
	Manager string         `json:"manager,omitempty" bson:"manager,omitempty"`
	ByKey   bool           `json:"by_key,omitempty" bson:"byKey,omitempty"`
	Action  string         `json:"action" bson:"action"`
	Object  string         `json:"object" bson:"object"`
	Values  map[string]any `json:"values,omitempty" bson:"values,omitempty"`
	Date    time.Time      `json:"date" bson:"date"`
}

// Save inserts the AuditLine document in the collection, returning an error if needed. The lines are never updated.
func (line *AuditLine) Save(ctx context.Context, db store.Database) error {
	_, err := db.Collection(AuditCollection).InsertOne(ctx, line)
	log.DatabaseOperationError(ctx, err, "InsertOne", AuditCollection)

	return err
}

// GetAuditLines returns a page of the lines of the manager and of the object, latest first: an empty manager or
// object selects every line.
func GetAuditLines(ctx context.Context, manager, object string, offset, limit int64, db store.Database) ([]AuditLine, error) {
	selector := bson.M{}
	if manager != "" {
		selector["manager"] = manager
	}
	if object != "" {
		selector["object"] = object
	}

	lines := []AuditLine{}
	err := document.GetDocumentsBySelectorAndSortWithOffsetAndLimit(ctx, &lines, AuditCollection, selector, []string{"-date"}, offset, limit, db)

	return lines, err
}
