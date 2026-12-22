// Package account provides the handlers to manage the account of a user: registration, login, tokens, password, email address and settings.
package account

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common/authentication"
	registrationError "github.com/cygy-solutions/ginamite/common/errors/registration"
	"github.com/cygy-solutions/ginamite/common/localization"

	res "github.com/cygy-solutions/ginamite/common/response"
	"github.com/gin-gonic/gin"
	"golang.org/x/text/unicode/norm"
)

// CheckUsernameParameter checks the username parameter. The spam filters run before the rules of the format, so that a
// spammer gets the error of an existing account and never learns why the username is refused.
func CheckUsernameParameter(c *gin.Context, username, parameterName string) bool {
	locale := ctxLocale.Get(c)

	// Username is mandatory.
	if username == "" {
		message := ctxkey.Localization.Get(c).Translate(locale)("error.username.not_found.message")
		reason := ctxkey.Localization.Get(c).Translate(locale)("error.username.not_found.reason")
		recovery := ctxkey.Localization.Get(c).Translate(locale)("error.username.not_found.recovery")

		response.NotFoundParameterValue(c, parameterName, message, reason, recovery)
		return false
	}

	// Username must not contain invalid strings.
	// Do not accept some patterns because of spam.
	if doesUsernameContainForbiddenStrings(c, username) || !isUsernamePatternAccepted(username) {
		// Spoof the error, if it happens it's because of a spam bot.
		t := ctxkey.Localization.Get(c).Translate(locale)
		response.PreconditionFailedWithError(c, res.Error{
			Domain:   registrationError.Domain,
			Code:     registrationError.AccountAlreadyExists,
			Message:  t("error.registration.message"),
			Reason:   t("error.registration.account.already_exists.reason"),
			Recovery: t("error.registration.account.already_exists.recovery"),
		})
		return false
	}

	// Username must not be an email address. This rule runs before the other ones of the format, which would only make the
	// user try another address.
	if isEmailAddress(username) {
		message := ctxkey.Localization.Get(c).Translate(locale)("error.username.invalid.message")
		reason := ctxkey.Localization.Get(c).Translate(locale)("error.username.email_address.reason")
		recovery := ctxkey.Localization.Get(c).Translate(locale)("error.username.email_address.recovery")

		response.InvalidParameterValue(c, parameterName, message, reason, recovery)
		return false
	}

	accountConfig := ctxkey.Config.Get(c).Account
	usernameLength := utf8.RuneCountInString(username)

	// Username must contain at least X characters.
	if usernameLength < authentication.MinimumCharactersForUsername {
		message := ctxkey.Localization.Get(c).Translate(locale)("error.username.invalid.message")
		reason := ctxkey.Localization.Get(c).Translate(locale)("error.username.minimum_characters.reason", localization.H{"Count": authentication.MinimumCharactersForUsername})
		recovery := ctxkey.Localization.Get(c).Translate(locale)("error.username.minimum_characters.recovery", localization.H{"Count": authentication.MinimumCharactersForUsername})

		response.InvalidParameterValue(c, parameterName, message, reason, recovery)
		return false
	}

	// Username must contain at most X characters, if a maximum is set.
	if maximum := accountConfig.MaximumUsernameLength; maximum > 0 && usernameLength > maximum {
		message := ctxkey.Localization.Get(c).Translate(locale)("error.username.invalid.message")
		reason := ctxkey.Localization.Get(c).Translate(locale)("error.username.maximum_characters.reason", localization.H{"Count": maximum})
		recovery := ctxkey.Localization.Get(c).Translate(locale)("error.username.maximum_characters.recovery", localization.H{"Count": maximum})

		response.InvalidParameterValue(c, parameterName, message, reason, recovery)
		return false
	}

	// Username must not contain invalid characters.
	if strings.ContainsAny(username, authentication.InvalidCharactersSetForUsername) {
		message := ctxkey.Localization.Get(c).Translate(locale)("error.username.invalid.message")
		reason := ctxkey.Localization.Get(c).Translate(locale)("error.username.invalid_characters.reason")
		recovery := ctxkey.Localization.Get(c).Translate(locale)("error.username.invalid_characters.recovery", localization.H{"Set": authentication.InvalidCharactersSetForUsername})

		response.InvalidParameterValue(c, parameterName, message, reason, recovery)
		return false
	}

	// Username must not have the reserved form, if one is set.
	if accountConfig.IsUsernameReserved(username) {
		message := ctxkey.Localization.Get(c).Translate(locale)("error.username.invalid.message")
		reason := ctxkey.Localization.Get(c).Translate(locale)("error.username.reserved.reason")
		recovery := ctxkey.Localization.Get(c).Translate(locale)("error.username.reserved.recovery")

		response.InvalidParameterValue(c, parameterName, message, reason, recovery)
		return false
	}

	return true
}

// emailAddressExpression matches a name, "@" and a domain with a dot: "@bob" and "bob@home" are not email addresses. Only
// a name between double quotes may hold spaces and "@".
var emailAddressExpression = regexp.MustCompile(`^(?:".+"|[^\s@]+)@[^\s@]+\.[^\s@]+$`)

// isEmailAddress reports whether the username is an email address, its full-width characters read as the usual ones.
func isEmailAddress(username string) bool {
	return emailAddressExpression.MatchString(norm.NFKC.String(username))
}

func doesUsernameContainForbiddenStrings(c *gin.Context, username string) bool {
	loweredUsername := strings.ToLower(username)
	for _, invalidString := range ctxkey.Config.Get(c).Account.InvalidStringsForUsername {
		if strings.Contains(loweredUsername, strings.ToLower(invalidString)) {
			return true
		}
	}
	return false
}

func isUsernamePatternAccepted(username string) bool {
	usernameLength := len(username) // in bytes, unlike the rules of the format: the spam patterns were tuned on it.
	if usernameLength < 8 {
		return true
	}

	// sequence of 4 or more consonants
	rejectedRe := regexp.MustCompile(`[bcdfghjklmnpqrstvwxzBCDFGHJKLMNPQRSTVWXYZ]{4,}`)
	if rejectedRe.MatchString(username) {
		return false
	}

	// sequencee of uppeer and lower case characters with not enough vowels
	rejectedRe = regexp.MustCompile(`^([a-z]+[A-Z]+|[A-Z]+[a-z]+){1,}([a-z]*|[A-Z]*)?$`)
	if rejectedRe.MatchString(username) {
		acceptedRe1 := regexp.MustCompile(`^([A-Z][a-z]+){1,2}([a-z]*|[A-Z]*)?$`)
		acceptedRe2 := regexp.MustCompile(`^[a-z]+([A-Z][a-z]+)*$`)
		if acceptedRe1.MatchString(username) || acceptedRe2.MatchString(username) {
			loweredUsername := strings.ToLower(username)
			vowels := len(regexp.MustCompile(`[aeiouy]`).FindAllString(loweredUsername, -1))
			return vowels > usernameLength/6
		}
		return false
	}

	return true
}

/*
package main

import (
	"fmt"
	"regexp"
	"strings"
)

func main() {
	accepted := []string{
		"AvianAnalyst",
		"MartinEdush",
		"JacquesVettE",
		"lllolllo",
		"Sasakura",
		"byakkun",
		"theoLord",
		"ScottLat",
		"JesterJunk",
		"cloudcolors",
		"Adelicya",
		"Cyril",
		"FredLand",
		"Kikine",
		"keitaro",
	}

	rejected := []string{
		"tytHRBCWGz",
		"CbIVUrts",
		"bTrAPIQFaIyQv",
		"aceXlhyYuhB",
		"zhZmjyKf",
		"rNophjAAYb",
		"SArFyugvbqr",
		"XnTfybBSz",
		"jIvomLJgupPz",
		"XbJGmVzrThVXHb",
		"siJpvkKLglGS",
		"jcmEFaOJEhe",
		"YHXhzwBi",
		"PtZKbPNxNemWG",
		"wCOdjEca",
		"PBlLTMRdUbyB",
		"uCQsKZmariK",
		"YHXhzwBi",
		"CzNifldgDoAVfr",
		"yoWhCoGRrvN",
		"yvJtLwhuCbjTCF",
		"VfPtBKFGDbsnn",
		"VtRrVKSRJAqzBW",
		"iOTQAbUvI",
		"OMelGMbXbIVG",
		"gBwdmOQsKMt",
		"nTdJaEfM",
		"VTBVrxtWkNyN",
		"oVBcmYYhDu",
		"XwJwFJEghxaIqG",
		"XYgIhkUrEK",
		"jDiZxjGJotF",
		"qgEycFijJWyhr",
		"wgDMraTOiDhr",
		"iijoyUJaUYe",
		"zTIPaOuazVAWAq",
		"AWJLtbLPixl",
		"eCUeyEtIe",
		"qnRlmccBb",
		"GaLyQvHhIrYbnKk",
		"FhWbPCRwNYC",
	}

	fmt.Println("Accepted strings (validation):")
	for _, str := range accepted {
		if IsAccepted(str) {
			fmt.Println(str, "=> Accepted")
		} else {
			fmt.Println(str, "=> Rejected (should be accepted)")
		}
	}

	fmt.Println("\nRejected strings (validation):")
	for _, str := range rejected {
		if !IsAccepted(str) {
			fmt.Println(str, "=> Rejected")
		} else {
			fmt.Println(str, "=> Accepted (should be rejected)")
		}
	}
}
*/
