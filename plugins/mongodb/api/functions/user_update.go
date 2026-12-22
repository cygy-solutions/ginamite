package functions

import (
	"context"

	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
)

// UpdateUserPassword updates the password of a user.
func (a *Accounts) UpdateUserPassword(ctx context.Context, userID, password string, isPasswordEncrypted bool) error {
	mongoSession := a.database()
	user, err := model.UserWithID(userID)
	if err != nil {
		return err
	}

	return user.UpdatePassword(ctx, password, isPasswordEncrypted, mongoSession)
}

// UpdateUserEmailAddress replaces the email address of a user by a new one, which is valid, if it is still the former
// one, see model.User.UpdateEmailAddress.
func (a *Accounts) UpdateUserEmailAddress(ctx context.Context, userID, formerEmailAddress, emailAddress string) error {
	mongoSession := a.database()
	user, err := model.UserWithID(userID)
	if err != nil {
		return err
	}

	return user.UpdateEmailAddress(ctx, formerEmailAddress, emailAddress, mongoSession)
}

// UserEmailAddressIsVerified marks the email address of the user as verified if it is still the one given, see
// model.User.SetEmailAddressValid.
func (a *Accounts) UserEmailAddressIsVerified(ctx context.Context, userID, emailAddress string) error {
	mongoSession := a.database()
	user, err := model.UserWithID(userID)
	if err != nil {
		return err
	}

	return user.SetEmailAddressValid(ctx, emailAddress, mongoSession)
}

// UpdateUserSocialNetworks updates the social network links of a user.
func (a *Accounts) UpdateUserSocialNetworks(ctx context.Context, userID, facebook, twitter, instagram string) error {
	mongoSession := a.database()
	user, err := model.UserWithID(userID)
	if err != nil {
		return err
	}

	return user.UpdateSocialNetworks(ctx, facebook, twitter, instagram, mongoSession)
}
