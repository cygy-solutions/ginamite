package model

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/document"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestUpdatePropertyProcess_Document(t *testing.T) {
	t.Parallel()

	testDocument(t, UpdatePropertyProcessCollection, func() document.Document { return &UpdatePropertyProcess{} })
}

func TestNewUpdatePropertyProcess(t *testing.T) {
	t.Parallel()

	id, hex := savedID()

	before := time.Now()
	process, err := NewUpdatePropertyProcess(hex, "type", "value")
	if err != nil {
		t.Fatal(err)
	}
	if process.UserID != id || process.Type != "type" || process.Value != "value" || process.Tries != 0 || len(process.Code) != 64 {
		t.Errorf("got %+v", process)
	}
	if process.CreatedAt.Before(before) || process.CreatedAt.After(time.Now()) {
		t.Errorf("createdAt = %v, want the time of the creation", process.CreatedAt)
	}

	other, _ := NewUpdatePropertyProcess(hex, "type", "value")
	if other.Code == process.Code {
		t.Error("each process needs its own code")
	}

	if _, err := NewUpdatePropertyProcess("nope", "type", "value"); err == nil {
		t.Error("an invalid user ID must be rejected")
	}
}

func TestNewProcesses(t *testing.T) {
	t.Parallel()

	_, hex := savedID()

	tests := []struct {
		name      string
		create    func() (*UpdatePropertyProcess, error)
		wantType  string
		wantValue string
	}{
		{"password", func() (*UpdatePropertyProcess, error) { return NewUpdatePasswordProcess(hex, "hash") }, authentication.ProcessUpdatePassword, "hash"},
		{"email address", func() (*UpdatePropertyProcess, error) {
			return NewUpdateEmailAddressProcess(hex, "john@example.com", "a@example.com")
		}, authentication.ProcessUpdateEmailAddress, "a@example.com"},
		{"new email address", func() (*UpdatePropertyProcess, error) {
			return NewApplyEmailAddressProcess(hex, "john@example.com", "a@example.com")
		}, authentication.ProcessApplyEmailAddress, "a@example.com"},
		{"valid email address", func() (*UpdatePropertyProcess, error) { return NewUpdateValidEmailAddressProcess(hex, "a@example.com") }, authentication.ProcessVerifyEmailAddress, "a@example.com"},
		{"delete account", func() (*UpdatePropertyProcess, error) { return NewDeleteAccountProcess(hex) }, authentication.ProcessDeleteAccount, "true"},
		{"disable account", func() (*UpdatePropertyProcess, error) { return NewDisableAccountProcess(hex) }, authentication.ProcessDisableAccount, "true"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			process, err := tt.create()
			if err != nil || process.Type != tt.wantType || process.Value != tt.wantValue {
				t.Errorf("got %+v, %v", process, err)
			}
		})
	}
}

func TestUpdatePropertyProcess_Get(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()

	tests := []struct {
		name     string
		call     func(p *UpdatePropertyProcess, db *mock.Database) error
		wantType string
	}{
		{"by type", func(p *UpdatePropertyProcess, db *mock.Database) error {
			return p.GetByUserIDAndType(ctx, hex, "custom", db)
		}, "custom"},
		{"password", func(p *UpdatePropertyProcess, db *mock.Database) error {
			return p.GetUpdatePasswordProcessByUserID(ctx, hex, db)
		}, authentication.ProcessUpdatePassword},
		{"email address", func(p *UpdatePropertyProcess, db *mock.Database) error {
			return p.GetUpdateEmailAddressProcessByUserID(ctx, hex, db)
		}, authentication.ProcessUpdateEmailAddress},
		{"valid email address", func(p *UpdatePropertyProcess, db *mock.Database) error {
			return p.GetUpdateValidEmailAddressProcessByUserID(ctx, hex, db)
		}, authentication.ProcessVerifyEmailAddress},
		{"delete account", func(p *UpdatePropertyProcess, db *mock.Database) error {
			return p.GetDeleteAccountProcessByUserID(ctx, hex, db)
		}, authentication.ProcessDeleteAccount},
		{"disable account", func(p *UpdatePropertyProcess, db *mock.Database) error {
			return p.GetDisableAccountProcessByUserID(ctx, hex, db)
		}, authentication.ProcessDisableAccount},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			db.Coll(UpdatePropertyProcessCollection).One = mock.Result{Value: bson.M{"_id": mustObjectID(), "code": "abc"}}

			process := &UpdatePropertyProcess{}
			if err := tt.call(process, db); err != nil || process.Code != "abc" {
				t.Fatalf("got %+v, %v", process, err)
			}
			checkCall(t, db, UpdatePropertyProcessCollection, "FindOne", bson.D{{Key: "userId", Value: id}, {Key: "type", Value: tt.wantType}})

			db.Coll(UpdatePropertyProcessCollection).Err = errBoom
			if err := tt.call(process, db); !errors.Is(err, errBoom) {
				t.Errorf("err = %v", err)
			}
		})
	}

	if err := (&UpdatePropertyProcess{}).GetByUserIDAndType(ctx, "nope", "t", mock.NewDatabase("app")); err == nil {
		t.Error("an invalid user ID must be rejected")
	}
}

func TestUpdatePropertyProcess_Increment(t *testing.T) {
	t.Parallel()

	id, hex := savedID()
	process := &UpdatePropertyProcess{}
	_ = process.SetID(hex)

	db := mock.NewDatabase("app")
	if err := process.Increment(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	checkUpdate(t, db, UpdatePropertyProcessCollection, id, bson.M{"$inc": bson.M{"tries": 1}})
}

func TestUpdatePropertyProcess_AcceptUpdateEmailAddress(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	process, err := NewUpdateEmailAddressProcess(hex, "john@example.com", "new@example.com")
	if err != nil {
		t.Fatal(err)
	}
	process.ID = id

	db := mock.NewDatabase("app")
	apply, err := process.AcceptUpdateEmailAddress(ctx, db)
	if err != nil || !apply.IsSaved() || apply.ID == id || apply.Code == process.Code || apply.Type != authentication.ProcessApplyEmailAddress ||
		apply.UserID != process.UserID || apply.FormerValue != "john@example.com" || apply.Value != "new@example.com" {
		t.Fatalf("got %+v, %v, want the process applying the address", apply, err)
	}
	checkCall(t, db, UpdatePropertyProcessCollection, "UpdateMany",
		bson.M{"_id": id, "type": authentication.ProcessUpdateEmailAddress},
		bson.M{"$set": bson.M{"type": authentication.ProcessCancelEmailAddress, "createdAt": apply.CreatedAt}})

	// Cancelled, or accepted, in the meantime: the new process is deleted.
	db.Coll(UpdatePropertyProcessCollection).UpdateResult = &mongo.UpdateResult{}
	if _, err := process.AcceptUpdateEmailAddress(ctx, db); !IsNotFound(err) {
		t.Errorf("err = %v, want a not found error", err)
	}
	checkCall(t, db, UpdatePropertyProcessCollection, "DeleteOne")

	db = mock.NewDatabase("app")
	db.Coll(UpdatePropertyProcessCollection).Errs = map[string]error{"InsertOne": errBoom}
	if _, err := process.AcceptUpdateEmailAddress(ctx, db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want the failure to save the new process", err)
	}

	process.Type = authentication.ProcessCancelEmailAddress
	db = mock.NewDatabase("app")
	if _, err := process.AcceptUpdateEmailAddress(ctx, db); !IsNotFound(err) || len(db.Coll(UpdatePropertyProcessCollection).Calls()) != 0 {
		t.Errorf("err = %v, want a not found error and no call for a process already accepted", err)
	}
}

func TestDeleteUpdatePropertyProcesses(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()

	tests := []struct {
		name     string
		call     func(db *mock.Database) error
		wantType any
	}{
		{"by type", func(db *mock.Database) error {
			return DeleteUpdatePropertyProcessByUserIDAndType(ctx, hex, "custom", db)
		}, "custom"},
		{"password", func(db *mock.Database) error { return DeleteUpdatePasswordProcessByUserID(ctx, hex, db) }, authentication.ProcessUpdatePassword},
		{"email address", func(db *mock.Database) error { return DeleteUpdateEmailAddressProcessByUserID(ctx, hex, db) }, bson.M{"$in": updateEmailAddressTypes}},
		{"valid email address", func(db *mock.Database) error { return DeleteUpdateValidEmailAddressProcessByUserID(ctx, hex, db) }, authentication.ProcessVerifyEmailAddress},
		{"delete account", func(db *mock.Database) error { return DeleteDeleteAccountProcessByUserID(ctx, hex, db) }, authentication.ProcessDeleteAccount},
		{"disable account", func(db *mock.Database) error { return DeleteDisableAccountProcessByUserID(ctx, hex, db) }, authentication.ProcessDisableAccount},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			if err := tt.call(db); err != nil {
				t.Fatal(err)
			}
			checkCall(t, db, UpdatePropertyProcessCollection, "DeleteMany", bson.D{{Key: "userId", Value: id}, {Key: "type", Value: tt.wantType}})
		})
	}

	if err := DeleteUpdatePropertyProcessByUserIDAndType(ctx, "nope", "t", mock.NewDatabase("app")); err == nil {
		t.Error("an invalid user ID must be rejected")
	}
}

// The process of a new password is deleted once the others are, and kept if their deletion fails.
func TestDeleteUpdatePropertyProcessesByUserID(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id, hex := savedID()
	others := bson.D{{Key: "userId", Value: id}, {Key: "type", Value: bson.M{"$ne": authentication.ProcessUpdatePassword}}}
	password := bson.D{{Key: "userId", Value: id}, {Key: "type", Value: authentication.ProcessUpdatePassword}}

	for name, tt := range map[string]struct {
		err  error
		want []any
	}{
		"success":             {want: []any{others, password}},
		"error on the others": {err: errBoom, want: []any{others}},
	} {
		db := mock.NewDatabase("app")
		db.Coll(UpdatePropertyProcessCollection).Err = tt.err
		if err := DeleteUpdatePropertyProcessesByUserID(ctx, hex, db); !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", name, err, tt.err)
		}

		var deleted []any
		for _, call := range db.Coll(UpdatePropertyProcessCollection).Calls() {
			if call.Method != "DeleteMany" {
				t.Errorf("%s: method = %q, want DeleteMany", name, call.Method)
			}
			deleted = append(deleted, call.Args[0])
		}
		if !reflect.DeepEqual(deleted, tt.want) {
			t.Errorf("%s: deleted = %v, want %v", name, deleted, tt.want)
		}
	}

	if err := DeleteUpdatePropertyProcessesByUserID(ctx, "nope", mock.NewDatabase("app")); err == nil {
		t.Error("an invalid user ID must be rejected")
	}
}
