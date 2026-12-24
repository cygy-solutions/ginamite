package authentication

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cygy-solutions/ginamite/common/config"

	"github.com/gin-gonic/gin"
)

// limitPasswordHashes sets the number of password hashes computed at once for the time of a test.
func limitPasswordHashes(tb testing.TB, n int) {
	tb.Helper()

	SetMaxPasswordHashes(n)
	tb.Cleanup(func() { SetMaxPasswordHashes(config.DefaultMaxPasswordHashes) })
}

// passwordHashCalls are the functions which compute a password hash with a context, by name.
func passwordHashCalls(t *testing.T) map[string]func(ctx context.Context) error {
	t.Helper()

	hash, err := EncryptPassword("Secret123456")
	if err != nil {
		t.Fatal(err)
	}
	compare := func(hash string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			_, err := ComparePasswordContext(ctx, "Secret123456", hash)
			return err
		}
	}

	return map[string]func(ctx context.Context) error{
		"new password": func(ctx context.Context) error {
			_, err := EncryptPasswordContext(ctx, "Secret123456")
			return err
		},
		"known account":            compare(hash),
		"legacy hash":              compare(legacyHash(t, "Secret123456")),
		"account without password": compare(""),
		"unknown account":          func(ctx context.Context) error { return DummyCompareContext(ctx, "Secret123456") },
	}
}

//nolint:paralleltest // changes authentication.passwordSlots
func TestSetMaxPasswordHashes(t *testing.T) {
	if got := MaxPasswordHashes(); got != config.DefaultMaxPasswordHashes {
		t.Errorf("slots = %d, want the default %d", got, config.DefaultMaxPasswordHashes)
	}
	for n, want := range map[int]int{3: 3, 1: 1, 0: 1, -1: 1} {
		limitPasswordHashes(t, n)
		if got := MaxPasswordHashes(); got != want {
			t.Errorf("SetMaxPasswordHashes(%d): slots = %d, want %d", n, got, want)
		}
	}
}

// Many requests at once, new passwords and checks together, never hold more slots than the setting, and all end.
//
//nolint:paralleltest // changes authentication.passwordSlots
func TestPasswordHashes_AtOnce(t *testing.T) {
	const maximum = 3
	calls := passwordHashCalls(t)
	limitPasswordHashes(t, maximum)

	var running, most atomic.Int32
	var wg sync.WaitGroup
	for range 2 {
		for name, call := range calls {
			wg.Go(func() {
				if err := call(t.Context()); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			})
		}
	}
	for range 8 {
		wg.Go(func() {
			release, err := acquirePasswordSlot(t.Context())
			if err != nil {
				t.Error(err)
				return
			}
			now := running.Add(1)
			for {
				seen := most.Load()
				if now <= seen || most.CompareAndSwap(seen, now) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			running.Add(-1)
			release()
		})
	}
	wg.Wait()

	if got := most.Load(); got > maximum {
		t.Errorf("%d hashes at once, want at most %d", got, maximum)
	}
	if got := len(*passwordSlots.Load()); got != 0 {
		t.Errorf("%d slots still held once every hash is computed", got)
	}
}

// Every function waits while the slots are held, whether the account exists or not, and computes once one is free.
//
//nolint:paralleltest // changes authentication.passwordSlots
func TestPasswordHashes_Wait(t *testing.T) {
	for name, call := range passwordHashCalls(t) {
		t.Run(name, func(t *testing.T) {
			limitPasswordHashes(t, 1)
			synctest.Test(t, func(t *testing.T) {
				SetMaxPasswordHashes(1) // again: the channel must belong to the bubble
				release, err := acquirePasswordSlot(t.Context())
				if err != nil {
					t.Fatal(err)
				}

				done := make(chan error, 1)
				go func() { done <- call(t.Context()) }()
				synctest.Wait()
				select {
				case err := <-done:
					t.Fatalf("returned %v while the only slot is held, want it to wait", err)
				default:
				}

				release()
				if err := <-done; err != nil {
					t.Errorf("error = %v once the slot is free", err)
				}
			})
		})
	}
}

// A context which ends during the wait stops it with ErrBusy and frees the place: the next request gets the slot.
//
//nolint:paralleltest // changes authentication.passwordSlots
func TestPasswordHashes_ContextDone(t *testing.T) {
	for name, call := range passwordHashCalls(t) {
		t.Run(name, func(t *testing.T) {
			limitPasswordHashes(t, 1)
			synctest.Test(t, func(t *testing.T) {
				SetMaxPasswordHashes(1) // again: the channel must belong to the bubble
				release, err := acquirePasswordSlot(t.Context())
				if err != nil {
					t.Fatal(err)
				}

				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- call(ctx) }()
				synctest.Wait()
				cancel()

				if err := <-done; !errors.Is(err, ErrBusy) || !errors.Is(err, context.Canceled) {
					t.Errorf("error = %v, want ErrBusy and context.Canceled", err)
				}

				release()
				if err := call(ctx); !errors.Is(err, ErrBusy) {
					t.Errorf("error = %v with a context already done and a free slot, want ErrBusy", err)
				}
				if got := len(*passwordSlots.Load()); got != 0 {
					t.Errorf("%d slots held, want none", got)
				}
				if err := call(t.Context()); err != nil {
					t.Errorf("error = %v for the next request", err)
				}
			})
		})
	}
}

// Past the longest wait, a call with a context computes nothing and returns ErrBusy, and its place is free: the next
// request gets the slot.
//
//nolint:paralleltest // changes authentication.passwordSlots
func TestPasswordHashes_LongestWait(t *testing.T) {
	for name, call := range passwordHashCalls(t) {
		t.Run(name, func(t *testing.T) {
			limitPasswordHashes(t, 1)
			synctest.Test(t, func(t *testing.T) {
				SetMaxPasswordHashes(1) // again: the channel must belong to the bubble
				release, err := acquirePasswordSlot(t.Context())
				if err != nil {
					t.Fatal(err)
				}

				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
				for _, ctx := range []context.Context{t.Context(), c} {
					start := time.Now()
					if err := call(ctx); !errors.Is(err, ErrBusy) || !errors.Is(err, context.DeadlineExceeded) {
						t.Errorf("error = %v with a %T, want ErrBusy and context.DeadlineExceeded", err, ctx)
					}
					if got := time.Since(start); got != config.DefaultMaxPasswordHashWait {
						t.Errorf("waited %s with a %T, want %s", got, ctx, config.DefaultMaxPasswordHashWait)
					}
				}

				release()
				if got := len(*passwordSlots.Load()); got != 0 {
					t.Errorf("%d slots held, want none", got)
				}
				if err := call(t.Context()); err != nil {
					t.Errorf("error = %v for the next request", err)
				}
			})
		})
	}
}

// The functions without context wait past the longest wait, as long as needed.
//
//nolint:paralleltest // changes authentication.passwordSlots
func TestPasswordHashes_WithoutContext(t *testing.T) {
	hash, err := EncryptPassword("Secret123456")
	if err != nil {
		t.Fatal(err)
	}

	for name, call := range map[string]func() bool{
		"new password":    func() bool { _, err := EncryptPassword("Secret123456"); return err == nil },
		"known account":   func() bool { return ComparePassword("Secret123456", hash) },
		"unknown account": func() bool { DummyCompare("Secret123456"); return true },
	} {
		t.Run(name, func(t *testing.T) {
			limitPasswordHashes(t, 1)
			synctest.Test(t, func(t *testing.T) {
				SetMaxPasswordHashes(1) // again: the channel must belong to the bubble
				release, err := acquirePasswordSlot(t.Context())
				if err != nil {
					t.Fatal(err)
				}

				done := make(chan bool, 1)
				go func() { done <- call() }()
				time.Sleep(2 * config.DefaultMaxPasswordHashWait)
				select {
				case <-done:
					t.Fatal("returned while the only slot is held, want it to wait")
				default:
				}

				release()
				if !<-done {
					t.Error("failed once the slot is free")
				}
			})
		})
	}
}

// The handlers give their gin context, which never ends by itself: the one of the request counts.
func TestPasswordHashes_GinContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)

	if _, err := EncryptPasswordContext(c, "Secret123456"); err != nil {
		t.Errorf("error = %v, want none while the request runs", err)
	}
	cancel()
	if _, err := EncryptPasswordContext(c, "Secret123456"); !errors.Is(err, ErrBusy) {
		t.Errorf("error = %v once the request ended, want ErrBusy", err)
	}
}

// BenchmarkEncryptPassword measures the choice of config.DefaultMaxPasswordHashes: 32 requests ask for a hash at the
// same time, and wait for their turn. It reports the 95th percentile of their duration, wait included, and the memory
// the heap took from the system. Run each case in its own process, with the limits of the container:
//
//	go test -c -o auth.test ./common/authentication
//	docker run --rm --cpus=1 --memory=256m -v "$PWD/auth.test:/auth.test" debian:trixie \
//	  /auth.test -test.run='^$' -test.bench='EncryptPassword/max=2$'
func BenchmarkEncryptPassword(b *testing.B) {
	const requests = 32

	for _, maximum := range []int{1, 2, 4, 8} {
		b.Run(fmt.Sprintf("max=%d", maximum), func(b *testing.B) {
			limitPasswordHashes(b, maximum)

			var next atomic.Int64
			durations := make([]time.Duration, b.N)
			var wg sync.WaitGroup
			for range requests {
				wg.Go(func() {
					for i := next.Add(1); i <= int64(b.N); i = next.Add(1) {
						start := time.Now()
						if _, err := EncryptPasswordContext(b.Context(), "Secret123456"); err != nil {
							b.Error(err)
						}
						durations[i-1] = time.Since(start)
					}
				})
			}
			wg.Wait()

			var stats runtime.MemStats
			runtime.ReadMemStats(&stats)
			slices.Sort(durations)
			b.ReportMetric(float64(durations[len(durations)*95/100].Milliseconds()), "p95-ms")
			b.ReportMetric(float64(stats.HeapSys)/(1<<20), "heap-MiB")
		})
	}
}
