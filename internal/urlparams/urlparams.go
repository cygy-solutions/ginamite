// Package urlparams replaces the parameters of the URLs of the routes.
package urlparams

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// Replace replaces each parameter of url, prefixed by a colon, with its value in params. The values are inserted as
// literal text, in a single pass: a value like ":id" is not replaced again. The longest names are replaced first, so
// that ":id" does not alter ":identifier".
func Replace(url string, params map[string]string) string {
	names := slices.SortedFunc(maps.Keys(params), func(a, b string) int { return cmp.Compare(len(b), len(a)) })

	replacements := make([]string, 0, 2*len(names))
	for _, name := range names {
		replacements = append(replacements, ":"+name, params[name])
	}

	return strings.NewReplacer(replacements...).Replace(url)
}
