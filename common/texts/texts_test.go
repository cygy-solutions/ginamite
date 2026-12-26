package texts

import "testing"

func TestClean(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct{ text, want string }{
		"empty":                            {"", ""},
		"spaces and line breaks":           {" \t\r\n\u00a0\u2003\u2028\u3000 ", ""},
		"zero-width":                       {"\u200b\u200c\u200d\u2060\ufeff\u00ad", ""},
		"zero-width between spaces":        {" \u200b \u200b ", ""},
		"direction marks":                  {"\u200e\u200f\u202a\u202c", ""},
		"fillers":                          {"\u034f\u115f\u1160\u3164\uffa0\u2800", ""},
		"variation selectors":              {"\ufe0f\ufe0f\ufe0f", ""},
		"control":                          {"\x00\x01\x7f", ""},
		"around":                           {" \n nice  one\nreally \n", "nice  one\nreally"},
		"emoji alone":                      {"\U0001f600", "\U0001f600"},
		"heart, a variation selector last": {" \u2764\ufe0f ", "\u2764\ufe0f"},
		"other alphabets":                  {"é привет 你好", "é привет 你好"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := Clean(tt.text); got != tt.want {
				t.Errorf("Clean(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestIsEmailAddress(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]bool{
		"":                              false,
		"john":                          false,
		"john@":                         false,
		"@example.com":                  false,
		"john@home":                     false,
		"john@home.":                    false,
		"john@doe@example.com":          false,
		"john doe@example.com":          false,
		"john\u2003doe@example.com":     false,
		" john@example.com":             false,
		"john\uff20example.com":         false, // the full-width "@"
		"john@example.com":              true,
		"JOHN+news@mail.example.co":     true,
		"j\u00f6hn@example.com":         true,
		`"john doe"@example.com`:        true,
		`"john@doe"@mail.example.co.uk`: true,
	} {
		t.Run(text, func(t *testing.T) {
			t.Parallel()

			if got := IsEmailAddress(text); got != want {
				t.Errorf("IsEmailAddress(%q) = %v, want %v", text, got, want)
			}
		})
	}
}
