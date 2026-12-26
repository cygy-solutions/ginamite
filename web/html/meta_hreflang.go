package html

// HrefLang is the URL of the page for a locale or a language, as in the hreflang tags.
type HrefLang struct {
	Href   string
	Locale string

	varsReplaced bool // The variables of Href are replaced once: it is then literal text.
}
