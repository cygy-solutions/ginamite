package functions

import (
	"errors"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/api/route/audit"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"
)

func TestAudit_WriteAuditLine(t *testing.T) {
	t.Parallel()

	db := mock.NewDatabase("app")
	storage := NewAudit(func() store.Database { return db })

	date := time.Now()
	line := audit.Line{Manager: "m", Action: "user.settings.update", Object: "user/u", Values: map[string]any{"locale": "fr"}, Date: date}
	if err := storage.WriteAuditLine(ctx, line); err != nil {
		t.Fatal(err)
	}

	saved := db.Coll(model.AuditCollection).LastCall().Args[0].(*model.AuditLine)
	if saved.Manager != "m" || saved.ByKey || saved.Action != "user.settings.update" || saved.Object != "user/u" || saved.Values["locale"] != "fr" || !saved.Date.Equal(date) {
		t.Errorf("line = %+v", saved)
	}

	db.Coll(model.AuditCollection).Err = errBoom
	if err := storage.WriteAuditLine(ctx, line); !errors.Is(err, errBoom) {
		t.Errorf("err = %v", err)
	}
}

func TestAudit_GetAuditLines(t *testing.T) {
	t.Parallel()

	db := mock.NewDatabase("app")
	db.Coll(model.AuditCollection).Docs = []any{model.AuditLine{Action: "user.disable"}}
	storage := NewAudit(func() store.Database { return db })

	got, err := storage.GetAuditLines(ctx, audit.Filter{Manager: "m"}, 0, 25)
	if lines, ok := got.([]model.AuditLine); err != nil || !ok || len(lines) != 1 || lines[0].Action != "user.disable" {
		t.Errorf("got %+v, %v", got, err)
	}
}
