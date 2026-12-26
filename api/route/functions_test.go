package route

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/api/rights"
	"github.com/cygy-solutions/ginamite/api/route/audit"
	"github.com/cygy-solutions/ginamite/common/ctxkey"

	"github.com/gin-gonic/gin"
)

func newTestRouter() (*gin.Engine, *Router) {
	engine := gin.New()
	router := NewRouter(engine, "v1", false, "secret", "terms-1", nil, nil, nil)

	return engine, router
}

// routeSet returns the "METHOD path" of the routes registered in the engine.
func routeSet(engine *gin.Engine) map[string]bool {
	set := map[string]bool{}
	for _, r := range engine.Routes() {
		set[r.Method+" "+r.Path] = true
	}

	return set
}

// setEnabled sets every "Enabled" field of the struct to the value.
func setEnabled(v reflect.Value, enabled bool) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			field := v.Field(i)
			if v.Type().Field(i).Name == "Enabled" && field.Kind() == reflect.Bool {
				field.SetBool(enabled)
				continue
			}
			setEnabled(field, enabled)
		}
	default:
	}
}

func TestNewRouter(t *testing.T) {
	t.Parallel()

	engine, router := newTestRouter()

	if router.Group.BasePath() != "/v1" {
		t.Errorf("BasePath() = %q, want /v1", router.Group.BasePath())
	}
	if router.ProductionEnvironment {
		t.Error("ProductionEnvironment = true, want false")
	}

	handlers := reflect.ValueOf(router.Handlers)
	for i := range handlers.NumField() {
		if handlers.Field(i).IsNil() {
			t.Errorf("handler %s is nil", handlers.Type().Field(i).Name)
		}
	}

	if !router.DefaultRoutes.Status.Enabled || router.DefaultRoutes.Status.Paths.Get.Path != "/status" {
		t.Errorf("status route = %+v, want it enabled on /status", router.DefaultRoutes.Status)
	}
	if len(engine.Routes()) != 0 {
		t.Errorf("NewRouter() registered %d routes, want none before LoadDefaultRoutes", len(engine.Routes()))
	}
}

func TestRouter_Rights(t *testing.T) {
	t.Parallel()

	_, router := newTestRouter()

	if router.Rights(true, nil) == nil {
		t.Error("Rights() = nil, want a handler")
	}
}

func TestRouter_LoadDefaultRoutes(t *testing.T) {
	t.Parallel()

	engine, router := newTestRouter()
	router.LoadDefaultRoutes()

	routes := routeSet(engine)
	for _, want := range []string{
		"GET /v1/status",
		"GET /v1/locales",
		"GET /v1/timezones",
		"GET /v1/notifications",
		"GET /v1/terms",
		"POST /v1/registration",
		"POST /v1/forgotPassword",
		"POST /v1/auth/login",
		"DELETE /v1/auth/token/:id",
		"GET /v1/account/notifications",
		"GET /v1/users/enabled",
		"GET /v1/contact",
	} {
		if !routes[want] {
			t.Errorf("route %q is not registered", want)
		}
	}
	if len(routes) < 50 {
		t.Errorf("%d routes registered, want at least 50", len(routes))
	}
}

// Stand-ins of the middlewares of the session, recognized by their names in the handlers of a route.
func sessionStub(*gin.Context) {}
func validStub(*gin.Context)   {}
func termsStub(*gin.Context)   {}

// Each default route has the middlewares of the session, in this order and once: a session, valid, and the latest terms
// to change something under /account. A route opened by the link of an email has none, its key stands for the session.
// Any other route is listed here, with its reason.
func TestRouter_LoadDefaultRoutes_SessionMiddlewares(t *testing.T) {
	t.Parallel()

	const (
		public        = "open to everyone"
		opening       = "opens an account or a session"
		notifications = "the state of a notification does not depend on the terms"
		leaving       = "a user who refuses the latest terms can leave"
	)
	all := []string{"sessionStub", "validStub", "termsStub"}
	exceptions := map[string]struct {
		middlewares []string
		reason      string
	}{
		"GET /v1/status":                 {nil, public},
		"GET /v1/locales":                {nil, public},
		"GET /v1/timezones":              {nil, public},
		"GET /v1/notifications":          {nil, public},
		"GET /v1/terms":                  {nil, public},
		"GET /v1/terms/version":          {nil, public},
		"GET /v1/debug/expiredToken":     {nil, public},
		"POST /v1/username/availability": {nil, public},
		"POST /v1/contact":               {nil, public},
		"POST /v1/registration":          {nil, opening},
		"POST /v1/registration/facebook": {nil, opening},
		"POST /v1/registration/google":   {nil, opening},
		"POST /v1/registration/resend":   {nil, opening},
		"POST /v1/forgotPassword":        {nil, opening},
		"POST /v1/auth/login":            {nil, opening},
		"POST /v1/auth/login/facebook":   {nil, opening},
		"POST /v1/auth/login/google":     {nil, opening},

		"DELETE /v1/auth/logout":                     {all[:1], "a logout answers whatever the storage holds"},
		"POST /v1/auth/refreshToken":                 {all[:1], "the storage extends only a token it has"},
		"DELETE /v1/account/notifications/:id":       {all[:2], notifications},
		"PUT /v1/account/notifications/:id/read":     {all[:2], notifications},
		"PUT /v1/account/notifications/:id/notified": {all[:2], notifications},
		"POST /v1/account/confirmEmailAddress":       {all[:2], "an email address is confirmed before or after the terms are accepted"},
		"POST /v1/account/delete":                    {all[:2], leaving},
		"POST /v1/account/disable":                   {all[:2], leaving},
	}

	var names []string
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		names = c.HandlerNames()
		c.Abort()
	})
	router := NewRouter(engine, "v1", false, "secret", "terms-1", nil, nil, nil)
	router.Handlers.MustBeAuthenticated = sessionStub
	router.Handlers.MustAuthenticationBeValid = validStub
	router.Handlers.MustHaveAcceptedTheLatestVersionOfTerms = termsStub
	router.LoadDefaultRoutes()

	for _, r := range engine.Routes() {
		name := r.Method + " " + r.Path

		want, reason := all[:2], "needs a session"
		exception, ok := exceptions[name]
		switch {
		case ok:
			want, reason = exception.middlewares, exception.reason
			delete(exceptions, name)
		case strings.HasSuffix(r.Path, "/:key"):
			want, reason = nil, "opened by the link of an email"
		case r.Method != http.MethodGet && strings.HasPrefix(r.Path, "/v1/account/"):
			want, reason = all, "changes the account"
		}

		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(r.Method, r.Path, nil))
		var got []string
		for _, handler := range names {
			if _, short, _ := strings.Cut(handler, "/route."); slices.Contains(all, short) {
				got = append(got, short)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: middlewares = %v, want %v (%s)", name, got, want, reason)
		}
	}

	for name := range exceptions {
		t.Errorf("%s is an exception but not a route", name)
	}
}

func TestRouter_LoadDefaultRoutes_Disabled(t *testing.T) {
	t.Parallel()

	engine, router := newTestRouter()
	setEnabled(reflect.ValueOf(&router.DefaultRoutes).Elem(), false)
	router.LoadDefaultRoutes()

	// Only the debug route remains, it is not a default route.
	routes := routeSet(engine)
	if len(routes) != 1 || !routes["GET /v1/debug/expiredToken"] {
		t.Errorf("routes = %v, want only the debug route when every default route is disabled", routes)
	}
}

func TestRouter_LoadDefaultRoutes_Production(t *testing.T) {
	t.Parallel()

	engine := gin.New()
	router := NewRouter(engine, "v1", true, "secret", "terms-1", nil, nil, nil)
	router.LoadDefaultRoutes()

	if routeSet(engine)["GET /v1/debug/expiredToken"] {
		t.Error("the debug route is registered in production")
	}
}

func TestRouter_LoadDefaultRoutes_PathsDisabled(t *testing.T) {
	t.Parallel()

	engine, router := newTestRouter()
	router.DefaultRoutes.Status.Paths.Get.Enabled = false
	router.LoadDefaultRoutes()

	if routeSet(engine)["GET /v1/status"] {
		t.Error("the status route is registered, want it disabled")
	}
}

func TestRouter_StatusRoute(t *testing.T) {
	t.Parallel()

	engine, router := newTestRouter()
	router.LoadDefaultRoutes()

	req, _ := http.NewRequest(http.MethodGet, "/v1/status", nil)
	recorder := apitest.Serve(engine, req)

	if recorder.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
}

// auditLines is an audit.Storage recording the page asked.
type auditLines struct{ offset, limit int64 }

func (a *auditLines) WriteAuditLine(context.Context, audit.Line) error { return nil }

func (a *auditLines) GetAuditLines(_ context.Context, _ audit.Filter, offset, limit int64) (any, error) {
	a.offset, a.limit = offset, limit

	return []audit.Line{}, nil
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestRouter_AuditRoute(t *testing.T) {
	apitest.InitLocalization(t, map[string]string{"placeholder": "placeholder"})

	tests := []struct {
		name      string
		admin     bool
		query     string
		want      int
		wantLimit int64
	}{
		{"admin, default page", true, "", http.StatusOK, 25},
		{"admin, largest page", true, "?limit=100", http.StatusOK, 100},
		{"admin, page too large", true, "?limit=101", http.StatusBadRequest, 0},
		{"manager without the admin flag", false, "", http.StatusUnauthorized, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &auditLines{}
			engine := gin.New()
			engine.Use(ctxkey.Localization.Inject(apitest.Localization), ctxLocale.Inject("en", []string{"en"}), audit.Inject(storage))
			abilities := func(context.Context, string) (bool, []string, error) {
				return tt.admin, []string{rights.AbilityToManageUsers, rights.AbilityToManageContacts}, nil
			}
			lookups := 0
			isValid := func(context.Context, string) (bool, error) {
				lookups++
				return true, nil
			}
			router := NewRouter(engine, "v1", false, "secret", "terms-1", isValid, nil, abilities)
			router.LoadDefaultRoutes()

			req, _ := http.NewRequest(http.MethodGet, "/v1/admin/audit"+tt.query, nil)
			req.Header.Set("Authorization", "Bearer "+apitest.SignToken(t, "secret", "manager-1", "token-1", false))

			if got := apitest.Serve(engine, req).Code; got != tt.want || storage.limit != tt.wantLimit {
				t.Errorf("status = %d, limit = %d, want %d and %d", got, storage.limit, tt.want, tt.wantLimit)
			}
			if lookups != 1 {
				t.Errorf("%d lookups of the token, want 1", lookups)
			}
		})
	}
}

func TestLimited(t *testing.T) {
	t.Parallel()

	handler := func(*gin.Context) {}
	limit := func(*gin.Context) {}

	if got := limited(nil, handler); len(got) != 1 {
		t.Errorf("without limit: %d handlers, want 1", len(got))
	}
	if got := limited(limit, handler, handler); len(got) != 3 {
		t.Errorf("with a limit: %d handlers, want 3", len(got))
	}
}

func TestRouter_LoadDefaultRoutes_Limits(t *testing.T) {
	t.Parallel()

	engine, router := newTestRouter()
	calls := map[string]int{}
	limit := func(name string) gin.HandlerFunc {
		return func(c *gin.Context) {
			calls[name]++
			c.AbortWithStatus(http.StatusTooManyRequests)
		}
	}
	router.Limits = RateLimits{Authentication: limit("authentication"), Registration: limit("registration"), ForgotPassword: limit("forgot_password"), Confirmation: limit("confirmation"), Contact: limit("contact")}
	router.LoadDefaultRoutes()

	for _, tt := range []struct{ method, path, group string }{
		{http.MethodPost, "/v1/auth/login", "authentication"},
		{http.MethodPost, "/v1/registration", "registration"},
		{http.MethodPost, "/v1/forgotPassword", "forgot_password"},
		// The resend has its own limit: the registration and the validation do not use up its tries.
		{http.MethodPost, "/v1/registration/resend", "confirmation"},
		{http.MethodPost, "/v1/contact", "contact"},
	} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(tt.method, tt.path, nil))

		if recorder.Code != http.StatusTooManyRequests || calls[tt.group] != 1 {
			t.Errorf("%s %s: status = %d, limit calls = %v", tt.method, tt.path, recorder.Code, calls)
		}
	}
}
