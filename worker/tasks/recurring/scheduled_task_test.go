package recurring

import (
	"math"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/common/config"
)

func TestScheduledTask_StartIn(t *testing.T) {
	t.Parallel()

	// The current time is 2026-10-30 10:00:00 UTC, whatever the local time zone is.
	current := time.Date(2026, 10, 30, 11, 0, 0, 0, time.FixedZone("CET", 3600))

	tests := []struct {
		startAt string
		want    time.Duration
	}{
		{"", defaultStartIn},
		{"14:30", 4*time.Hour + 30*time.Minute},
		{"9:00", 23 * time.Hour},
		{"10:00", 0},
		{"4:15am", 18*time.Hour + 15*time.Minute},
		{"4:15PM", 6*time.Hour + 15*time.Minute},
		{"12:30am", 14*time.Hour + 30*time.Minute},
		{"12:30pm", 2*time.Hour + 30*time.Minute},
		{" 14:30 ", 4*time.Hour + 30*time.Minute},
		{"1430", defaultStartIn},
		{"14:30:00", defaultStartIn},
		{"ab:cd", defaultStartIn},
		{"14:xx", defaultStartIn},
		{"24:00", defaultStartIn},
		{"-1:00", defaultStartIn},
		{"10:60", defaultStartIn},
		{"10:-5", defaultStartIn},
	}

	for _, tt := range tests {
		t.Run(tt.startAt, func(t *testing.T) {
			t.Parallel()

			task := ScheduledTask{RecurringTask: config.RecurringTask{StartAt: tt.startAt}}

			if got := task.startIn(current); got != tt.want {
				t.Errorf("StartIn() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestScheduledTask_StartIn_Seconds(t *testing.T) {
	t.Parallel()

	current := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	ptr := func(s uint) *uint { return &s }

	if got := (&ScheduledTask{RecurringTask: config.RecurringTask{StartIn: ptr(5)}}).StartIn(); got != 5*time.Second {
		t.Errorf("StartIn() = %v, want 5s", got)
	}

	tests := []struct {
		name    string
		startIn *uint
		startAt string
		want    time.Duration
	}{
		{"absent", nil, "", defaultStartIn},
		{"absent with start_at", nil, "14:30", 4*time.Hour + 30*time.Minute},
		{"zero", ptr(0), "", 0},
		{"positive", ptr(5), "", 5 * time.Second},
		{"zero over start_at", ptr(0), "14:30", 0},
		{"positive over start_at", ptr(90), "14:30", 90 * time.Second},
		{"longer than a duration", ptr(math.MaxUint), "", math.MaxInt64 / time.Second * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			task := ScheduledTask{RecurringTask: config.RecurringTask{StartAt: tt.startAt, StartIn: tt.startIn}}

			if got := task.startIn(current); got != tt.want {
				t.Errorf("StartIn() = %v, want %v", got, tt.want)
			}
		})
	}
}
