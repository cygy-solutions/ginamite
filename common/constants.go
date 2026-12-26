// Package common defines the constants shared by the whole application.
package common

const (
	// FacebookPrefix is the prefix of the URL of a Facebook account.
	FacebookPrefix = "https://www.facebook.com/"

	// TwitterPrefix is the prefix of the URL of a Twitter account.
	TwitterPrefix = "https://twitter.com/"

	// InstagramPrefix is the prefix of the URL of an Instagram account.
	InstagramPrefix = "https://www.instagram.com/"

	// NameMaxLength is the maximum length of the first name and of the last name of an account, in characters.
	NameMaxLength = 100

	// SocialNetworkMaxLength is the maximum length of the URL of the account of a social network, in characters.
	SocialNetworkMaxLength = 255

	// EmailAddressMaxLength is the maximum length of an email address, in characters.
	EmailAddressMaxLength = 254

	// ContactSubjectMaxLength is the maximum length of the subject of a contact, in characters.
	ContactSubjectMaxLength = 150

	// ContactTextMaxLength is the maximum length of the text of a contact, in characters.
	ContactTextMaxLength = 1000
)
