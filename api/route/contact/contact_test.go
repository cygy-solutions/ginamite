package contact

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/common"
)

//nolint:paralleltest // changes contact.testStorage
func TestPost(t *testing.T) {
	setup(t)

	long := func(n int) string { return strings.Repeat("é", n) }
	body := func(email, subject, text string) string {
		return `{"email_address":"` + email + `","subject":"` + subject + `","text":"` + text + `"}`
	}

	tests := []struct {
		name       string
		body       string
		create     func(context.Context, string, string, string) error
		wantStatus int
	}{
		{"missing email address", body("", "s", "t"), nil, http.StatusBadRequest},
		{"missing subject", body("a@b.c", "", "t"), nil, http.StatusBadRequest},
		{"missing text", body("a@b.c", "s", ""), nil, http.StatusBadRequest},
		{"subject too long", body("a@b.c", long(common.ContactSubjectMaxLength+1), "t"), nil, http.StatusBadRequest},
		{"text too long", body("a@b.c", "s", long(common.ContactTextMaxLength+1)), nil, http.StatusBadRequest},
		{"longest subject", body("a@b.c", long(common.ContactSubjectMaxLength), "t"), nil, http.StatusCreated},
		{"longest text", body("a@b.c", "s", long(common.ContactTextMaxLength)), nil, http.StatusCreated},
		{"invalid email address", body("abc", "s", "t"), nil, http.StatusBadRequest},
		{"created without storage", body("a@b.c", "s", "t"), nil, http.StatusCreated},
		{"storage fails", body("a@b.c", "s", "t"), func(context.Context, string, string, string) error { return errors.New("boom") }, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testStorage.create = tt.create
			if got := serve(Post, http.MethodPost, "/", tt.body); got != tt.wantStatus {
				t.Errorf("status = %d, want %d", got, tt.wantStatus)
			}
		})
	}

	t.Run("created and stored", func(t *testing.T) {
		var email, subject, text string
		testStorage.create = func(_ context.Context, e, s, x string) error {
			email, subject, text = e, s, x
			return nil
		}

		if got := serve(Post, http.MethodPost, "/", body("a@b.c", "subject", "text")); got != http.StatusCreated {
			t.Fatalf("status = %d, want %d", got, http.StatusCreated)
		}
		if email != "a@b.c" || subject != "subject" || text != "text" {
			t.Errorf("stored = %q, %q, %q", email, subject, text)
		}
	})

	t.Run("texts stored without the spaces around", func(t *testing.T) {
		var email, subject, text string
		testStorage.create = func(_ context.Context, e, s, x string) error {
			email, subject, text = e, s, x
			return nil
		}

		longest := long(common.ContactSubjectMaxLength)
		if got := serve(Post, http.MethodPost, "/", body(" a@b.c ", " "+longest+" ", `\n two\nlines \n`)); got != http.StatusCreated {
			t.Fatalf("status = %d, want %d", got, http.StatusCreated)
		}
		if email != "a@b.c" || subject != longest || text != "two\nlines" {
			t.Errorf("stored = %q, %q, %q, want them trimmed", email, subject, text)
		}
	})

	address := func(length int) string { return long(length-len("@b.c")) + "@b.c" }
	refusals := []struct{ name, body, reason string }{
		{"spaces-only email address", body("   ", "s", "t"), "error.contact.email_address.not_found.reason"},
		{"blank subject", body("a@b.c", "   ", "t"), "error.contact.subject.not_found.reason"},
		{"invisible text", body("a@b.c", "s", `\u200b`), "error.contact.text.not_found.reason"},
		{"email address without a domain", body("a@", "s", "t"), "error.contact.email_address.invalid.reason"},
		{"email address too long", body(address(common.EmailAddressMaxLength+1), "s", "t"), "error.request.parameter.text.too_long.reason"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			rec := serveRecorder(Post, http.MethodPost, "/", tt.body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tt.reason) {
				t.Errorf("status = %d, body = %s, want %d and %s", rec.Code, rec.Body.String(), http.StatusBadRequest, tt.reason)
			}
		})
	}

	t.Run("longest email address", func(t *testing.T) {
		if got := serve(Post, http.MethodPost, "/", body(address(common.EmailAddressMaxLength), "s", "t")); got != http.StatusCreated {
			t.Errorf("status = %d, want %d", got, http.StatusCreated)
		}
	})
}
