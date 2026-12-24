package model

import (
	"context"
	"fmt"
	"strings"

	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/document"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
)

// updateKeepingConfirmed returns the update (an aggregation pipeline of one stage) setting the fields, and copying the
// confirmation of the account into "verified" in the same write: an account created before "verified" is confirmed by
// its valid email address (see User.IsConfirmed), which a change of the address clears, so it would be locked out. The
// stage reads the document as it was, so "verified" comes from the address as it was; the values are literals, whatever
// they start with.
func updateKeepingConfirmed(fields bson.M) []bson.M {
	stage := bson.M{"verified": bson.M{"$or": []any{"$verified", "$privateInfos.isEmailValid"}}}
	for field, value := range fields {
		stage[field] = bson.M{"$literal": value}
	}

	return []bson.M{{"$set": stage}}
}

// UpdateAllInformations updates the infos of an account, and keeps it confirmed, see updateKeepingConfirmed.
func (user *User) UpdateAllInformations(ctx context.Context, firstName, lastName, emailAddress string, validEmailAddress bool, db store.Database) error {
	return user.Update(ctx, updateKeepingConfirmed(bson.M{"privateInfos.firstName": firstName, "privateInfos.lastName": lastName, "privateInfos.email": emailAddress, "privateInfos.isEmailValid": validEmailAddress}), db)
}

// UpdateInfos updates the infos of an account.
func (user *User) UpdateInfos(ctx context.Context, firstName, lastName string, db store.Database) error {
	return user.Update(ctx, bson.M{"$set": bson.M{"privateInfos.firstName": firstName, "privateInfos.lastName": lastName}}, db)
}

// UpdateSettings updates the settings of an account.
func (user *User) UpdateSettings(ctx context.Context, locale, timezone string, db store.Database) error {
	return user.Update(ctx, bson.M{"$set": bson.M{"settings.locale": strings.ToLower(locale), "settings.timezone": timezone}}, db)
}

// UpdatePassword updates the password of a user.
func (user *User) UpdatePassword(ctx context.Context, newPassword string, alreadyEncrypted bool, db store.Database) error {
	var encryptedPassword string

	if !alreadyEncrypted {
		var err error
		encryptedPassword, err = authentication.EncryptPasswordContext(ctx, newPassword)
		if err != nil {
			return err
		}
	} else {
		encryptedPassword = newPassword
	}

	return user.Update(ctx, bson.M{"$set": bson.M{"identificationMethods.password": encryptedPassword}}, db)
}

// ReplaceEncryptedPassword replaces the encrypted password of a user by another one if it is still the former one. It
// returns errors.ErrNotFound, and changes nothing, if it is not.
func (user *User) ReplaceEncryptedPassword(ctx context.Context, former, encryptedPassword string, db store.Database) error {
	matched, err := document.UpdateDocumentsBySelector(ctx, UserCollection,
		bson.M{"_id": user.ID, "identificationMethods.password": former},
		bson.M{"$set": bson.M{"identificationMethods.password": encryptedPassword}}, db)
	if err == nil && matched == 0 {
		return errors.ErrNotFound
	}

	return err
}

// UpdateEmailAddress replaces the email address of a user by a new one, which is valid, if it is still the former one,
// and keeps the account confirmed, see updateKeepingConfirmed. The address of the registration link is removed: the
// account is confirmed. It returns errors.ErrNotFound, and changes nothing, if the address is not the former one.
func (user *User) UpdateEmailAddress(ctx context.Context, former, emailAddress string, db store.Database) error {
	matched, err := document.UpdateDocumentsBySelector(ctx, UserCollection,
		bson.M{"_id": user.ID, "privateInfos.email": former},
		append(updateKeepingConfirmed(bson.M{"privateInfos.email": emailAddress, "privateInfos.isEmailValid": true}),
			bson.M{"$unset": "registrationInfos.email"}), db)
	if err == nil && matched == 0 {
		return errors.ErrNotFound
	}

	return err
}

// SetEmailAddressValid marks the email address of the user as valid if it is still the one given, and removes the
// address of the registration link: the account is confirmed. It returns errors.ErrNotFound, and changes nothing, if it
// is not.
func (user *User) SetEmailAddressValid(ctx context.Context, emailAddress string, db store.Database) error {
	matched, err := document.UpdateDocumentsBySelector(ctx, UserCollection,
		bson.M{"_id": user.ID, "privateInfos.email": emailAddress},
		bson.M{"$set": bson.M{"privateInfos.isEmailValid": true}, "$unset": bson.M{"registrationInfos.email": ""}}, db)
	if err == nil && matched == 0 {
		return errors.ErrNotFound
	}

	return err
}

// UpdateImage updates the image of a user.
func (user *User) UpdateImage(ctx context.Context, db store.Database) error {
	return user.Update(ctx, bson.M{"$set": bson.M{
		"publicInfos.image.full.size1x.path":  user.PublicInfos.Image.Full.Size1x.Path,
		"publicInfos.image.full.size1x.url":   user.PublicInfos.Image.Full.Size1x.URL,
		"publicInfos.image.full.size2x.path":  user.PublicInfos.Image.Full.Size2x.Path,
		"publicInfos.image.full.size2x.url":   user.PublicInfos.Image.Full.Size2x.URL,
		"publicInfos.image.small.size1x.path": user.PublicInfos.Image.Small.Size1x.Path,
		"publicInfos.image.small.size1x.url":  user.PublicInfos.Image.Small.Size1x.URL,
		"publicInfos.image.small.size2x.path": user.PublicInfos.Image.Small.Size2x.Path,
		"publicInfos.image.small.size2x.url":  user.PublicInfos.Image.Small.Size2x.URL,
		"publicInfos.image.thumb.size1x.path": user.PublicInfos.Image.Thumb.Size1x.Path,
		"publicInfos.image.thumb.size1x.url":  user.PublicInfos.Image.Thumb.Size1x.URL,
		"publicInfos.image.thumb.size2x.path": user.PublicInfos.Image.Thumb.Size2x.Path,
		"publicInfos.image.thumb.size2x.url":  user.PublicInfos.Image.Thumb.Size2x.URL,
	}}, db)
}

// UpdatePublicProfile updates the public profile of a user.
func (user *User) UpdatePublicProfile(ctx context.Context, locale, description string, db store.Database) error {
	return user.Update(ctx, bson.M{"$set": bson.M{fmt.Sprintf("publicInfos.description.%s", strings.ToLower(locale)): description}}, db)
}

// UpdateSocialNetworks updates the social network profiles of a user.
func (user *User) UpdateSocialNetworks(ctx context.Context, facebook, twitter, instagram string, db store.Database) error {
	return user.Update(ctx, bson.M{"$set": bson.M{
		"publicInfos.facebook":  facebook,
		"publicInfos.twitter":   twitter,
		"publicInfos.instagram": instagram,
	}}, db)
}

// AcceptVersionOfTerms updates the version of the terms accepted.
func (user *User) AcceptVersionOfTerms(ctx context.Context, version string, db store.Database) error {
	return user.Update(ctx, bson.M{"$set": bson.M{"versionOfTermsAccepted": version}}, db)
}
