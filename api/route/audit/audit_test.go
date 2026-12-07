package audit

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	ctxAuthToken "github.com/cygy-solutions/ginamite/api/context/authtoken"
	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/common/ctxkey"

	"github.com/gin-gonic/gin"
)

const testSecret = "secret"

var errBoom = errors.New("boom")

// fakeStorage records the lines written and the arguments of the reads.
type fakeStorage struct {
	lines         []Line
	writeErr      error
	filter        Filter
	offset, limit int64
	readErr       error
}

func (f *fakeStorage) WriteAuditLine(_ context.Context, line Line) error {
	f.lines = append(f.lines, line)

	return f.writeErr
}

func (f *fakeStorage) GetAuditLines(_ context.Context, filter Filter, offset, limit int64) (any, error) {
	f.filter, f.offset, f.limit = filter, offset, limit

	return []string{"line"}, f.readErr
}

// serve sends a GET request, with the auth token of the manager if any, to the handlers mounted on "/", the storage
// injected unless nil.
func serve(t *testing.T, storage Storage, manager, query string, handlers ...gin.HandlerFunc) int {
	t.Helper()

	apitest.InitLocalization(t, map[string]string{"placeholder": "placeholder"})
	router := gin.New()
	router.Use(ctxkey.Localization.Inject(apitest.Localization), ctxLocale.Inject("en", []string{"en"}), ctxAuthToken.Parse(testSecret, nil, false))
	if storage != nil {
		router.Use(Inject(storage))
	}
	router.GET("/", handlers...)

	req, _ := http.NewRequest(http.MethodGet, "/"+query, nil)
	if manager != "" {
		req.Header.Set("Authorization", "Bearer "+apitest.SignToken(t, testSecret, manager, "token-1", false))
	}

	return apitest.Serve(router, req).Code
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestByManager(t *testing.T) {
	storage := &fakeStorage{}
	values := map[string]any{"locale": "fr"}
	code := serve(t, storage, "manager-1", "", func(c *gin.Context) {
		ByManager(c, "user.settings.update", User("user-1"), values)
		c.Status(http.StatusOK)
	})

	if code != http.StatusOK || len(storage.lines) != 1 {
		t.Fatalf("status = %d, lines = %+v", code, storage.lines)
	}
	line := storage.lines[0]
	if line.Manager != "manager-1" || line.ByKey || line.Action != "user.settings.update" || line.Object != "user/user-1" || line.Values["locale"] != "fr" || time.Since(line.Date) > time.Minute {
		t.Errorf("line = %+v", line)
	}
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestByKey(t *testing.T) {
	storage := &fakeStorage{}
	serve(t, storage, "", "", func(c *gin.Context) { ByKey(c, "account.registration.validate", User("user-1"), nil) })

	if len(storage.lines) != 1 || storage.lines[0].Manager != "" || !storage.lines[0].ByKey || storage.lines[0].Date.IsZero() {
		t.Errorf("lines = %+v", storage.lines)
	}
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestWrite(t *testing.T) {
	date := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	t.Run("the date of the line is kept", func(t *testing.T) {
		storage := &fakeStorage{}
		serve(t, storage, "", "", func(c *gin.Context) { Write(c, Line{Action: "site.order.refund", Date: date}) })

		if len(storage.lines) != 1 || !storage.lines[0].Date.Equal(date) {
			t.Errorf("lines = %+v", storage.lines)
		}
	})

	t.Run("an error is only logged", func(t *testing.T) {
		storage := &fakeStorage{writeErr: errBoom}
		code := serve(t, storage, "", "", func(c *gin.Context) {
			Write(c, Line{Action: "user.disable"})
			c.Status(http.StatusOK)
		})

		if code != http.StatusOK {
			t.Errorf("status = %d, want %d", code, http.StatusOK)
		}
	})

	t.Run("nothing is saved without storage", func(t *testing.T) {
		code := serve(t, nil, "", "", func(c *gin.Context) {
			Write(c, Line{Action: "user.disable"})
			c.Status(http.StatusOK)
		})

		if code != http.StatusOK {
			t.Errorf("status = %d, want %d", code, http.StatusOK)
		}
	})
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestGetAdminAudit(t *testing.T) {
	paging := request.VerifyLimitAndOffset(0, 25, 100)

	t.Run("filters and pages", func(t *testing.T) {
		storage := &fakeStorage{}
		code := serve(t, storage, "", "?manager=m&object=user/u&offset=50&limit=10", paging, GetAdminAudit)

		if code != http.StatusOK || storage.filter != (Filter{Manager: "m", Object: "user/u"}) || storage.offset != 50 || storage.limit != 10 {
			t.Errorf("status = %d, storage = %+v", code, storage)
		}
	})

	t.Run("read error", func(t *testing.T) {
		if code := serve(t, &fakeStorage{readErr: errBoom}, "", "", paging, GetAdminAudit); code != http.StatusInternalServerError {
			t.Errorf("status = %d, want %d", code, http.StatusInternalServerError)
		}
	})

	t.Run("without storage", func(t *testing.T) {
		if code := serve(t, nil, "", "", paging, GetAdminAudit); code != http.StatusInternalServerError {
			t.Errorf("status = %d, want %d", code, http.StatusInternalServerError)
		}
	})
}
