package model

import (
	"context"
	"slices"
	"time"

	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/common/random"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/document"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
)

// UpdatePropertyProcessCollection is the name of the collection of the updateProperty documents.
const UpdatePropertyProcessCollection = "updateProperty"

// ProcessTTL is the number of seconds a pending update of a property or a forgot password process is kept after its
// creation.
const ProcessTTL = 2 * 3600

// UpdatePropertyProcess is a pending update of a property of a user, to confirm with a code.
type UpdatePropertyProcess struct {
	ID        bson.ObjectID `json:"id" bson:"_id,omitempty"`
	UserID    bson.ObjectID `json:"user_id" bson:"userId"`
	Type      string        `json:"type" bson:"type"`
	Value     string        `json:"value" bson:"value"`
	Code      string        `json:"code" bson:"code"`
	Tries     uint          `json:"-" bson:"tries"`
	CreatedAt time.Time     `json:"-" bson:"createdAt"` // Indexed with the TTL ProcessTTL.

	// FormerValue is the value at the time of the request, only for the update of the email address.
	FormerValue string `json:"-" bson:"formerValue,omitempty"`
}

// updateEmailAddressTypes are the types of the steps of the update of the email address.
var updateEmailAddressTypes = []string{authentication.ProcessUpdateEmailAddress, authentication.ProcessApplyEmailAddress, authentication.ProcessCancelEmailAddress}

// NewUpdatePropertyProcess returns a new UpdatePropertyProcess.
func NewUpdatePropertyProcess(userID, t, value string) (*UpdatePropertyProcess, error) {
	objectID, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return nil, err
	}

	return &UpdatePropertyProcess{
		UserID:    objectID,
		Type:      t,
		Value:     value,
		Code:      random.String(64),
		Tries:     0,
		CreatedAt: time.Now(),
	}, nil
}

// NewUpdatePasswordProcess returns a new UpdatePropertyProcess.
func NewUpdatePasswordProcess(userID, value string) (*UpdatePropertyProcess, error) {
	return NewUpdatePropertyProcess(userID, authentication.ProcessUpdatePassword, value)
}

// NewUpdateEmailAddressProcess returns a new UpdatePropertyProcess. The former value is the current email address.
func NewUpdateEmailAddressProcess(userID, formerValue, value string) (*UpdatePropertyProcess, error) {
	return newEmailAddressProcess(userID, authentication.ProcessUpdateEmailAddress, formerValue, value)
}

// NewApplyEmailAddressProcess returns a new UpdatePropertyProcess. The former value is the current email address.
func NewApplyEmailAddressProcess(userID, formerValue, value string) (*UpdatePropertyProcess, error) {
	return newEmailAddressProcess(userID, authentication.ProcessApplyEmailAddress, formerValue, value)
}

func newEmailAddressProcess(userID, t, formerValue, value string) (*UpdatePropertyProcess, error) {
	process, err := NewUpdatePropertyProcess(userID, t, value)
	if err != nil {
		return nil, err
	}
	process.FormerValue = formerValue

	return process, nil
}

// NewUpdateValidEmailAddressProcess returns a new UpdatePropertyProcess.
// Its value is the email address to verify.
func NewUpdateValidEmailAddressProcess(userID, value string) (*UpdatePropertyProcess, error) {
	return NewUpdatePropertyProcess(userID, authentication.ProcessVerifyEmailAddress, value)
}

// NewDeleteAccountProcess returns a new UpdatePropertyProcess.
func NewDeleteAccountProcess(userID string) (*UpdatePropertyProcess, error) {
	return NewUpdatePropertyProcess(userID, authentication.ProcessDeleteAccount, "true")
}

// NewDisableAccountProcess returns a new UpdatePropertyProcess.
func NewDisableAccountProcess(userID string) (*UpdatePropertyProcess, error) {
	return NewUpdatePropertyProcess(userID, authentication.ProcessDisableAccount, "true")
}

// IsSaved reports whether the UpdatePropertyProcess document is saved in the collection.
func (process *UpdatePropertyProcess) IsSaved() bool {
	return bson.IsObjectIDProvided(process.ID)
}

// Save inserts the UpdatePropertyProcess document in the collection, returning an error if needed.
func (process *UpdatePropertyProcess) Save(ctx context.Context, db store.Database) (string, error) {
	return document.SaveDocument(ctx, process, UpdatePropertyProcessCollection, db)
}

// Update updates the UpdatePropertyProcess document, returning an error if needed.
func (process *UpdatePropertyProcess) Update(ctx context.Context, update any, db store.Database) error {
	return document.UpdateDocument(ctx, process.ID, UpdatePropertyProcessCollection, update, db)
}

// Delete deletes the UpdatePropertyProcess document from the collection, returning an error if needed.
func (process *UpdatePropertyProcess) Delete(ctx context.Context, db store.Database) error {
	return document.DeleteDocument(ctx, process.ID, UpdatePropertyProcessCollection, db)
}

// DeleteRequest deletes the process, with the other steps of the request if it is an update of the email address.
func (process *UpdatePropertyProcess) DeleteRequest(ctx context.Context, db store.Database) error {
	if slices.Contains(updateEmailAddressTypes, process.Type) {
		return DeleteUpdateEmailAddressProcessByUserID(ctx, process.UserID.Hex(), db)
	}

	return process.Delete(ctx, db)
}

// AcceptUpdateEmailAddress accepts the update of the email address of the process, which must be loaded, and returns the
// saved process applying it. The process accepted gets the type authentication.ProcessCancelEmailAddress and expires with
// the new one. It returns errors.ErrNotFound, and accepts nothing, if the process is not waiting to be accepted.
func (process *UpdatePropertyProcess) AcceptUpdateEmailAddress(ctx context.Context, db store.Database) (*UpdatePropertyProcess, error) {
	if process.Type != authentication.ProcessUpdateEmailAddress {
		return nil, errors.ErrNotFound
	}

	apply, err := NewApplyEmailAddressProcess(process.UserID.Hex(), process.FormerValue, process.Value)
	if err != nil {
		return nil, err
	}
	if _, err := apply.Save(ctx, db); err != nil {
		return nil, err
	}

	// The new process is saved first: a cancel in the meantime deletes the one accepted, and nothing matches here.
	matched, err := document.UpdateDocumentsBySelector(ctx, UpdatePropertyProcessCollection,
		bson.M{"_id": process.ID, "type": authentication.ProcessUpdateEmailAddress},
		bson.M{"$set": bson.M{"type": authentication.ProcessCancelEmailAddress, "createdAt": apply.CreatedAt}}, db)
	if err == nil && matched == 0 {
		err = errors.ErrNotFound
	}
	if err != nil {
		if deleteErr := apply.Delete(ctx, db); deleteErr != nil && !errors.IsNotFound(deleteErr) {
			log.Error("unable to delete", "error", deleteErr)
		}

		return nil, err
	}

	return apply, nil
}

// GetByID loads the UpdatePropertyProcess document with the ID.
func (process *UpdatePropertyProcess) GetByID(ctx context.Context, id string, db store.Database) error {
	return document.GetDocumentByID(ctx, process, UpdatePropertyProcessCollection, id, db)
}

// GetID returns the UpdatePropertyProcess ID.
func (process *UpdatePropertyProcess) GetID() string {
	return process.ID.Hex()
}

// SetID sets the ID of the UpdatePropertyProcess from its hexadecimal form. The ID is kept if the form is not valid.
func (process *UpdatePropertyProcess) SetID(id string) error {
	objectID, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return err
	}

	process.ID = objectID
	return nil
}

// GetByUserIDAndType loads the process of the user for the type.
func (process *UpdatePropertyProcess) GetByUserIDAndType(ctx context.Context, userID, t string, db store.Database) error {
	objectID, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return err
	}
	return document.GetDocumentBySelector(ctx, process, UpdatePropertyProcessCollection, bson.D{
		{Key: "userId", Value: objectID},
		{Key: "type", Value: t},
	}, db)
}

// GetUpdatePasswordProcessByUserID returns a UpdatePropertyProcess struct with a user.
func (process *UpdatePropertyProcess) GetUpdatePasswordProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return process.GetByUserIDAndType(ctx, userID, authentication.ProcessUpdatePassword, db)
}

// GetUpdateEmailAddressProcessByUserID returns a UpdatePropertyProcess struct with a user.
func (process *UpdatePropertyProcess) GetUpdateEmailAddressProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return process.GetByUserIDAndType(ctx, userID, authentication.ProcessUpdateEmailAddress, db)
}

// GetUpdateValidEmailAddressProcessByUserID returns a UpdatePropertyProcess struct with a user.
func (process *UpdatePropertyProcess) GetUpdateValidEmailAddressProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return process.GetByUserIDAndType(ctx, userID, authentication.ProcessVerifyEmailAddress, db)
}

// GetDeleteAccountProcessByUserID returns a UpdatePropertyProcess struct with a user.
func (process *UpdatePropertyProcess) GetDeleteAccountProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return process.GetByUserIDAndType(ctx, userID, authentication.ProcessDeleteAccount, db)
}

// GetDisableAccountProcessByUserID returns a UpdatePropertyProcess struct with a user.
func (process *UpdatePropertyProcess) GetDisableAccountProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return process.GetByUserIDAndType(ctx, userID, authentication.ProcessDisableAccount, db)
}

// Increment increments the number of tries of the process.
func (process *UpdatePropertyProcess) Increment(ctx context.Context, db store.Database) error {
	return process.Update(ctx, bson.M{"$inc": bson.M{"tries": 1}}, db)
}

// DeleteUpdatePropertyProcessByUserIDAndType deletes a process linked to a user.
func DeleteUpdatePropertyProcessByUserIDAndType(ctx context.Context, userID, t string, db store.Database) error {
	return deleteUpdatePropertyProcessesByUserIDAndTypes(ctx, userID, t, db)
}

// deleteUpdatePropertyProcessesByUserIDAndTypes deletes the processes linked to a user whose type matches the condition.
func deleteUpdatePropertyProcessesByUserIDAndTypes(ctx context.Context, userID string, types any, db store.Database) error {
	objectID, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return err
	}
	_, err = document.DeleteDocumentsBySelector(ctx, UpdatePropertyProcessCollection, bson.D{
		{Key: "userId", Value: objectID},
		{Key: "type", Value: types},
	}, db)
	return err
}

// DeleteUpdatePropertyProcessesByUserID deletes all the processes linked to a user, whatever their type. The one of a new
// password is deleted last: it is kept, and its link still works, if the deletion of the others fails.
func DeleteUpdatePropertyProcessesByUserID(ctx context.Context, userID string, db store.Database) error {
	if err := deleteUpdatePropertyProcessesByUserIDAndTypes(ctx, userID, bson.M{"$ne": authentication.ProcessUpdatePassword}, db); err != nil {
		return err
	}

	return DeleteUpdatePasswordProcessByUserID(ctx, userID, db)
}

// DeletePendingProcessesByUserID deletes all the pending requests of a user: the forgot password one and the ones of
// DeleteUpdatePropertyProcessesByUserID.
func DeletePendingProcessesByUserID(ctx context.Context, userID string, db store.Database) error {
	if err := DeleteForgotPasswordProcessByUserID(ctx, userID, db); err != nil {
		return err
	}

	return DeleteUpdatePropertyProcessesByUserID(ctx, userID, db)
}

// DeleteUpdatePasswordProcessByUserID deletes a process linked to a user.
func DeleteUpdatePasswordProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return DeleteUpdatePropertyProcessByUserIDAndType(ctx, userID, authentication.ProcessUpdatePassword, db)
}

// DeleteUpdateEmailAddressProcessByUserID deletes the update of the email address of a user, whatever its step: the
// process accepting it, the one applying it and the one cancelling it.
func DeleteUpdateEmailAddressProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return deleteUpdatePropertyProcessesByUserIDAndTypes(ctx, userID, bson.M{"$in": updateEmailAddressTypes}, db)
}

// DeleteUpdateValidEmailAddressProcessByUserID deletes a process linked to a user.
func DeleteUpdateValidEmailAddressProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return DeleteUpdatePropertyProcessByUserIDAndType(ctx, userID, authentication.ProcessVerifyEmailAddress, db)
}

// DeleteDeleteAccountProcessByUserID deletes a process linked to a user.
func DeleteDeleteAccountProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return DeleteUpdatePropertyProcessByUserIDAndType(ctx, userID, authentication.ProcessDeleteAccount, db)
}

// DeleteDisableAccountProcessByUserID deletes a process linked to a user.
func DeleteDisableAccountProcessByUserID(ctx context.Context, userID string, db store.Database) error {
	return DeleteUpdatePropertyProcessByUserIDAndType(ctx, userID, authentication.ProcessDisableAccount, db)
}
