package functions

import (
	"context"
	"testing"

	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"
)

//nolint:paralleltest,tparallel // the subtests share the state of the test
func TestCreateNewProcesses(t *testing.T) {
	t.Parallel()

	userID := bson.NewObjectID()

	tests := []struct {
		name     string
		create   func(p *Processes, ctx context.Context, userID string) (string, string, error)
		wantType string
	}{
		{"delete account", (*Processes).CreateNewDeleteAccountProcess, authentication.ProcessDeleteAccount},
		{"disable account", (*Processes).CreateNewDisableAccountProcess, authentication.ProcessDisableAccount},
		{"verify email address", func(p *Processes, ctx context.Context, userID string) (string, string, error) {
			return p.CreateNewVerifyEmailAddressProcess(ctx, userID, "john@example.com")
		}, authentication.ProcessVerifyEmailAddress},
		{"update password", func(p *Processes, ctx context.Context, userID string) (string, string, error) {
			return p.CreateNewUpdatePasswordProcess(ctx, userID, "hash")
		}, authentication.ProcessUpdatePassword},
		{"update email address", func(p *Processes, ctx context.Context, userID string) (string, string, error) {
			return p.CreateNewUpdateEmailAddressProcess(ctx, userID, "john@example.com", "new@example.com")
		}, authentication.ProcessUpdateEmailAddress},
		{"apply email address", func(p *Processes, ctx context.Context, userID string) (string, string, error) {
			return p.CreateNewApplyEmailAddressProcess(ctx, userID, "john@example.com", "new@example.com")
		}, authentication.ProcessApplyEmailAddress},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := mock.NewDatabase("app")
			c, p := context.Background(), processesOn(db)

			id, code, err := tt.create(p, c, userID.Hex())
			if err != nil || id == "" || len(code) != 64 {
				t.Fatalf("got %q, %q, %v", id, code, err)
			}

			// The existing process is deleted, then the new one is saved.
			methods := calls(db, model.UpdatePropertyProcessCollection)
			if len(methods) != 2 || methods[0] != "DeleteMany" || methods[1] != "InsertOne" {
				t.Fatalf("calls = %v", methods)
			}
			saved := db.Coll(model.UpdatePropertyProcessCollection).LastCall().Args[0].(*model.UpdatePropertyProcess)
			if saved.Type != tt.wantType || saved.UserID != userID || saved.Code != code || saved.GetID() != id {
				t.Errorf("process = %+v", saved)
			}

			// Errors.
			if _, _, err := tt.create(p, c, "nope"); err == nil {
				t.Error("an invalid user ID must be rejected")
			}

			db.Coll(model.UpdatePropertyProcessCollection).Errs = map[string]error{"DeleteMany": errBoom}
			if _, _, err := tt.create(p, c, userID.Hex()); err == nil {
				t.Error("a failure to delete the existing process must be reported")
			}

			db.Coll(model.UpdatePropertyProcessCollection).Errs = map[string]error{"InsertOne": errBoom}
			if _, _, err := tt.create(p, c, userID.Hex()); err == nil {
				t.Error("a failure to save the process must be reported")
			}
		})
	}
}

func TestCreateProcess_NothingToDelete(t *testing.T) {
	t.Parallel()

	// A "not found" error from the deletion is not a failure.
	db := mock.NewDatabase("app")
	c, p := context.Background(), processesOn(db)

	deleteNothing := func(context.Context, string, store.Database) error { return commonErrors.ErrNotFound }
	id, _, err := p.createProcess(c, bson.NewObjectID().Hex(), deleteNothing, func() (*model.UpdatePropertyProcess, error) {
		return model.NewDeleteAccountProcess(bson.NewObjectID().Hex())
	})
	if err != nil || id == "" {
		t.Errorf("got %q, %v", id, err)
	}
}

func TestVerifyProcess(t *testing.T) {
	t.Parallel()

	processID := bson.NewObjectID()
	userID := bson.NewObjectID()

	newDB := func(tries uint) *mock.Database {
		db := mock.NewDatabase("app")
		db.Coll(model.UpdatePropertyProcessCollection).One = mock.Result{Value: bson.M{"_id": processID, "userId": userID, "type": "custom", "code": "right", "value": "stored", "formerValue": "former", "tries": int64(tries)}}

		return db
	}

	t.Run("right key", func(t *testing.T) {
		t.Parallel()

		c, p := context.Background(), processesOn(newDB(0))
		got, err := p.VerifyProcess(c, processID.Hex(), "right")
		if want := (authentication.Process{UserID: userID.Hex(), Type: "custom", Value: "stored", FormerValue: "former"}); err != nil || got != want {
			t.Errorf("got %+v, %v, want %+v", got, err, want)
		}
	})

	t.Run("wrong key increments the tries", func(t *testing.T) {
		t.Parallel()

		db := newDB(0)
		c, p := context.Background(), processesOn(db)

		if _, err := p.VerifyProcess(c, processID.Hex(), "wrong"); !commonErrors.IsNotFound(err) {
			t.Errorf("err = %v", err)
		}
		checkUpdate(t, db, model.UpdatePropertyProcessCollection, processID, bson.M{"$inc": bson.M{"tries": 1}})
	})

	t.Run("third wrong key deletes the process", func(t *testing.T) {
		t.Parallel()

		db := newDB(2)
		c, p := context.Background(), processesOn(db)

		if _, err := p.VerifyProcess(c, processID.Hex(), "wrong"); !commonErrors.IsNotFound(err) {
			t.Errorf("err = %v", err)
		}
		checkCall(t, db, model.UpdatePropertyProcessCollection, "DeleteOne")
	})

	t.Run("third wrong key deletes every step of an update of the email address", func(t *testing.T) {
		t.Parallel()

		db := mock.NewDatabase("app")
		db.Coll(model.UpdatePropertyProcessCollection).One = mock.Result{Value: bson.M{"_id": processID, "userId": userID, "type": authentication.ProcessApplyEmailAddress, "code": "right", "tries": int64(2)}}

		if _, err := processesOn(db).VerifyProcess(context.Background(), processID.Hex(), "wrong"); !commonErrors.IsNotFound(err) {
			t.Errorf("err = %v", err)
		}
		checkCall(t, db, model.UpdatePropertyProcessCollection, "DeleteMany")
	})

	t.Run("failures to count the try are only logged", func(t *testing.T) {
		t.Parallel()

		for _, tries := range []uint{0, 2} {
			db := newDB(tries)
			db.Coll(model.UpdatePropertyProcessCollection).Errs = map[string]error{"UpdateByID": errBoom, "DeleteOne": errBoom}
			c, p := context.Background(), processesOn(db)

			if _, err := p.VerifyProcess(c, processID.Hex(), "wrong"); !commonErrors.IsNotFound(err) {
				t.Errorf("tries %d: err = %v", tries, err)
			}
		}
	})

	t.Run("unknown process", func(t *testing.T) {
		t.Parallel()

		c, p := context.Background(), processesOn(mock.NewDatabase("app"))
		if _, err := p.VerifyProcess(c, processID.Hex(), "right"); !commonErrors.IsNotFound(err) {
			t.Errorf("err = %v", err)
		}
		if _, err := p.VerifyProcess(c, "nope", "right"); err == nil {
			t.Error("an invalid process ID must be rejected")
		}
	})
}

func TestAcceptUpdateEmailAddressProcess(t *testing.T) {
	t.Parallel()

	id, userID := bson.NewObjectID(), bson.NewObjectID()
	db := mock.NewDatabase("app")
	db.Coll(model.UpdatePropertyProcessCollection).One = mock.Result{Value: bson.M{"_id": id, "userId": userID, "type": authentication.ProcessUpdateEmailAddress, "code": "accept"}}
	c, p := context.Background(), processesOn(db)

	applyID, applyKey, err := p.AcceptUpdateEmailAddressProcess(c, id.Hex())
	if err != nil || applyID == "" || applyID == id.Hex() || len(applyKey) != 64 {
		t.Errorf("got %q, %q, %v, want a new process", applyID, applyKey, err)
	}

	db.Coll(model.UpdatePropertyProcessCollection).Errs = map[string]error{"InsertOne": errBoom}
	if _, _, err := p.AcceptUpdateEmailAddressProcess(c, id.Hex()); err == nil {
		t.Error("a failure to save the new process must be reported")
	}
	if _, _, err := processesOn(mock.NewDatabase("app")).AcceptUpdateEmailAddressProcess(c, id.Hex()); !commonErrors.IsNotFound(err) {
		t.Errorf("err = %v, want a not found error for an unknown process", err)
	}
}

func TestDeleteUpdateEmailAddressProcessesByUserID(t *testing.T) {
	t.Parallel()

	db := mock.NewDatabase("app")
	if err := processesOn(db).DeleteUpdateEmailAddressProcessesByUserID(context.Background(), bson.NewObjectID().Hex()); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, model.UpdatePropertyProcessCollection, "DeleteMany")
}

func TestDeleteProcessByID(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	db := mock.NewDatabase("app")
	c, p := context.Background(), processesOn(db)

	if err := p.DeleteProcessByID(c, id.Hex()); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, model.UpdatePropertyProcessCollection, "DeleteOne", bson.D{{Key: "_id", Value: id}})

	if err := p.DeleteProcessByID(c, "nope"); err == nil {
		t.Error("an invalid ID must be rejected")
	}
}
