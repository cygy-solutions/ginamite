// Package texts holds the rules of the texts typed by the users, the same wherever they are typed.
package texts

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Clean returns the text without the spaces and line breaks at its start and end, empty if none of its characters is
// visible. The invisible characters of a visible text stay: some emojis end with one.
func Clean(text string) string {
	if !strings.ContainsFunc(text, visible) {
		return ""
	}

	return strings.TrimSpace(text)
}

// visible returns false for the spaces, the control characters, the zero-width ones, the fillers and the blank Braille
// pattern.
func visible(char rune) bool {
	return !unicode.IsSpace(char) && !unicode.IsControl(char) && char != '\u2800' &&
		!unicode.In(char, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// emailAddressExpression matches a name, "@" and a domain with a dot: "@bob" and "bob@home" are not email addresses. Only
// a name between double quotes may hold spaces and "@".
var emailAddressExpression = regexp.MustCompile(`^(?:".+"|[^\s\p{Z}@]+)@[^\s\p{Z}@]+\.[^\s\p{Z}@]+$`)

// IsEmailAddress reports whether the text has a name, "@" and a domain with a dot, without spaces around.
func IsEmailAddress(text string) bool {
	return emailAddressExpression.MatchString(text)
}

// TooLongError is returned by a storage which refuses a text over its maximum length, in characters.
type TooLongError struct{ MaxLength int }

func (e TooLongError) Error() string {
	return "text longer than " + strconv.Itoa(e.MaxLength) + " characters"
}
