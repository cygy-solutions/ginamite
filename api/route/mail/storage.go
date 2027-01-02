package mail

import (
	"context"

	"github.com/gin-gonic/gin"
)

// storageKey is the key of the storage in the Gin context.
const storageKey = "_mail_storage"

// Storage is the storage of the email addresses of the accounts, provided by the application, such as the one of the
// storage plugin. The context is the one of the request. It is an interface of its own, so that the storages of the
// accounts written before it still compile: only the applications which turn the endpoint on need it.
type Storage interface {
	// MarkEmailAddressUndeliverable marks the email address as not valid on the account which has it, enabled or
	// disabled, and returns the IDs of the accounts changed, even with an error. An address no account has, or already
	// marked, changes nothing: no ID and no error. The address is matched as the login matches it, once trimmed: an
	// address which differs by an accent is the one of someone else, even if the lookup ignores the accents. The
	// account stays confirmed, in the same write (see authentication.User.Confirmed). An account never confirmed stays
	// not confirmed: the address reported is saved, and authentication.User.AwaitsConfirmation is false as long as the
	// account has this address. The implementation logs its own errors, never with the address.
	MarkEmailAddressUndeliverable(ctx context.Context, emailAddress string) (userIDs []string, err error)
}

// Inject returns a middleware saving the storage in the Gin context, see StorageOf.
func Inject(storage Storage) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(storageKey, storage)
		c.Next()
	}
}

// StorageOf returns the storage saved in the Gin context by Inject, or nil if the application provides none.
func StorageOf(c *gin.Context) Storage {
	storage, _ := c.Get(storageKey)
	s, _ := storage.(Storage)

	return s
}
