package authentication

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/cygy-solutions/ginamite/common/config"

	"github.com/gin-gonic/gin"
)

// ErrBusy is returned when the context ends, or the longest wait passes, before the hash of a password could be
// computed: answer it with a 503.
var ErrBusy = errors.New("the server is busy computing password hashes")

// passwordSlots holds one element per password hash being computed. It is shared by the whole process, like the memory
// and the CPU the hashes use.
var passwordSlots atomic.Pointer[chan struct{}]

// passwordHashWait is the longest time a call with a context waits for its turn, a time.Duration.
var passwordHashWait atomic.Int64

func init() {
	SetMaxPasswordHashes(config.DefaultMaxPasswordHashes)
	SetMaxPasswordHashWait(config.DefaultMaxPasswordHashWait)
}

// SetMaxPasswordHashes sets how many password hashes the process computes at once, new passwords and comparisons
// together, at least one. The server calls it when it starts, with the setting account.max_password_hashes.
func SetMaxPasswordHashes(n int) {
	slots := make(chan struct{}, max(n, 1))
	passwordSlots.Store(&slots)
}

// MaxPasswordHashes returns how many password hashes the process computes at once, see SetMaxPasswordHashes.
func MaxPasswordHashes() int {
	return cap(*passwordSlots.Load())
}

// SetMaxPasswordHashWait sets how long, at most, the functions with a context wait for their turn to compute a password
// hash. The server calls it when it starts, with the setting account.max_password_hash_wait.
func SetMaxPasswordHashWait(d time.Duration) {
	passwordHashWait.Store(int64(d))
}

// MaxPasswordHashWait returns the longest wait for a password hash, see SetMaxPasswordHashWait.
func MaxPasswordHashWait() time.Duration {
	return time.Duration(passwordHashWait.Load())
}

// acquirePasswordSlot is waitPasswordSlot for at most MaxPasswordHashWait. A *gin.Context is done once the context of
// its request is: the handlers often pass the gin context itself to the storage.
//
//nolint:contextcheck // the context of the request of a gin context is read on purpose
func acquirePasswordSlot(ctx context.Context) (release func(), err error) {
	if c, ok := ctx.(*gin.Context); ok && c.Request != nil {
		ctx = c.Request.Context()
	}

	ctx, cancel := context.WithTimeout(ctx, MaxPasswordHashWait())
	defer cancel()

	return waitPasswordSlot(ctx)
}

// waitPasswordSlot waits for the right to compute a password hash, given back by release. It returns ErrBusy once ctx
// is done.
func waitPasswordSlot(ctx context.Context) (release func(), err error) {
	slots := *passwordSlots.Load()

	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", ErrBusy, ctx.Err())
	}

	// Both cases may be ready at the same time: nothing is computed for a context already done.
	if err := ctx.Err(); err != nil {
		<-slots
		return nil, fmt.Errorf("%w: %w", ErrBusy, err)
	}

	return func() { <-slots }, nil
}
