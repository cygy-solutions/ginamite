// Package audit records who changed what and when: the changes made by the managers, and the ones made with the key
// of an e-mail. The administrators read the lines with GetAdminAudit, latest first.
package audit

import (
	"context"
	"errors"
	"time"

	ctxUser "github.com/cygy-solutions/ginamite/api/context/user"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/response"

	"github.com/gin-gonic/gin"
)

// storageKey is the key of the storage in the Gin context.
const storageKey = "_audit_storage"

// errNoStorage is logged when the route of the administration is called without storage of the audit log.
var errNoStorage = errors.New("undefined storage of the audit log")

// Line is a change of the audit log. Values never holds a password, a key or a token.
type Line struct {
	// Manager is the ID of the account which made the change, empty if it was made with a key.
	Manager string `json:"manager,omitempty"`
	// ByKey reports whether the change was made with the key of an e-mail.
	ByKey bool `json:"by_key,omitempty"`
	// Action names the change, such as "user.disable".
	Action string `json:"action"`
	// Object is the changed object, such as "user/<id>", see User.
	Object string `json:"object"`
	// Values are the values the change set.
	Values map[string]any `json:"values,omitempty"`
	// Date is the time of the change, now if zero.
	Date time.Time `json:"date"`
}

// Filter selects the lines of the audit log: an empty field selects every line.
type Filter struct {
	Manager string
	Object  string
}

// Storage is the storage of the audit log, provided by the application, such as the one of the storage plugin. The
// context is the one of the request.
type Storage interface {
	// WriteAuditLine saves a line.
	WriteAuditLine(ctx context.Context, line Line) error
	// GetAuditLines returns a page of the lines selected by the filter, latest first.
	GetAuditLines(ctx context.Context, filter Filter, offset, limit int64) (any, error)
}

// Inject returns a middleware saving the storage in the Gin context, see StorageOf.
func Inject(storage Storage) gin.HandlerFunc {
	return func(c *gin.Context) {
		SetStorage(c, storage)
		c.Next()
	}
}

// SetStorage saves the storage in the Gin context, like Inject does. It is meant for the tests.
func SetStorage(c *gin.Context, storage Storage) {
	c.Set(storageKey, storage)
}

// StorageOf returns the storage saved in the Gin context by Inject, or nil if the application provides none: nothing
// is recorded.
func StorageOf(c *gin.Context) Storage {
	storage, _ := c.Get(storageKey)
	s, _ := storage.(Storage)

	return s
}

// User returns the object of the account with the ID.
func User(id string) string {
	return "user/" + id
}

// Write saves the line, dated now if its date is zero. The change is already made: an error is only logged. Nothing is
// saved without storage.
func Write(c *gin.Context, line Line) {
	storage := StorageOf(c)
	if storage == nil {
		return
	}

	if line.Date.IsZero() {
		line.Date = time.Now()
	}
	if err := storage.WriteAuditLine(c, line); err != nil {
		_ = c.Error(err)
	}
}

// ByManager saves a change made by the authenticated account.
func ByManager(c *gin.Context, action, object string, values map[string]any) {
	Write(c, Line{Manager: ctxUser.GetID(c), Action: action, Object: object, Values: values})
}

// ByKey saves a change made with the key of an e-mail.
func ByKey(c *gin.Context, action, object string, values map[string]any) {
	Write(c, Line{ByKey: true, Action: action, Object: object, Values: values})
}

// GetAdminAudit returns a page of the audit log, latest first, filtered by the parameters "manager" and "object".
func GetAdminAudit(c *gin.Context) {
	storage := StorageOf(c)
	if storage == nil {
		_ = c.Error(errNoStorage)
		response.InternalServerError(c)
		return
	}

	filter := Filter{Manager: c.Query("manager"), Object: c.Query("object")}
	lines, err := storage.GetAuditLines(c, filter, request.GetOffset(c), request.GetLimit(c))
	if err != nil {
		response.InternalServerError(c)
		return
	}

	response.Ok(c, response.H{
		"lines": lines,
	})
}
