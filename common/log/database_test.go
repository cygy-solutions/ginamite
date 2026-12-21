package log

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	commonErrors "github.com/cygy-solutions/ginamite/common/errors"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

//nolint:paralleltest // changes log.Main, through log.useHook
func TestDatabaseError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"not found", commonErrors.ErrNotFound, false},
		{"other", errors.New("boom"), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hook := useHook(t)
			DatabaseError(tt.err, "users")

			if got := len(hook.AllEntries()) == 1; got != tt.want {
				t.Fatalf("logged = %v, want %v", got, tt.want)
			}
			if tt.want {
				entry := hook.LastEntry()
				if entry.Data["collection"] != "users" || entry.Data["error"] != "boom" {
					t.Errorf("fields = %v", entry.Data)
				}
			}
		})
	}
}

//nolint:paralleltest // changes log.Main, through log.useHook
func TestDatabaseOperationError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"not found", commonErrors.ErrNotFound, false},
		{"other", errors.New("boom"), true},
		{"canceled", context.Canceled, false},
		{"wrapped canceled", fmt.Errorf("find: %w", context.Canceled), false},
		{"deadline exceeded", fmt.Errorf("find: %w", context.DeadlineExceeded), true},
		{"duplicate key", mongo.WriteException{WriteErrors: mongo.WriteErrors{{Code: 11000, Message: "E11000 duplicate key"}}}, false},
		{"wrapped duplicate key on update", fmt.Errorf("update: %w", mongo.CommandError{Code: 11001}), false},
		{"duplicate key through mongos", mongo.CommandError{Code: 16460, Message: "insert failed: E11000 duplicate key"}, false},
		{"other server error", mongo.CommandError{Code: 16460, Message: "insert failed"}, true},
		{"other write error", mongo.WriteException{WriteErrors: mongo.WriteErrors{{Code: 121, Message: "validation failed"}}}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hook := useHook(t)
			ctx := ContextWithAttributes(context.Background(), "request_id", "r1", "route", "/puzzle/:id")
			DatabaseOperationError(ctx, tt.err, "Aggregate", "scores")

			if got := len(hook.AllEntries()) == 1; got != tt.want {
				t.Fatalf("logged = %v, want %v", got, tt.want)
			}
			if !tt.want {
				return
			}

			entry := hook.LastEntry()
			if entry.Message != "database error" || entry.Level != slog.LevelError || entry.Data["error"] != tt.err.Error() {
				t.Errorf("entry = %+v", entry)
			}
			for key, want := range map[string]any{"operation": "Aggregate", "collection": "scores", "request_id": "r1", "route": "/puzzle/:id"} {
				if entry.Data[key] != want {
					t.Errorf("%s = %v, want %v", key, entry.Data[key], want)
				}
			}
		})
	}
}

//nolint:paralleltest // changes log.Main, through log.useHook
func TestDatabaseOperationError_NilContext(t *testing.T) {
	hook := useHook(t)

	//nolint:staticcheck // a nil context is tolerated
	DatabaseOperationError(nil, errors.New("boom"), "Find", "users")

	entry := hook.LastEntry()
	if entry == nil || entry.Data["operation"] != "Find" || entry.Data["collection"] != "users" {
		t.Errorf("entry = %+v", entry)
	}
}

func TestPackageOf(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"github.com/cygy-solutions/ginamite/common/log.DatabaseError": "github.com/cygy-solutions/ginamite/common/log",
		"github.com/cygy/app/model.(*Score).Save":                     "github.com/cygy/app/model",
		"main.main": "main",
		"main":      "main",
	}

	for function, want := range tests {
		if got := packageOf(function); got != want {
			t.Errorf("packageOf(%q) = %q, want %q", function, got, want)
		}
	}
}
