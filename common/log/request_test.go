package log

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// do sends a request through the logging middleware and returns the logged fields of the request.
func do(t *testing.T, logBodies bool, handler gin.HandlerFunc, req *http.Request) (map[string]any, *httptest.ResponseRecorder, *http.Request) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	hook := useHook(t)

	var seen *http.Request
	router := gin.New()
	router.Use(InjectRequestLogger(logBodies))
	router.Any("/*path", func(c *gin.Context) {
		seen = c.Request
		handler(c)
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	entry := hook.LastEntry()
	if entry == nil || entry.Message != "request" {
		t.Fatalf("the request is not logged: %+v", entry)
	}

	return entry.Data, rec, seen
}

func gzipped(t *testing.T, s string) []byte {
	t.Helper()

	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return b.Bytes()
}

//nolint:paralleltest // changes log.Main, through log.do
func TestInjectRequestLogger_Request(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/login?x=1", strings.NewReader(`{"password":"secret","email":"john.doe@example.com"}`))
	req.RemoteAddr = "1.2.3.4:1234"

	var body string
	fields, rec, seen := do(t, true, func(c *gin.Context) {
		b, _ := io.ReadAll(c.Request.Body)
		body = string(b)
		c.String(http.StatusCreated, "ok")
	}, req)

	if rec.Code != http.StatusCreated {
		t.Errorf("status = %d", rec.Code)
	}
	if !strings.Contains(body, "secret") || !strings.Contains(body, "john.doe@") {
		t.Errorf("the handler must still read the original body, got %q", body)
	}
	if seen.Header.Get(RequestIDHeaderName) == "" {
		t.Error("a request ID must be generated")
	}

	if fields["IP"] != "1.2.3.4" {
		t.Errorf("IP = %v", fields["IP"])
	}

	logged := fields["request"].(map[string]any)
	if logged["method"] != http.MethodPost || logged["URI"] != "/login?x=1" {
		t.Errorf("request = %v", logged)
	}
	if got := logged["body"].(string); strings.Contains(got, "secret") || strings.Contains(got, "john.doe") || !strings.Contains(got, `"password":"***"`) {
		t.Errorf("body not obfuscated: %q", got)
	}

	response := fields["response"].(map[string]any)
	if response["code"] != http.StatusCreated || response["body"] != "ok" {
		t.Errorf("response = %v", response)
	}
}

//nolint:paralleltest // changes log.Main, through log.do
func TestInjectRequestLogger_NoBodies(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/puzzles?x=1", strings.NewReader(`{"title":"a request body"}`))

	var body string
	fields, rec, _ := do(t, false, func(c *gin.Context) {
		b, _ := io.ReadAll(c.Request.Body)
		body = string(b)
		c.String(http.StatusOK, `[{"title":"a response body"}]`)
	}, req)

	if body != `{"title":"a request body"}` || !strings.Contains(rec.Body.String(), "a response body") {
		t.Errorf("the handler must read the body and the client receive the response, got %q and %q", body, rec.Body.String())
	}

	logged := fields["request"].(map[string]any)
	if _, ok := logged["body"]; ok {
		t.Errorf("the request body must not be logged, got %v", logged)
	}
	if logged["method"] != http.MethodPost || logged["URI"] != "/puzzles?x=1" {
		t.Errorf("request = %v", logged)
	}

	response := fields["response"].(map[string]any)
	if _, ok := response["body"]; ok {
		t.Errorf("the response body must not be logged, got %v", response)
	}
	if response["code"] != http.StatusOK {
		t.Errorf("response = %v", response)
	}
}

//nolint:paralleltest // changes log.Main, through log.do
func TestInjectRequestLogger_MasksSensitiveHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer abc.def.ghi")
	req.Header.Set("Proxy-Authorization", "Basic xyz")
	req.Header.Set("Cookie", "session=s3cr3t")
	req.Header.Set("X-Custom", "visible")
	req.Header["X-Empty"] = nil

	var seenAuth string
	fields, _, _ := do(t, false, func(c *gin.Context) {
		seenAuth = c.GetHeader("Authorization")
		c.Status(http.StatusOK)
	}, req)

	if seenAuth != "Bearer abc.def.ghi" {
		t.Errorf("the handler must still see the Authorization header, got %q", seenAuth)
	}

	headers := fields["request"].(map[string]any)["headers"].(map[string]string)
	for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie"} {
		if headers[name] != obfuscatorReplacingString {
			t.Errorf("%s = %q, want it masked", name, headers[name])
		}
	}
	if headers["X-Custom"] != "visible" {
		t.Errorf("X-Custom = %q", headers["X-Custom"])
	}
	if _, ok := headers["X-Empty"]; ok {
		t.Error("a header without value must not be logged")
	}
}

//nolint:paralleltest // changes log.Main, through log.do
func TestInjectRequestLogger_KeepsRequestID(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(RequestIDHeaderName, "abc")

	_, _, seen := do(t, false, func(c *gin.Context) {}, req)

	if got := seen.Header.Get(RequestIDHeaderName); got != "abc" {
		t.Errorf("request ID = %q, want abc", got)
	}
}

//nolint:paralleltest // changes log.Main, through log.do
func TestInjectRequestLogger_Multipart(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("a", "b")
	_ = w.Close()

	req := httptest.NewRequest(http.MethodPost, "/", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())

	fields, _, _ := do(t, true, func(c *gin.Context) {}, req)

	if got := fields["request"].(map[string]any)["body"]; got != "not logged" {
		t.Errorf("body = %v, want %q", got, "not logged")
	}
}

//nolint:paralleltest // changes log.Main, through log.do
func TestInjectRequestLogger_NoBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Body = nil

	fields, _, _ := do(t, true, func(c *gin.Context) {}, req)

	if got := fields["request"].(map[string]any)["body"]; got != "" {
		t.Errorf("body = %v, want empty", got)
	}
}

//nolint:paralleltest // changes log.Main, through log.do
func TestInjectRequestLogger_Error(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"string", "boom", "boom"},
		{"not a string", 42, "42"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields, _, _ := do(t, false, func(c *gin.Context) { c.Set(ErrorContextKey, tt.value) }, httptest.NewRequest(http.MethodGet, "/", nil))

			if fields["error"] != tt.want {
				t.Errorf("error = %v, want %q", fields["error"], tt.want)
			}
		})
	}
}

//nolint:paralleltest // changes log.Main, through log.do
func TestInjectRequestLogger_ResponseBody(t *testing.T) {
	tests := []struct {
		name      string
		write     func(c *gin.Context)
		wantBody  string
		wantError string
	}{
		{
			"plain with email",
			func(c *gin.Context) { c.String(http.StatusOK, `{"email":"john.doe@example.com"}`) },
			`{"email":"***@example.com"}`, "",
		},
		{
			"gzipped",
			func(c *gin.Context) { c.Data(http.StatusOK, "application/json", gzipped(t, "hello john@x.io")) },
			"***@x.io", "",
		},
		{
			"corrupted gzip",
			func(c *gin.Context) { c.Data(http.StatusOK, "text/plain", []byte{31, 139, 1, 2, 3}) },
			"", "can not uncompress body",
		},
		{
			"truncated gzip",
			func(c *gin.Context) { c.Data(http.StatusOK, "text/plain", gzipped(t, strings.Repeat("abc", 100))[:20]) },
			"", "can not uncompress body",
		},
		{
			"too short to be gzipped",
			func(c *gin.Context) { c.String(http.StatusOK, "a") },
			"a", "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields, rec, _ := do(t, true, tt.write, httptest.NewRequest(http.MethodGet, "/", nil))

			response := fields["response"].(map[string]any)
			if response["body"] != tt.wantBody {
				t.Errorf("body = %q, want %q", response["body"], tt.wantBody)
			}
			if got, _ := response["error"].(string); got != tt.wantError {
				t.Errorf("error = %q, want %q", got, tt.wantError)
			}
			if rec.Body.Len() == 0 {
				t.Error("the client must still receive the response")
			}
		})
	}
}

func TestObfuscateBody(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
		want string
	}{
		{"password", `{"password":"secret"}`, `{"password":"***"}`},
		{"spaces and other keys", `{"new_password" : "a\"b", "x":"y"}`, `{"new_password" : "***", "x":"y"}`},
		{"tokens", `{"auth_token":"a.b.c","token":"t","Client_Secret":"s"}`, `{"auth_token":"***","token":"***","Client_Secret":"***"}`},
		{"not a string", `{"token":12}`, `{"token":12}`},
		{"email", `{"email":"john@x.io"}`, `{"email":"***@x.io"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := string(obfuscateBody([]byte(tt.body))); got != tt.want {
				t.Errorf("obfuscateBody() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestObfuscateQuery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		query string
		want  string
	}{
		{"x=1", "x=1"},
		{"token=abc&x=1", "token=%2A%2A%2A&x=1"},
		{"reset_password_code=1&Secret=2", "Secret=%2A%2A%2A&reset_password_code=%2A%2A%2A"},
		{"a=%zz", obfuscatorReplacingString},
	}

	for _, tt := range tests {
		if got := obfuscateQuery(tt.query); got != tt.want {
			t.Errorf("obfuscateQuery(%q) = %q, want %q", tt.query, got, tt.want)
		}
	}
}

//nolint:paralleltest // changes log.Main, through log.do
func TestInjectRequestLogger_ResponseSecrets(t *testing.T) {
	fields, rec, _ := do(t, true, func(c *gin.Context) {
		c.String(http.StatusOK, `{"auth_token":"a.b.c"}`)
	}, httptest.NewRequest(http.MethodGet, "/?token=abc", nil))

	if got := fields["response"].(map[string]any)["body"]; got != `{"auth_token":"***"}` {
		t.Errorf("response body = %v, want the token masked", got)
	}
	if got := fields["request"].(map[string]any)["URI"]; got != "/?token=%2A%2A%2A" {
		t.Errorf("URI = %v, want the token masked", got)
	}
	if !strings.Contains(rec.Body.String(), "a.b.c") {
		t.Error("the client must still receive the token")
	}
}

//nolint:paralleltest // changes log.Main, through log.useHook
func TestInjectRequestLogger_BodyOverLimit(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":"0123456789"}`))

	var readErr error
	var read string
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 5) })
	router.Use(InjectRequestLogger(true))
	router.POST("/", func(c *gin.Context) {
		b, err := io.ReadAll(c.Request.Body)
		read, readErr = string(b), err
	})

	useHook(t)
	router.ServeHTTP(httptest.NewRecorder(), req)

	var maxErr *http.MaxBytesError
	if !errors.As(readErr, &maxErr) || read != `{"a":` {
		t.Errorf("handler read %q, %v; want the bytes allowed then the limit error", read, readErr)
	}
}

//nolint:paralleltest // changes log.Main, through log.useHook
func TestInjectRequestLogger_ContextAttributes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useHook(t)

	var attrs []any
	router := gin.New()
	router.Use(InjectRequestLogger(false))
	router.GET("/puzzle/:id", func(c *gin.Context) {
		attrs = AttributesFromContext(c.Request.Context())
		if viaGin := AttributesFromContext(c); !reflect.DeepEqual(viaGin, attrs) {
			t.Errorf("attributes through the gin context = %v, want %v", viaGin, attrs)
		}
	})

	req := httptest.NewRequest(http.MethodGet, "/puzzle/abc?token=secret", nil)
	req.Header.Set(RequestIDHeaderName, "req-1")
	router.ServeHTTP(httptest.NewRecorder(), req)

	want := []any{"request_id", "req-1", "method", http.MethodGet, "route", "/puzzle/:id"}
	if !reflect.DeepEqual(attrs, want) {
		t.Errorf("attributes = %v, want %v", attrs, want)
	}
}
