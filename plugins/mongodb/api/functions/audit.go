package functions

import (
	"context"

	"github.com/cygy-solutions/ginamite/api/route/audit"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
)

// Audit stores the audit log in a database. It is an audit.Storage. Create it with NewAudit.
type Audit struct {
	database func() store.Database
}

var _ audit.Storage = (*Audit)(nil)

// NewAudit returns the storage of the audit log working on the database returned by the function, which is called each
// time the storage needs the database.
func NewAudit(database func() store.Database) *Audit {
	return &Audit{database: database}
}

// WriteAuditLine saves a line of the audit log.
func (s *Audit) WriteAuditLine(ctx context.Context, line audit.Line) error {
	document := model.AuditLine{
		Manager: line.Manager,
		ByKey:   line.ByKey,
		Action:  line.Action,
		Object:  line.Object,
		Values:  line.Values,
		Date:    line.Date,
	}

	return document.Save(ctx, s.database())
}

// GetAuditLines returns a page of the lines of the audit log selected by the filter, latest first.
func (s *Audit) GetAuditLines(ctx context.Context, filter audit.Filter, offset, limit int64) (any, error) {
	return model.GetAuditLines(ctx, filter.Manager, filter.Object, offset, limit, s.database())
}
