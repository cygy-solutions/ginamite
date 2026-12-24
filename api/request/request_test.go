package request

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/common/config"
	"github.com/cygy-solutions/ginamite/common/ctxkey"

	"github.com/gin-gonic/gin"
)

func TestUnescape(t *testing.T) {
	t.Parallel()

	tests := []struct{ name, in, want string }{
		{"no backslash", "abc", "abc"},
		{"double backslash", `a\\b`, `a\b`},
		{"single backslash", `a\b`, `a\b`},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := Unescape(tt.in); got != tt.want {
				t.Errorf("Unescape(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

//nolint:paralleltest // changes apitest.Localization, through request.initLocalization
func TestDecodeBody(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	initLocalization(t)

	tests := []struct {
		name       string
		body       string
		limit      int64
		want       string
		wantOK     bool
		wantStatus int
	}{
		{"valid json", `{"name":"john"}`, 0, "john", true, http.StatusOK},
		{"spaces around the json", " \r\n{\"name\":\"john\"}\n\t ", 0, "john", true, http.StatusOK},
		{"as large as the limit", `{"name":"john"}`, 15, "john", true, http.StatusOK},
		{"empty body", ``, 0, "", true, http.StatusOK},
		{"spaces only", " \r\n\t", 0, "", true, http.StatusOK},
		{"invalid json", `{"name":`, 0, "", false, http.StatusBadRequest},
		{"wrong type", `{"name":1}`, 0, "", false, http.StatusBadRequest},
		{"second json value", `{"name":"john"}{"name":"jane"}`, 0, "", false, http.StatusBadRequest},
		{"text after the json", `{"name":"john"} x`, 0, "", false, http.StatusBadRequest},
		{"over the limit", `{"name":"john"}`, 5, "", false, http.StatusRequestEntityTooLarge},
		{"spaces over the limit", `{"name":"john"}     `, 15, "", false, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sent := strings.NewReader(tt.body)
			c, recorder := apitest.NewContext("POST", "/", sent)
			ctxLocale.Set(c, "", "en")
			if tt.limit > 0 {
				c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, tt.limit)
			}
			p := &payload{}

			if ok := DecodeBody(c, p); ok != tt.wantOK {
				t.Fatalf("DecodeBody() = %v, want %v", ok, tt.wantOK)
			}
			if tt.wantStatus != http.StatusRequestEntityTooLarge && sent.Len() != 0 {
				t.Errorf("%d bytes of the body left unread, want none", sent.Len())
			}
			c.Writer.WriteHeaderNow()

			if p.Name != tt.want {
				t.Errorf("Name = %q, want %q", p.Name, tt.want)
			}
			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
		})
	}
}

// A server reads the body to its end, whether its length is announced or not.
func TestDecodeBody_Server(t *testing.T) {
	t.Parallel()

	const body = `{"name":"john"}`

	for name, length := range map[string]int64{"length announced": int64(len(body)), "length not announced": -1} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var received int64
			var decoded struct{ Name string }
			var rest []byte
			engine := gin.New()
			engine.POST("/", func(c *gin.Context) {
				received = c.Request.ContentLength
				if DecodeBody(c, &decoded) {
					rest, _ = io.ReadAll(c.Request.Body)
				}
			})
			server := httptest.NewServer(engine)
			defer server.Close()

			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.ContentLength = length
			res, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()

			if res.StatusCode != http.StatusOK || received != length || decoded.Name != "john" || len(rest) != 0 {
				t.Errorf("status = %d, length = %d, name = %q, rest = %q, want 200, %d, john and nothing", res.StatusCode, received, decoded.Name, rest, length)
			}
		})
	}
}

//nolint:paralleltest // changes apitest.Localization, through request.initLocalization
func TestGetOffsetAndLimit(t *testing.T) {
	initLocalization(t)

	tests := []struct {
		name       string
		query      string
		wantOK     bool
		wantOffset int
		wantLimit  int
		wantField  string
	}{
		{"defaults", "", true, 0, 10, ""},
		{"values", "?offset=5&limit=20", true, 5, 20, ""},
		{"invalid offset falls back to the default", "?offset=x", true, 0, 10, ""},
		{"negative offset", "?offset=-1", false, 0, 0, OffsetParameterName},
		{"zero limit", "?limit=0", false, 0, 0, LimitParameterName},
		{"negative limit", "?limit=-1", false, 0, 0, LimitParameterName},
		{"limit not a number", "?limit=abc", false, 0, 0, LimitParameterName},
		{"limit too big for an int", "?limit=99999999999999999999", false, 0, 0, LimitParameterName},
		{"empty limit", "?limit=", false, 0, 0, LimitParameterName},
		{"limit of 1", "?limit=1", true, 0, 1, ""},
		{"limit above the maximum", "?limit=51", false, 0, 0, LimitParameterName},
		{"limit equal to the maximum", "?limit=50", true, 0, 50, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, recorder := apitest.NewContext("GET", "/"+tt.query, nil)
			ctxLocale.Set(c, "", "en")

			ok, offset, limit := GetOffsetAndLimit(c, 0, 10, 50)
			if ok != tt.wantOK || offset != tt.wantOffset || limit != tt.wantLimit {
				t.Errorf("GetOffsetAndLimit() = (%v, %d, %d), want (%v, %d, %d)", ok, offset, limit, tt.wantOK, tt.wantOffset, tt.wantLimit)
			}
			c.Writer.WriteHeaderNow()
			if !tt.wantOK && recorder.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
			}
			if tt.wantField != "" && !strings.Contains(recorder.Body.String(), `"field":"`+tt.wantField+`"`) {
				t.Errorf("body = %s, want the field %q", recorder.Body.String(), tt.wantField)
			}
		})
	}
}

func TestGetOffsetAndGetLimit_NothingStored(t *testing.T) {
	t.Parallel()

	c, _ := apitest.NewContext("GET", "/", nil)

	if GetOffset(c) != 0 || GetLimit(c) != 0 {
		t.Error("GetOffset and GetLimit must return 0 when nothing is stored")
	}
}

//nolint:paralleltest // changes apitest.Localization, through request.initLocalization
func TestGetLocaleValue(t *testing.T) {
	initLocalization(t)
	testConfig := &config.Configuration{SupportedLocales: []string{"en", "fr"}}

	tests := []struct {
		name       string
		target     string
		want       string
		wantOK     bool
		wantStatus int
	}{
		{"supported locale", "/FR", "fr", true, http.StatusOK},
		{"unsupported locale", "/es", "", false, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			var ok bool
			router := gin.New()
			router.Use(ctxkey.Config.Inject(testConfig), ctxLocaleMiddleware())
			router.GET("/:locale", func(c *gin.Context) {
				got, ok = GetLocaleValue(c, "locale", "msg")
				c.Status(http.StatusOK)
			})

			req, _ := http.NewRequest(http.MethodGet, tt.target, nil)
			recorder := apitest.Serve(router, req)

			if got != tt.want || ok != tt.wantOK {
				t.Errorf("GetLocaleValue() = (%q, %v), want (%q, %v)", got, ok, tt.want, tt.wantOK)
			}
			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
		})
	}
}

//nolint:paralleltest // changes apitest.Localization, through request.initLocalization
func TestGetLocaleValue_Missing(t *testing.T) {
	initLocalization(t)

	c, recorder := apitest.NewContext("GET", "/", nil)
	ctxkey.Config.Set(c, config.NewConfiguration())
	ctxLocale.Set(c, "", "en")

	if got, ok := GetLocaleValue(c, "locale", "msg"); got != "" || ok {
		t.Errorf("GetLocaleValue() = (%q, %v), want (\"\", false)", got, ok)
	}
	c.Writer.WriteHeaderNow()
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}
