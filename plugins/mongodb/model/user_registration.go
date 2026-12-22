package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/common/timezone"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/document"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"

	"github.com/gosimple/slug"
)

// RegistrationTimezone returns the timezone of a new user: the first timezone of the country of the locale, such as
// "fr-FR", or the default timezone if there is none. The timezones, if nil, are not used. It returns an empty string if
// the locale has no country.
func RegistrationTimezone(locale string, timezones *timezone.Configuration, defaultTimezone string) string {
	parts := strings.SplitN(locale, "-", 2)
	if len(parts) < 2 {
		return ""
	}

	if timezones != nil {
		if countryTimezones := timezones.GetTimezones(parts[1]); len(countryTimezones) > 0 {
			return countryTimezones[0]
		}
	}

	return defaultTimezone
}

// RegistrationDefaults are the values given to a new user.
type RegistrationDefaults struct {
	Timezone      string   // See RegistrationTimezone.
	Notifications []string // The notifications the user is subscribed to.
	Abilities     []string // The abilities of the user.
}

// RegisterByEmailAddress registers a new user with an email address, with the defaults.
func (user *User) RegisterByEmailAddress(ctx context.Context, username, encryptedPassword, emailAddress, locale, termsVersion, registrationCode, privateKey, source, ip string, device authentication.Device, defaults RegistrationDefaults, db store.Database) error {
	user.initializeFromRegistration(username, emailAddress, termsVersion, locale, registrationCode, privateKey, authentication.MethodPassword, source, ip, defaults, device)
	user.IdentificationMethods.Password = encryptedPassword

	_, err := user.Save(ctx, db)
	return err
}

// ValidateRegistrationByEmailAddress validates the registration by the code sent to the email address, if it is still the
// one of the user. It returns errors.ErrNotFound, and changes nothing, if it is not.
// A wrong code is counted as an attempt; the registration is cleared when it is the maxAttempts-th one.
func (user *User) ValidateRegistrationByEmailAddress(ctx context.Context, emailAddress, code string, maxAttempts uint, db store.Database) error {
	// Wrong verification code.
	if user.RegistrationInfos.Code != code {
		if user.RegistrationInfos.CodeAttempts+1 < maxAttempts {
			if err := user.Update(ctx, bson.M{"$inc": bson.M{"registrationInfos.codeAttempts": 1}}, db); err != nil {
				log.Error("unable to update", "error", err)
			}
		} else {
			if err := user.Update(ctx, bson.M{"$unset": clearedRegistrationInfos()}, db); err != nil {
				log.Error("unable to update", "error", err)
			}
		}

		return errors.New("registration code is different")
	}

	// Verification code is OK: enable the account.
	matched, err := document.UpdateDocumentsBySelector(ctx, UserCollection, user.registrationFilter(emailAddress, code),
		bson.M{"$set": bson.M{"privateInfos.isEmailValid": true, "verified": true}, "$unset": clearedRegistrationInfos()}, db)
	if err == nil && matched == 0 {
		return commonErrors.ErrNotFound
	}

	return err
}

// registrationFilter returns the filter of the user while the registration code is the one sent to the email address and
// this address is the one of the account.
func (user *User) registrationFilter(emailAddress, code string) bson.M {
	return bson.M{"_id": user.ID, "privateInfos.email": emailAddress, "registrationInfos.email": emailAddress, "registrationInfos.code": code}
}

// clearedRegistrationInfos returns the fields of the registration to unset once the account is confirmed, or after too
// many wrong codes.
func clearedRegistrationInfos() bson.M {
	return bson.M{"registrationInfos.source": "", "registrationInfos.device": "", "registrationInfos.method": "", "registrationInfos.email": "", "registrationInfos.code": "", "registrationInfos.codeAttempts": ""}
}

// Confirm confirms the account, like the validation of the registration does, but it leaves the email address as it is
// (valid or not): it opens no session, and the account logs in with its own password. It is meant for the users
// managers, to confirm the account of a player whose email address does not receive the confirmation email.
func (user *User) Confirm(ctx context.Context, db store.Database) error {
	return user.Update(ctx, bson.M{"$set": bson.M{"verified": true}, "$unset": clearedRegistrationInfos()}, db)
}

// ConfirmByThirdParty confirms the account and its email address by a login with the third party of the method, which
// becomes its only login: the password, the third parties linked, the auth tokens and the pending processes are removed
// first, then one write links the third party and confirms the account, so that a failure leaves it not confirmed. An
// account confirmed in the meantime by another request keeps them: the third party is only linked to it. The user must
// be loaded. It returns the expiration date of each auth token deleted, by token ID, even with an error.
func (user *User) ConfirmByThirdParty(ctx context.Context, method string, tokenInfos validator.TokenInfos, db store.Database) (map[string]time.Time, error) {
	infos := UserOAuthInfos{}
	infos.FromSocialNetworkOAuthInfos(tokenInfos)

	matched, err := document.UpdateDocumentsBySelector(ctx, UserCollection, bson.M{"_id": user.ID, "$nor": []bson.M{confirmedFilter()}}, bson.M{
		"$set":   bson.M{"identificationMethods.password": ""},
		"$unset": bson.M{"identificationMethods.facebook": "", "identificationMethods.google": "", "identificationMethods.twitter": ""},
	}, db)
	if err != nil {
		return nil, err
	}
	if matched == 0 {
		return nil, user.linkThirdParty(ctx, method, infos, db)
	}

	// The tokens are listed before the confirmation is read: the ones of a login which confirmed the account in the
	// meantime are not in a list to delete.
	authTokens, err := GetAuthTokens(ctx, user.GetID(), db)
	if err != nil {
		return nil, fmt.Errorf("unable to get the auth tokens of the user: %w", err)
	}
	confirmed, err := user.isConfirmedByThirdParty(ctx, db)
	if err != nil {
		return nil, err
	}
	if confirmed {
		return nil, user.linkThirdParty(ctx, method, infos, db)
	}

	// The auth tokens are deleted first, then the processes started with them.
	revokedTokens, err := deleteAuthTokens(ctx, authTokens, db)
	if err != nil {
		return revokedTokens, err
	}
	if err := DeletePendingProcessesByUserID(ctx, user.GetID(), db); err != nil {
		return revokedTokens, err
	}

	fields := user.thirdPartyFields(method, infos)
	fields["privateInfos.isEmailValid"] = true
	fields["verified"] = true

	return revokedTokens, user.Update(ctx, bson.M{"$set": fields, "$unset": clearedRegistrationInfos()}, db)
}

// isConfirmedByThirdParty reports whether the account stored is confirmed and has a third party linked. Called once the
// third parties are cleared by ConfirmByThirdParty, it tells that another login confirmed the account since.
func (user *User) isConfirmedByThirdParty(ctx context.Context, db store.Database) (bool, error) {
	linked := bson.M{"$gt": ""}
	count, err := document.CountBySelector(ctx, UserCollection, bson.M{"_id": user.ID, "$and": []bson.M{
		confirmedFilter(),
		{"$or": []bson.M{{"identificationMethods.facebook.userId": linked}, {"identificationMethods.google.userId": linked}}},
	}}, db)

	return count > 0, err
}

// RenewRegistrationCode replaces the registration code, which stops the codes sent before from working, and gives back
// the tries of the validation. The email address is the one the new code is sent to.
func (user *User) RenewRegistrationCode(ctx context.Context, emailAddress, code string, db store.Database) error {
	return user.Update(ctx, bson.M{"$set": bson.M{"registrationInfos.email": emailAddress, "registrationInfos.code": code, "registrationInfos.codeAttempts": 0}}, db)
}

// CancelRegistrationByEmailAddress deletes the user by the code sent to the email address, if it is still the one of the
// user. It returns errors.ErrNotFound, and deletes nothing, if it is not.
func (user *User) CancelRegistrationByEmailAddress(ctx context.Context, emailAddress, code string, db store.Database) error {
	if user.RegistrationInfos.Code != code {
		return errors.New("registration code is different")
	}

	deleted, err := document.DeleteDocumentsBySelector(ctx, UserCollection, user.registrationFilter(emailAddress, code), db)
	if err == nil && deleted == 0 {
		return commonErrors.ErrNotFound
	}

	return err
}

// RegisterByThirdPartyToken registers a new user with a third-party identification token, with the defaults.
func (user *User) RegisterByThirdPartyToken(ctx context.Context, username string, tokenInfos validator.TokenInfos, tokenSource, locale, termsVersion, registrationCode, privateKey, source, ip string, device authentication.Device, defaults RegistrationDefaults, db store.Database) error {
	user.initializeFromRegistration(username, tokenInfos.Email, termsVersion, locale, registrationCode, privateKey, tokenSource, source, ip, defaults, device)

	userOAuthInfos := UserOAuthInfos{}
	userOAuthInfos.FromSocialNetworkOAuthInfos(tokenInfos)

	switch tokenSource {
	case authentication.MethodFacebook:
		user.IdentificationMethods.Facebook = userOAuthInfos
	case authentication.MethodGoogle:
		user.IdentificationMethods.Google = userOAuthInfos
	default:
		break
	}

	user.PrivateInfos.FirstName = tokenInfos.FirstName
	user.PrivateInfos.LastName = tokenInfos.LastName
	user.PrivateInfos.IsEmailValid = true
	user.Verified = true

	_, err := user.Save(ctx, db)
	return err
}

func (user *User) saveThirdPartyInfos(ctx context.Context, source, token, userID, firstName, lastName, email string, createdAt, expiresAt time.Time, db store.Database) error {
	infos := UserOAuthInfos{
		UserID:    userID,
		Token:     token,
		FirstName: firstName,
		LastName:  lastName,
		Email:     email,
		CreatedAt: createdAt,
		ExpiresAt: expiresAt,
	}

	return user.linkThirdParty(ctx, source, infos, db)
}

// linkThirdParty links the third party to the account, which keeps its other logins.
func (user *User) linkThirdParty(ctx context.Context, source string, infos UserOAuthInfos, db store.Database) error {
	updatedFields := user.thirdPartyFields(source, infos)

	// If the email address is validated by a third party, valid it here too.
	if !user.PrivateInfos.IsEmailValid && (len(infos.Email) > 0) && strings.EqualFold(infos.Email, user.PrivateInfos.Email) {
		updatedFields["privateInfos.isEmailValid"] = true
	}

	return user.Update(ctx, bson.M{"$set": updatedFields}, db)
}

// thirdPartyFields returns the fields to set to link the third party to the account.
func (user *User) thirdPartyFields(source string, infos UserOAuthInfos) bson.M {
	fields := bson.M{fmt.Sprintf("identificationMethods.%s", source): infos}

	// Update the first name and the last name if there are provided.
	if (len(user.PrivateInfos.FirstName) == 0 || len(user.PrivateInfos.LastName) == 0) && (len(infos.FirstName) > 0 && len(infos.LastName) > 0) {
		fields["privateInfos.firstName"] = infos.FirstName
		fields["privateInfos.lastName"] = infos.LastName
	}

	return fields
}

func (user *User) initializeFromRegistration(username, emailAddress, termsVersion, locale, registrationCode, privateKey, method, source, ip string, defaults RegistrationDefaults, device authentication.Device) {
	user.Settings.Timezone = defaults.Timezone

	userDevice := Device{}
	userDevice.FromDevice(device)

	user.Username = username
	user.Slug = slug.Make(username)
	user.Abilities = slices.Clone(defaults.Abilities)
	user.Notifications = defaults.Notifications
	user.PrivateInfos.Email = emailAddress
	user.PrivateInfos.IsEmailValid = false
	user.RegistrationInfos.Date = time.Now()
	user.RegistrationInfos.Email = emailAddress
	user.RegistrationInfos.Code = registrationCode
	user.RegistrationInfos.Source = source
	user.RegistrationInfos.Device = userDevice
	user.RegistrationInfos.Method = method
	user.RegistrationInfos.IPAddress = ip
	user.Settings.Locale = locale
	user.Verified = false
	user.VersionOfTermsAccepted = termsVersion
	user.PrivateKey = privateKey
}
