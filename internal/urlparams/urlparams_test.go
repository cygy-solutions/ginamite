package urlparams

import "testing"

func TestReplace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		url    string
		params map[string]string
		want   string
	}{
		{"no parameter", "/page", nil, "/page"},
		{"one parameter", "/page/:id", map[string]string{"id": "42"}, "/page/42"},
		{"several parameters", "/:category/:id", map[string]string{"id": "42", "category": "books"}, "/books/42"},
		{"every occurrence", "/:id/:id", map[string]string{"id": "1"}, "/1/1"},
		{"unknown parameter", "/:id", map[string]string{"other": "x"}, "/:id"},
		{"a name is the start of the next one", "/:id/:identifier", map[string]string{"id": "1", "identifier": "2"}, "/1/2"},
		{"a name is the start of the previous one", "/:identifier/:id", map[string]string{"id": "1", "identifier": "2"}, "/2/1"},
		{"a value is the next parameter", "/:id/:slug", map[string]string{"id": ":slug", "slug": "x"}, "/:slug/x"},
		{"a value is a shorter parameter", "/:slug/:id", map[string]string{"slug": ":id", "id": "1"}, "/:id/1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The result must not depend on the order of the map.
			for range 20 {
				if got := Replace(tt.url, tt.params); got != tt.want {
					t.Fatalf("Replace() = %q, want %q", got, tt.want)
				}
			}
		})
	}
}
