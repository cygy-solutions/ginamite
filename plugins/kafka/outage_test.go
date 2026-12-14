package kafka

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/IBM/sarama"
)

// refused is the error of a connection to a stopped broker.
var refused = &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}

func TestIsConnectionError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"out of brokers", sarama.Wrap(sarama.ErrOutOfBrokers, refused), true},
		{"connection refused", refused, true},
		{"connection reset", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}, true},
		{"host not found", &net.DNSError{Err: "no such host", Name: "kafka", IsNotFound: true}, true},
		{"closed connection", fmt.Errorf("read: %w", io.EOF), true},
		{"not the coordinator", sarama.ErrNotCoordinatorForConsumer, true},
		{"unknown partition", &sarama.ConsumerError{Topic: "users", Err: sarama.ErrUnknownTopicOrPartition}, true},
		{"other", errors.New("decode failed"), false},
		{"other kafka error", sarama.ErrInvalidMessage, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := isConnectionError(tt.err); got != tt.want {
				t.Errorf("isConnectionError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestOutage_level(t *testing.T) {
	t.Parallel()

	var o outage
	start := time.Now()

	steps := []struct {
		name string
		err  error
		at   time.Time
		want slog.Level
	}{
		{"other error", errors.New("decode failed"), start, slog.LevelError},
		{"first connection error", refused, start, slog.LevelWarn},
		{"short outage", refused, start.Add(outageDelay - time.Second), slog.LevelWarn},
		{"lasting outage", refused, start.Add(outageDelay), slog.LevelError},
		// The group and the consumer read the clock before they log: an error may come after a later one.
		{"lasting outage, an error older than the last one", refused, start.Add(outageDelay - time.Second), slog.LevelError},
		{"new outage after a quiet gap", refused, start.Add(3 * outageDelay), slog.LevelWarn},
		{"new outage going on", refused, start.Add(4*outageDelay - time.Second), slog.LevelWarn},
	}
	for _, s := range steps {
		if got := o.level(s.err, s.at); got != s.want {
			t.Errorf("%s: level = %v, want %v", s.name, got, s.want)
		}
	}

	// The consumer joined its group again: a new outage starts, though the last error is recent.
	if err := (groupHandler{outage: &o}).Setup(nil); err != nil {
		t.Fatal(err)
	}
	if got := o.level(refused, start.Add(4*outageDelay)); got != slog.LevelWarn {
		t.Errorf("after the end: level = %v, want %v", got, slog.LevelWarn)
	}

	// A handler without an outage joins its group.
	if err := (groupHandler{}).Setup(nil); err != nil {
		t.Fatal(err)
	}
}
