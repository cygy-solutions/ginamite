package kafka

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/IBM/sarama"
)

// connectionErrors are the errors of a broker which is stopping, starting or unreachable.
var connectionErrors = []error{
	io.EOF,
	sarama.ErrOutOfBrokers,
	sarama.ErrNotConnected,
	sarama.ErrNotCoordinatorForConsumer,
	sarama.ErrConsumerCoordinatorNotAvailable,
	sarama.ErrLeaderNotAvailable,
	sarama.ErrNotLeaderForPartition,
	sarama.ErrUnknownTopicOrPartition,
}

// isConnectionError reports whether err comes from a broker which is stopping, starting or unreachable, such as a
// refused or reset connection or a host not found.
func isConnectionError(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}

	for _, target := range connectionErrors {
		if errors.Is(err, target) {
			return true
		}
	}

	return false
}

// outage tracks the connection errors of a consumer, so that a short outage of the broker, such as a restart, is
// logged as a warning, and a lasting one as an error.
type outage struct {
	mu    sync.Mutex
	since time.Time // The first connection error of the outage, zero if none.
	last  time.Time // The last connection error.
}

// level returns the level to log err at, at the time now: a connection error is a warning until the outage lasts
// outageDelay, any other error is an error. An outage ends when the consumer joins its group, or after outageDelay
// without a connection error, since the session of a consumer may outlive an outage. A now older than the last error,
// read before the lock by a concurrent caller, counts as the time of the last error.
func (o *outage) level(err error, now time.Time) slog.Level {
	if !isConnectionError(err) {
		return slog.LevelError
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	if now.Before(o.last) {
		now = o.last
	}
	if o.since.IsZero() || now.Sub(o.last) >= outageDelay {
		o.since = now
	}
	o.last = now
	if now.Sub(o.since) >= outageDelay {
		return slog.LevelError
	}

	return slog.LevelWarn
}

// end ends the outage, when the consumer joins its group. o may be nil.
func (o *outage) end() {
	if o == nil {
		return
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	o.since = time.Time{}
}
