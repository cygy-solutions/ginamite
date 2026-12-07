package contact

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/route/audit"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
)

//nolint:paralleltest // changes contact.testStorage
func TestGetAdminContacts(t *testing.T) {
	setup(t)

	if got := serve(GetAdminContacts, http.MethodGet, "/", "", withoutStorage); got != http.StatusInternalServerError {
		t.Errorf("no storage: status = %d, want %d", got, http.StatusInternalServerError)
	}

	var gotOffset, gotLimit int64
	testStorage.list = func(_ context.Context, offset, limit int64) (any, error) {
		gotOffset, gotLimit = offset, limit
		return []string{"c"}, nil
	}
	if got := serve(GetAdminContacts, http.MethodGet, "/?offset=2&limit=5", "", request.VerifyLimitAndOffset(0, 10, 50)); got != http.StatusOK {
		t.Fatalf("status = %d, want %d", got, http.StatusOK)
	}
	if gotOffset != 2 || gotLimit != 5 {
		t.Errorf("offset, limit = %d, %d, want 2, 5", gotOffset, gotLimit)
	}

	testStorage.list = func(context.Context, int64, int64) (any, error) { return nil, errors.New("boom") }
	if got := serve(GetAdminContacts, http.MethodGet, "/", "", withoutStorage); got != http.StatusInternalServerError {
		t.Errorf("failing function: status = %d, want %d", got, http.StatusInternalServerError)
	}
}

//nolint:paralleltest // changes contact.testStorage
func TestGetAdminContact(t *testing.T) {
	setup(t)

	if got := serve(GetAdminContact, http.MethodGet, "/1", "", withoutStorage); got != http.StatusInternalServerError {
		t.Errorf("no storage: status = %d, want %d", got, http.StatusInternalServerError)
	}

	var gotID string
	testStorage.get = func(_ context.Context, id string) (any, error) {
		gotID = id
		return "c", nil
	}
	if got := serve(GetAdminContact, http.MethodGet, "/abc", ""); got != http.StatusOK || gotID != "abc" {
		t.Errorf("status = %d, id = %q, want 200 and abc", got, gotID)
	}

	testStorage.get = func(context.Context, string) (any, error) { return nil, errors.New("boom") }
	if got := serve(GetAdminContact, http.MethodGet, "/abc", ""); got != http.StatusInternalServerError {
		t.Errorf("failing function: status = %d, want %d", got, http.StatusInternalServerError)
	}

	testStorage.get = func(context.Context, string) (any, error) { return nil, commonErrors.ErrNotFound }
	if got := serve(GetAdminContact, http.MethodGet, "/abc", ""); got != http.StatusNotFound {
		t.Errorf("missing contact: status = %d, want %d", got, http.StatusNotFound)
	}
}

//nolint:paralleltest // changes contact.testStorage
func TestUpdate(t *testing.T) {
	setup(t)

	if got := serve(Update, http.MethodPut, "/1", `{"done":true}`, withoutStorage); got != http.StatusInternalServerError {
		t.Errorf("no storage: status = %d, want %d", got, http.StatusInternalServerError)
	}

	var gotID string
	var gotDone bool
	testStorage.update = func(_ context.Context, id string, done bool) error {
		gotID, gotDone = id, done
		return nil
	}
	if got := serve(Update, http.MethodPut, "/abc", `{"done":true}`); got != http.StatusOK || gotID != "abc" || !gotDone {
		t.Errorf("status = %d, id = %q, done = %v, want 200, abc, true", got, gotID, gotDone)
	}

	testStorage.update = func(context.Context, string, bool) error { return errors.New("boom") }
	if got := serve(Update, http.MethodPut, "/abc", `{"done":true}`); got != http.StatusInternalServerError {
		t.Errorf("failing function: status = %d, want %d", got, http.StatusInternalServerError)
	}

	testStorage.update = func(context.Context, string, bool) error { return commonErrors.ErrNotFound }
	if got := serve(Update, http.MethodPut, "/abc", `{"done":true}`); got != http.StatusNotFound {
		t.Errorf("missing contact: status = %d, want %d", got, http.StatusNotFound)
	}
}

// auditLines is an audit.Storage keeping the lines written.
type auditLines struct{ lines []audit.Line }

func (a *auditLines) WriteAuditLine(_ context.Context, line audit.Line) error {
	a.lines = append(a.lines, line)

	return nil
}

func (a *auditLines) GetAuditLines(context.Context, audit.Filter, int64, int64) (any, error) {
	return nil, nil
}

//nolint:paralleltest // changes contact.testStorage
func TestUpdate_Audit(t *testing.T) {
	setup(t)

	lines := &auditLines{}
	if got := serve(Update, http.MethodPut, "/abc", `{"done":true}`, audit.Inject(lines)); got != http.StatusOK {
		t.Fatalf("status = %d, want %d", got, http.StatusOK)
	}
	if len(lines.lines) != 1 || lines.lines[0].Action != "contact.update" || lines.lines[0].Object != "contact/abc" || lines.lines[0].Values["done"] != true {
		t.Errorf("lines = %+v", lines.lines)
	}
}
