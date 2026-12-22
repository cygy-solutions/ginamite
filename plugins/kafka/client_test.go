package kafka

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cygy-solutions/ginamite/common/broker"

	"github.com/IBM/sarama"
	"github.com/cygy-solutions/ginamite/common/log/logtest"
)

// fakeProducer is a producer which gives its messages to the test.
type fakeProducer struct {
	sarama.AsyncProducer

	input     chan *sarama.ProducerMessage
	successes chan *sarama.ProducerMessage
	errs      chan *sarama.ProducerError
	closed    atomic.Int32
}

func newFakeProducer() *fakeProducer {
	return &fakeProducer{
		input:     make(chan *sarama.ProducerMessage, 10),
		successes: make(chan *sarama.ProducerMessage, 10),
		errs:      make(chan *sarama.ProducerError, 10),
	}
}

func (p *fakeProducer) Input() chan<- *sarama.ProducerMessage     { return p.input }
func (p *fakeProducer) Successes() <-chan *sarama.ProducerMessage { return p.successes }
func (p *fakeProducer) Errors() <-chan *sarama.ProducerError      { return p.errs }

func (p *fakeProducer) Close() error {
	if p.closed.Add(1) == 1 {
		close(p.successes)
		close(p.errs)
	}

	return nil
}

// producerClient returns a client whose producer is the fake one. It is closed at the end of the test.
func producerClient(t *testing.T) (*Client, *fakeProducer) {
	t.Helper()

	producer := newFakeProducer()
	client := NewClient()
	client.HasProducer = true
	client.TopicsPrefix = "app_"
	client.attachProducer(producer)
	t.Cleanup(client.Close)

	return client, producer
}

// next returns the next message the producer received.
func (p *fakeProducer) next(t *testing.T) *sarama.ProducerMessage {
	t.Helper()

	select {
	case m := <-p.input:
		return m
	case <-time.After(2 * time.Second):
		t.Fatal("the producer received no message")

		return nil
	}
}

func TestNewClient(t *testing.T) {
	t.Parallel()

	c := NewClient()

	if c.HasProducer || c.Producer != nil || cap(c.outbox) != outboxSize {
		t.Errorf("NewClient() = %+v", c)
	}
	if c.MaxAttempts != DefaultMaxAttempts || c.RetryDelay != DefaultRetryDelay {
		t.Errorf("attempts = %d, delay = %v, want the defaults", c.MaxAttempts, c.RetryDelay)
	}
}

func TestClient_fullTopicName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		prefix, topic, want string
	}{
		{"", "users", "users"},
		{"app_", "users", "app_users"},
	}

	for _, tt := range tests {
		c := &Client{TopicsPrefix: tt.prefix}
		if got := c.fullTopicName(tt.topic); got != tt.want {
			t.Errorf("fullTopicName(%q) = %q, want %q", tt.topic, got, tt.want)
		}
	}
}

func TestDeadLetterTopic(t *testing.T) {
	t.Parallel()

	if got := DeadLetterTopic("app_mail"); got != "app_mail_dlq" {
		t.Errorf("DeadLetterTopic() = %q", got)
	}
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_SendMessageToTopic_NoProducer(t *testing.T) {
	hook := useHook(t)

	NewClient().SendMessageToTopic("hello", "topic")

	entry := hook.LastEntry()
	if entry == nil || entry.Level != slog.LevelError || entry.Message != "can not send message" {
		t.Errorf("entry = %+v", entry)
	}
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_SendMessageToTopic(t *testing.T) {
	hook := useHook(t)
	client, producer := producerClient(t)

	for _, message := range []string{"one", "two", "three"} {
		client.SendMessageToTopic(message, "users")
	}

	// The messages are given to the producer in the order they were sent.
	for _, want := range []string{"one", "two", "three"} {
		m := producer.next(t)
		value, err := m.Value.Encode()
		if m.Topic != "app_users" || err != nil || string(value) != want {
			t.Fatalf("message = %q on %q, %v, want %q on app_users", value, m.Topic, err, want)
		}

		m.Partition, m.Offset = 1, 7
		producer.successes <- m
	}

	waitForLog(t, hook, "kafka message sent")
	eventually(t, func() bool { return client.Stats().Sent == 3 })

	for _, entry := range hook.AllEntries() {
		if _, ok := entry.Data["message"]; ok || strings.Contains(entry.Message, "one") {
			t.Errorf("the body is logged: %+v", entry)
		}
	}
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_SendMessageToTopic_BeforeTheProducerIsConnected(t *testing.T) {
	useHook(t)

	client := NewClient()
	client.HasProducer = true
	client.SendMessageToTopic("early", "users")

	// The message waits in the outbox.
	if len(client.outbox) != 1 {
		t.Fatalf("the outbox holds %d messages", len(client.outbox))
	}

	producer := newFakeProducer()
	client.attachProducer(producer)
	t.Cleanup(client.Close)

	if m := producer.next(t); m.Topic != "users" {
		t.Errorf("message = %+v", m)
	}
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_SendMessageToTopic_Full(t *testing.T) {
	hook := useHook(t)

	client := NewClient()
	client.HasProducer = true
	for range outboxSize + 2 {
		client.SendMessageToTopic("x", "users")
	}

	if client.Stats().Dropped != 2 {
		t.Errorf("dropped = %d, want 2", client.Stats().Dropped)
	}
	waitForLog(t, hook, "kafka message dropped: too many messages wait for the producer")
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_SendMessageToTopic_Closed(t *testing.T) {
	hook := useHook(t)
	client, _ := producerClient(t)

	client.Close()
	client.SendMessageToTopic("late", "users")

	if client.Stats().Dropped != 1 {
		t.Errorf("dropped = %d, want 1", client.Stats().Dropped)
	}
	waitForLog(t, hook, "kafka message dropped: the client is closed")
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_producerErrors(t *testing.T) {
	hook := useHook(t)
	client, producer := producerClient(t)

	producer.errs <- &sarama.ProducerError{Msg: &sarama.ProducerMessage{Topic: "app_users"}, Err: errors.New("broker down")}

	waitForLog(t, hook, "kafka send message error")
	eventually(t, func() bool { return client.Stats().SendErrors == 1 })
}

func TestClient_Close_Producer(t *testing.T) {
	t.Parallel()

	client, producer := producerClient(t)

	client.SendMessageToTopic("last", "users")

	// The waiting messages are given to the producer before it is closed, and it is closed once.
	client.Close()
	client.Close()

	if got := len(producer.input); got != 1 {
		t.Errorf("the producer received %d messages, want 1", got)
	}
	if producer.closed.Load() != 1 {
		t.Errorf("the producer was closed %d times, want once", producer.closed.Load())
	}
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_Close_WithoutProducer(t *testing.T) {
	hook := useHook(t)

	client := NewClient()
	client.HasProducer = true
	client.SendMessageToTopic("lost", "users")
	client.Close()

	if client.Stats().Dropped != 1 {
		t.Errorf("dropped = %d, want 1", client.Stats().Dropped)
	}
	waitForLog(t, hook, "kafka messages dropped: the producer was never connected")
}

//nolint:paralleltest // changes kafka.closeTimeout
func TestClient_Close_ConsumerTooLong(t *testing.T) {
	hook := useHook(t)

	old := closeTimeout
	closeTimeout = 20 * time.Millisecond
	t.Cleanup(func() { closeTimeout = old })

	release := make(chan struct{})
	client := NewClient()
	client.background.Add(1)
	go func() {
		defer client.background.Done()
		<-release
	}()

	client.Close()
	close(release)

	waitForLog(t, hook, "the kafka consumers did not stop in time")
}

//nolint:paralleltest // changes kafka.closeTimeout
func TestClient_Close_ProducerTooLong(t *testing.T) {
	hook := useHook(t)

	old := closeTimeout
	closeTimeout = 20 * time.Millisecond
	t.Cleanup(func() { closeTimeout = old })

	client := NewClient()
	client.HasProducer = true
	client.attachProducer(&fakeProducer{input: make(chan *sarama.ProducerMessage), successes: make(chan *sarama.ProducerMessage), errs: make(chan *sarama.ProducerError)})
	client.SendMessageToTopic("stuck", "users")

	client.Close()

	waitForLog(t, hook, "the kafka producer did not send the waiting messages in time")
}

// lateProducer is a producer whose channels are still open when Close returns: the test closes them.
type lateProducer struct{ *fakeProducer }

func (lateProducer) Close() error { return nil }

// lateGroup is a consumer group whose channel of errors is still open when Close returns: the test closes it.
type lateGroup struct{ *fakeGroup }

func (lateGroup) Close() error { return nil }

// start calls f in the background, and returns a channel closed when f returns.
func start(f func()) chan struct{} {
	done := make(chan struct{})
	go func() {
		f()
		close(done)
	}()

	return done
}

// stillRuns fails if done is closed once every other goroutine of the bubble is blocked.
func stillRuns(t *testing.T, done chan struct{}, message string) {
	t.Helper()

	synctest.Wait()
	select {
	case <-done:
		t.Error(message)
	default:
	}
}

// A goroutine of the client which outlives Close logs while the caller, such as the next test, replaces log.Main.
//
//nolint:paralleltest // changes kafka.newConsumerGroup, through kafka.useGroup
func TestClient_Close_WaitsForItsGoroutines(t *testing.T) {
	t.Run("acknowledgements", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			producer := lateProducer{newFakeProducer()}
			client := NewClient()
			client.UseProducer(producer)

			closed := start(client.Close)
			stillRuns(t, closed, "Close() returned before the last acknowledgements")

			producer.successes <- &sarama.ProducerMessage{Topic: "users"}
			producer.errs <- &sarama.ProducerError{Msg: &sarama.ProducerMessage{Topic: "users"}, Err: errors.New("broker down")}
			close(producer.successes)
			close(producer.errs)
			<-closed
			synctest.Wait()
			if stats := client.Stats(); stats.Sent != 1 || stats.SendErrors != 1 {
				t.Errorf("stats = %+v, want the last acknowledgements", stats)
			}
		})
	})

	t.Run("errors of the consumers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			group := lateGroup{newFakeGroup(blockUntilDone)}
			useGroup(t, func(string) (sarama.ConsumerGroup, error) { return group, nil })

			client := NewClient()
			client.Initialize("localhost", 9092, "", false, []broker.MessageConsumer{{Topic: "users", Action: func([]byte) error { return nil }}})
			synctest.Wait()

			closed := start(client.Close)
			stillRuns(t, closed, "Close() returned before the last errors of the group")

			close(group.errs)
			<-closed
		})
	})

	t.Run("statistics", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			client := NewClient()
			client.Options.StatsInterval = time.Minute
			client.Initialize("localhost", 9092, "", false, nil)

			// Close waits for the goroutines in background.
			stopped := start(client.background.Wait)
			stillRuns(t, stopped, "Close() does not wait for the log of the statistics")

			client.Close()
			<-stopped
		})
	})
}

//nolint:paralleltest // changes kafka.closeTimeout
func TestClient_Close_AcknowledgementsTooLong(t *testing.T) {
	hook := useHook(t)

	old := closeTimeout
	closeTimeout = 20 * time.Millisecond
	t.Cleanup(func() { closeTimeout = old })

	producer := lateProducer{newFakeProducer()}
	client := NewClient()
	client.UseProducer(producer)

	client.Close()
	close(producer.successes)
	close(producer.errs)
	client.acks.Wait()

	waitForLog(t, hook, "the kafka producer did not report the last acknowledgements in time")
}

//nolint:paralleltest // changes kafka.retryDelay
func TestClient_connectProducer(t *testing.T) {
	hook := useHook(t)

	oldNew, oldDelay := newAsyncProducer, retryDelay
	retryDelay = time.Millisecond
	t.Cleanup(func() { newAsyncProducer, retryDelay = oldNew, oldDelay })

	var calls atomic.Int32
	producer := newFakeProducer()
	newAsyncProducer = func([]string, *sarama.Config) (sarama.AsyncProducer, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("no broker")
		}

		return producer, nil
	}

	client := NewClient()
	client.Initialize("localhost", 9092, "app_", true, nil)
	t.Cleanup(client.Close)

	waitForLog(t, hook, "unable to connect to kafka")
	waitForLog(t, hook, "connected to kafka")
	eventually(t, func() bool { return client.producer() == producer })
}

//nolint:paralleltest // changes kafka.retryDelay
func TestClient_connectProducer_Stopped(t *testing.T) {
	oldNew, oldDelay := newAsyncProducer, retryDelay
	retryDelay = time.Hour
	t.Cleanup(func() { newAsyncProducer, retryDelay = oldNew, oldDelay })
	newAsyncProducer = func([]string, *sarama.Config) (sarama.AsyncProducer, error) { return nil, errors.New("no broker") }

	client := NewClient()
	client.Initialize("localhost", 9092, "", true, nil)

	done := make(chan struct{})
	go func() {
		client.Close()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close() must not wait for the next attempt")
	}
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_logStats(t *testing.T) {
	hook := useHook(t)

	client := NewClient()
	client.Options.StatsInterval = 5 * time.Millisecond
	client.stats.received.Add(3)
	client.stats.setLag("app_mail", 0, 4)
	client.Initialize("localhost", 9092, "app_", false, nil)
	t.Cleanup(client.Close)

	waitForLog(t, hook, "kafka stats")

	for _, entry := range hook.AllEntries() {
		if entry.Message == "kafka stats" {
			if entry.Data["received"] != uint(3) || entry.Data["lag app_mail/0"] != 4 {
				t.Errorf("stats = %v", entry.Data)
			}

			return
		}
	}
}

func TestClient_Stats(t *testing.T) {
	t.Parallel()

	client := NewClient()
	client.stats.setLag("app_mail", 1, 9)

	snapshot := client.Stats()
	snapshot.Lag["app_mail/1"] = 0

	if got := client.Stats().Lag; !maps.Equal(got, map[string]int64{"app_mail/1": 9}) {
		t.Errorf("lag = %v, the snapshot must be a copy", got)
	}
}

// waitForLog waits until a message is logged. The sending is asynchronous.
func waitForLog(t *testing.T, hook *logtest.Hook, message string) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range hook.AllEntries() {
			if e.Message == message {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}

	t.Fatalf("%q is not logged", message)
}

// eventually waits until the condition is true.
func eventually(t *testing.T, condition func() bool) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}

	t.Fatal("the condition is never true")
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_sendDeadLetter(t *testing.T) {
	message := &sarama.ConsumerMessage{Topic: "app_mail", Partition: 2, Offset: 41, Key: []byte("k"), Value: []byte("value")}

	t.Run("sends the message with the reason", func(t *testing.T) {
		hook := useHook(t)

		client := NewClient()
		producer := newFakeProducer()
		client.Producer = producer

		client.sendDeadLetter(context.Background(), message, "app_mail", errors.New("boom"), 3)

		sent := producer.next(t)
		if sent.Topic != "app_mail_dlq" {
			t.Fatalf("sent = %+v, want a message of the topic app_mail_dlq", sent)
		}
		if value, _ := sent.Value.Encode(); string(value) != "value" {
			t.Errorf("value = %q", value)
		}
		if key, _ := sent.Key.Encode(); string(key) != "k" {
			t.Errorf("key = %q", key)
		}

		headers := map[string]string{}
		for _, h := range sent.Headers {
			headers[string(h.Key)] = string(h.Value)
		}
		want := map[string]string{"error": "boom", "attempts": "3", "group": "app_mail", "topic": "app_mail", "partition": "2", "offset": "41"}
		if !maps.Equal(headers, want) {
			t.Errorf("headers = %v, want %v", headers, want)
		}
		waitForLog(t, hook, "kafka message dead-lettered")
	})

	t.Run("no producer", func(t *testing.T) {
		hook := useHook(t)

		client := NewClient()
		client.sendDeadLetter(context.Background(), message, "app_mail", errors.New("boom"), 3)

		waitForLog(t, hook, "kafka message dropped: no producer for the dead letters")
		if client.Stats().Dropped != 1 {
			t.Errorf("dropped = %d", client.Stats().Dropped)
		}
	})

	t.Run("interrupted", func(t *testing.T) {
		hook := useHook(t)

		client := NewClient()
		client.Producer = &fakeProducer{input: make(chan *sarama.ProducerMessage)}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		client.sendDeadLetter(ctx, message, "app_mail", errors.New("boom"), 3)

		for _, entry := range hook.AllEntries() {
			if entry.Message == "kafka message dead-lettered" {
				t.Error("the message is not sent when the client is stopped")
			}
		}
	})
}

func TestClient_UseProducer(t *testing.T) {
	t.Parallel()

	client := NewClient()
	producer := newFakeProducer()
	client.UseProducer(producer)
	t.Cleanup(client.Close)

	client.SendMessageToTopic("hello", "users")

	if !client.HasProducer || producer.next(t).Topic != "users" {
		t.Error("the producer of the caller must receive the messages")
	}
}

//nolint:paralleltest // reads the shared log hook kafka.hook, through kafka.useHook
func TestClient_SendKeyedMessageToTopic(t *testing.T) {
	useHook(t)
	client, producer := producerClient(t)

	client.SendKeyedMessageToTopic("user-1", "keyed", "users")
	client.SendMessageToTopic("plain", "users")

	keyed := producer.next(t)
	key, err := keyed.Key.Encode()
	if err != nil || string(key) != "user-1" {
		t.Errorf("key = %q, %v", key, err)
	}

	plain := producer.next(t)
	if plain.Key != nil {
		t.Errorf("a message without key must have none, got %v", plain.Key)
	}

	ids := map[string]bool{}
	for _, m := range []*sarama.ProducerMessage{keyed, plain} {
		if len(m.Headers) != 1 || string(m.Headers[0].Key) != HeaderMessageID || len(m.Headers[0].Value) != messageIDLength {
			t.Fatalf("headers = %+v", m.Headers)
		}
		ids[string(m.Headers[0].Value)] = true
	}
	if len(ids) != 2 {
		t.Error("each message must have its own identifier")
	}
}

func TestClient_UseDeduplicator(t *testing.T) {
	t.Parallel()

	client := NewClient()
	dedup := broker.NewMemoryDeduplicator(1)
	client.UseDeduplicator(dedup)

	if client.Deduplicator != dedup {
		t.Error("the deduplicator is not set")
	}
}
