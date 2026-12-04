package recurring

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/config"
	"github.com/cygy-solutions/ginamite/worker/internal/workertest"
)

func TestScheduler_Load(t *testing.T) {
	t.Parallel()

	s := NewScheduler()

	s.Load([]config.RecurringTask{{Name: "a", Interval: 10}, {Name: ""}, {Name: "b", Enabled: true}})

	if len(s.tasks) != 2 || s.tasks["a"].Interval != 10 || !s.tasks["b"].Enabled {
		t.Errorf("s.tasks = %+v", s.tasks)
	}
}

func TestScheduler_SetFunc(t *testing.T) {
	t.Parallel()

	s := NewScheduler()
	s.Load([]config.RecurringTask{{Name: "a"}})

	s.SetFunc("a", func(context.Context, string) {})
	s.SetFunc("unknown", func(context.Context, string) {})

	if s.tasks["a"].f == nil {
		t.Error("the function of the task is not set")
	}
	if _, ok := s.tasks["unknown"]; ok {
		t.Error("a task must not be created by SetFunc")
	}
}

//nolint:paralleltest // reads the shared log hook workertest.Hook
func TestScheduler_Start(t *testing.T) {
	s := NewScheduler()

	var mu sync.Mutex
	var delays []time.Duration
	ticks := make(chan time.Time)
	s.wait = func(d time.Duration) <-chan time.Time {
		mu.Lock()
		delays = append(delays, d)
		mu.Unlock()

		return ticks
	}

	runs := make(chan string, 10)
	s.Load([]config.RecurringTask{
		{Name: "ok", Interval: 5, StartAt: "bad", Enabled: true},
		{Name: "disabled", Interval: 5},
		{Name: "no func", Interval: 5, Enabled: true},
		{Name: "no interval", Enabled: true},
	})
	s.SetFunc("ok", func(_ context.Context, name string) { runs <- name })
	s.SetFunc("disabled", func(context.Context, string) { t.Error("a disabled task must not run") })
	s.SetFunc("no interval", func(context.Context, string) { t.Error("a task without interval must not run") })

	workertest.Hook.Reset()
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)

	for range 3 {
		ticks <- time.Now()

		select {
		case name := <-runs:
			if name != "ok" {
				t.Errorf("task %q ran", name)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the task did not run")
		}
	}
	// The next wait is interrupted by the cancellation, and Wait returns.
	cancel()
	s.Wait()

	mu.Lock()
	defer mu.Unlock()
	// The interval runs from the start of a run: the time of the run is taken from the next delay.
	if len(delays) < 3 || delays[0] != defaultStartIn || !nearInterval(delays[1]) || !nearInterval(delays[2]) {
		t.Errorf("delays = %v", delays)
	}

	reasons := map[string]string{}
	levels := map[string]slog.Level{}
	for _, entry := range workertest.Hook.AllEntries() {
		if entry.Message == "task not scheduled" {
			name := entry.Data["name"].(string)
			reasons[name] = entry.Data["reason"].(string)
			levels[name] = entry.Level
		}
	}
	want := map[string]string{"disabled": "not enabled", "no func": "func not defined", "no interval": "interval not defined"}
	if len(reasons) != len(want) {
		t.Fatalf("reasons = %v, want %v", reasons, want)
	}
	for name, reason := range want {
		if reasons[name] != reason {
			t.Errorf("reason of %q = %q, want %q", name, reasons[name], reason)
		}
	}
	// A disabled task is expected, the others are errors.
	wantLevels := map[string]slog.Level{"disabled": slog.LevelInfo, "no func": slog.LevelError, "no interval": slog.LevelError}
	for name, level := range wantLevels {
		if levels[name] != level {
			t.Errorf("level of %q = %v, want %v", name, levels[name], level)
		}
	}
}

// nearInterval reports whether d is the interval of 5 seconds minus the short time of a run.
func nearInterval(d time.Duration) bool {
	return d <= 5*time.Second && d > 4*time.Second
}

func TestScheduler_NoTask(t *testing.T) {
	t.Parallel()

	s := NewScheduler()

	// No task: nothing is started, and Wait returns at once.
	s.Start(t.Context())
	s.Wait()
}

//nolint:paralleltest // reads the shared log hook workertest.Hook
func TestScheduler_PanicAndLongRun(t *testing.T) {
	s := NewScheduler()

	var mu sync.Mutex
	var delays []time.Duration
	ticks := make(chan time.Time)
	s.wait = func(d time.Duration) <-chan time.Time {
		mu.Lock()
		delays = append(delays, d)
		mu.Unlock()

		return ticks
	}

	runs := make(chan int, 10)
	count := 0
	f := func(context.Context, string) {
		count++
		runs <- count
		if count == 1 {
			panic("boom")
		}
	}

	workertest.Hook.Reset()
	ctx, cancel := context.WithCancel(context.Background())
	// run is called directly, with an interval of 1 ns: every run is longer, without a sleep. Start would raise it to
	// 5 seconds.
	done := make(chan struct{})
	go func() {
		s.run(ctx, "task", 0, time.Nanosecond, f)
		close(done)
	}()

	// The panic of the first run is logged, and the task runs again.
	for want := 1; want <= 2; want++ {
		ticks <- time.Now()
		if got := <-runs; got != want {
			t.Fatalf("run = %d, want %d", got, want)
		}
	}
	cancel()
	<-done

	mu.Lock()
	defer mu.Unlock()
	// After the long run the next one is due at once.
	if len(delays) != 3 || delays[2] != 0 {
		t.Errorf("delays = %v, want no delay after a run longer than the interval", delays)
	}

	panicked := false
	for _, entry := range workertest.Hook.AllEntries() {
		if e, ok := entry.Data["error"].(string); ok && e == "the task panicked: boom" {
			panicked = true
		}
	}
	if !panicked {
		t.Error("the panic of the task must be logged")
	}
}

//nolint:paralleltest // reads the shared log hook workertest.Hook
func TestScheduler_Start_Bounds(t *testing.T) {
	huge := uint(math.MaxUint)
	s := NewScheduler()
	s.wait = func(time.Duration) <-chan time.Time { return nil } // No run: only the scheduling is checked.
	s.Load([]config.RecurringTask{
		{Name: "0 s", Interval: 0, Enabled: true},
		{Name: "1 s", Interval: 1, Enabled: true},
		{Name: "5 s", Interval: 5, Enabled: true},
		{Name: "huge interval", Interval: huge, Enabled: true},
		{Name: "huge start_in", Interval: 5, StartIn: &huge, Enabled: true},
	})
	for name := range s.tasks {
		s.SetFunc(name, func(context.Context, string) {})
	}

	workertest.Hook.Reset()
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	cancel()
	s.Wait()

	longest := math.MaxInt64 / time.Second * time.Second
	scheduled := map[string][2]any{}
	errors := map[string]string{}
	for _, entry := range workertest.Hook.AllEntries() {
		name, _ := entry.Data["name"].(string)
		switch entry.Message {
		case "task scheduled":
			scheduled[name] = [2]any{entry.Data["interval"], entry.Data["start in"]}
		case "task not scheduled", "interval out of bounds", "start_in out of bounds":
			if entry.Level != slog.LevelError {
				t.Errorf("%q of %q logged at %v, want an error", entry.Message, name, entry.Level)
			}
			errors[name] = entry.Message
		}
	}

	wantErrors := map[string]string{
		"0 s":           "task not scheduled",
		"1 s":           "interval out of bounds",
		"huge interval": "interval out of bounds",
		"huge start_in": "start_in out of bounds",
	}
	if len(errors) != len(wantErrors) {
		t.Errorf("errors = %v, want %v", errors, wantErrors)
	}
	for name, message := range wantErrors {
		if errors[name] != message {
			t.Errorf("error of %q = %q, want %q", name, errors[name], message)
		}
	}

	wantIntervals := map[string]time.Duration{"1 s": 5 * time.Second, "5 s": 5 * time.Second, "huge interval": longest, "huge start_in": 5 * time.Second}
	if len(scheduled) != len(wantIntervals) {
		t.Errorf("scheduled = %v, want %v", scheduled, wantIntervals)
	}
	for name, interval := range wantIntervals {
		if got := scheduled[name][0]; got != interval {
			t.Errorf("interval of %q = %v, want %v", name, got, interval)
		}
	}
	if got := scheduled["huge start_in"][1]; got != longest {
		t.Errorf("start in of a huge start_in = %v, want %v", got, longest)
	}
}

func TestScheduler_WaitForTheRunningRun(t *testing.T) {
	t.Parallel()

	ticks := make(chan time.Time, 1)

	started := make(chan struct{})
	finished := false
	s := NewScheduler()
	s.wait = func(time.Duration) <-chan time.Time { return ticks }
	s.Load([]config.RecurringTask{{Name: "task", Interval: 60, Enabled: true}})
	s.SetFunc("task", func(ctx context.Context, _ string) {
		close(started)
		<-ctx.Done() // A task returns once the worker stops.
		finished = true
	})

	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	ticks <- time.Now()
	<-started

	cancel()
	s.Wait()

	if !finished {
		t.Error("Wait must wait for the running run")
	}
}

func TestScheduler_HasFunc(t *testing.T) {
	t.Parallel()

	s := NewScheduler()
	s.Load([]config.RecurringTask{{Name: "a"}, {Name: "b"}})
	s.SetFunc("a", func(context.Context, string) {})

	if !s.HasFunc("a") || s.HasFunc("b") || s.HasFunc("unknown") {
		t.Errorf("HasFunc: a = %v, b = %v, unknown = %v", s.HasFunc("a"), s.HasFunc("b"), s.HasFunc("unknown"))
	}
}
