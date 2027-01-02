package mail

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/internal/apitest"
	"github.com/cygy-solutions/ginamite/api/route/audit"
	"github.com/cygy-solutions/ginamite/common/ctxkey"

	"github.com/gin-gonic/gin"
)

const (
	testSecret  = "a-test-secret-of-the-mail-check-32"
	testAddress = "john@example.com"
)

// fakeStorage is a Storage recording the addresses and returning the IDs and the error of the test.
type fakeStorage struct {
	addresses []string
	userIDs   []string
	err       error
	okAddress string // The address which never fails, if any.
}

func (f *fakeStorage) MarkEmailAddressUndeliverable(_ context.Context, emailAddress string) ([]string, error) {
	f.addresses = append(f.addresses, emailAddress)
	if emailAddress == f.okAddress {
		return f.userIDs, nil
	}

	return f.userIDs, f.err
}

// fakeAudit is an audit.Storage recording the lines.
type fakeAudit struct {
	audit.Storage

	lines []audit.Line
}

func (f *fakeAudit) WriteAuditLine(_ context.Context, line audit.Line) error {
	f.lines = append(f.lines, line)

	return nil
}

// serve sends the body to the endpoint protected by the secret, with the header Authorization unless empty. It returns
// the response, the lines of the audit log and the errors of the context.
func serve(t *testing.T, storage Storage, secret, authorization, body string) (*httptest.ResponseRecorder, []audit.Line, []string) {
	t.Helper()

	apitest.InitLocalization(t, map[string]string{"placeholder": "placeholder"})
	lines := &fakeAudit{}
	var errs []string

	router := gin.New()
	router.Use(ctxkey.Localization.Inject(apitest.Localization), ctxLocale.Inject("en", []string{"en"}), audit.Inject(lines), Inject(storage))
	router.Use(func(c *gin.Context) {
		c.Next()
		errs = c.Errors.Errors()
	})
	router.POST(UndeliverablePath, MustHaveSecret(secret), MarkUndeliverable)

	req := httptest.NewRequest(http.MethodPost, UndeliverablePath, strings.NewReader(body))
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}

	return apitest.Serve(router, req), lines.lines, errs
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestMustHaveSecret(t *testing.T) {
	tests := []struct {
		name          string
		secret        string
		authorization string
		want          int
	}{
		{"right secret", testSecret, "Bearer " + testSecret, http.StatusNoContent},
		{"no header", testSecret, "", http.StatusUnauthorized},
		{"wrong secret", testSecret, "Bearer another-secret-of-the-same-length", http.StatusUnauthorized},
		{"start of the secret", testSecret, "Bearer " + testSecret[:10], http.StatusUnauthorized},
		{"secret without its scheme", testSecret, testSecret, http.StatusUnauthorized},
		{"empty secret given", testSecret, "Bearer ", http.StatusUnauthorized},
		{"no secret configured", "", "Bearer ", http.StatusUnauthorized},
		{"no secret configured nor given", "", "", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeStorage{userIDs: []string{"user-1"}}
			recorder, lines, _ := serve(t, storage, tt.secret, tt.authorization, `{"email_address":"`+testAddress+`"}`)

			if recorder.Code != tt.want {
				t.Errorf("status = %d, want %d", recorder.Code, tt.want)
			}
			if refused := tt.want == http.StatusUnauthorized; refused && (len(storage.addresses) != 0 || len(lines) != 0 || recorder.Body.Len() != 0) {
				t.Errorf("addresses = %v, lines = %+v, body = %q, want nothing done nor told", storage.addresses, lines, recorder.Body)
			}
		})
	}
}

// The answer is the same whether an account has the address or not: only the audit log tells it.
//
//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestMarkUndeliverable(t *testing.T) {
	const body = `{"email_address":" ` + testAddress + `\t"}`

	changed := &fakeStorage{userIDs: []string{"user-1", "user-2"}}
	changedAnswer, lines, _ := serve(t, changed, testSecret, "Bearer "+testSecret, body)
	unchanged := &fakeStorage{}
	unchangedAnswer, noLines, errs := serve(t, unchanged, testSecret, "Bearer "+testSecret, body)

	if changedAnswer.Code != http.StatusNoContent || unchangedAnswer.Code != changedAnswer.Code || changedAnswer.Body.Len() != 0 || unchangedAnswer.Body.Len() != 0 || !reflect.DeepEqual(changedAnswer.Header(), unchangedAnswer.Header()) {
		t.Errorf("answers = %+v and %+v, want the same 204", changedAnswer, unchangedAnswer)
	}
	for _, storage := range []*fakeStorage{changed, unchanged} {
		if len(storage.addresses) != 1 || storage.addresses[0] != testAddress {
			t.Errorf("addresses = %q, want the address trimmed", storage.addresses)
		}
	}

	if len(lines) != 2 || len(noLines) != 0 || len(errs) != 0 {
		t.Fatalf("lines = %+v and %+v, errors = %v, want one line by account changed", lines, noLines, errs)
	}
	for i, object := range []string{"user/user-1", "user/user-2"} {
		line := lines[i]
		values := map[string]any{"origin": "mail_check", "valid_email_address": false}
		if line.Action != "user.email_address.undeliverable" || line.Object != object || line.Manager != "" || line.ByKey || !reflect.DeepEqual(line.Values, values) {
			t.Errorf("line = %+v, want the change of %s by the mail check, without the address", line, object)
		}
	}
}

// The mail server reports the ASCII form of an accented domain, the account has the address as it was typed.
//
//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestMarkUndeliverable_AccentedDomain(t *testing.T) {
	tests := []struct {
		name, address string
		want          []string
	}{
		{"ASCII form", "ada@xn--exmple-cua.com", []string{"ada@xn--exmple-cua.com", "ada@exämple.com"}},
		{"accented", "ada@exämple.com", []string{"ada@exämple.com"}},
		{"ASCII", "Ada@Example.com", []string{"Ada@Example.com"}},
		{"wrong ASCII form", "ada@xn--a.com", []string{"ada@xn--a.com"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeStorage{}
			recorder, _, _ := serve(t, storage, testSecret, "Bearer "+testSecret, `{"email_address":"`+tt.address+`"}`)

			if recorder.Code != http.StatusNoContent || !reflect.DeepEqual(storage.addresses, tt.want) {
				t.Errorf("status = %d, addresses = %q, want a 204 and %q", recorder.Code, storage.addresses, tt.want)
			}
		})
	}
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestMarkUndeliverable_InvalidBody(t *testing.T) {
	for _, body := range []string{"", "nope", "{}", `{"email_address":" "}`, `{"email_address":"john"}`, `{"email_address":42}`} {
		t.Run(body, func(t *testing.T) {
			storage := &fakeStorage{}
			recorder, _, _ := serve(t, storage, testSecret, "Bearer "+testSecret, body)

			if recorder.Code != http.StatusBadRequest || len(storage.addresses) != 0 {
				t.Errorf("status = %d, addresses = %v, want a 400 and nothing done", recorder.Code, storage.addresses)
			}
		})
	}
}

//nolint:paralleltest // changes apitest.Localization, through apitest.InitLocalization
func TestMarkUndeliverable_Errors(t *testing.T) {
	const body = `{"email_address":"` + testAddress + `"}`

	t.Run("the accounts changed before the error are in the audit log, and the error is not logged", func(t *testing.T) {
		storage := &fakeStorage{userIDs: []string{"user-1"}, err: errors.New("boom " + testAddress)}
		recorder, lines, errs := serve(t, storage, testSecret, "Bearer "+testSecret, body)

		if recorder.Code != http.StatusInternalServerError || len(lines) != 1 || len(errs) != 0 || recorder.Body.Len() != 0 {
			t.Errorf("status = %d, lines = %+v, errors = %v, body = %q", recorder.Code, lines, errs, recorder.Body)
		}
	})

	t.Run("an error on the first form only", func(t *testing.T) {
		storage := &fakeStorage{err: errors.New("boom"), okAddress: "ada@exämple.com"}
		recorder, _, _ := serve(t, storage, testSecret, "Bearer "+testSecret, `{"email_address":"ada@xn--exmple-cua.com"}`)

		if recorder.Code != http.StatusInternalServerError || len(storage.addresses) != 2 {
			t.Errorf("status = %d, addresses = %q, want a 500 and both forms tried", recorder.Code, storage.addresses)
		}
	})

	t.Run("without storage", func(t *testing.T) {
		recorder, _, errs := serve(t, nil, testSecret, "Bearer "+testSecret, body)

		if recorder.Code != http.StatusInternalServerError || len(errs) != 1 || errs[0] != errNoStorage.Error() {
			t.Errorf("status = %d, errors = %v, want a 500 and the missing storage", recorder.Code, errs)
		}
	})
}
