package functions

import (
	"context"
	"errors"
	"time"

	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
)

// RegisterByEmailAddress saves the registration details of a user.
func (a *Accounts) RegisterByEmailAddress(ctx context.Context, username, encryptedPassword, emailAddress, locale, termsVersion, registrationCode, privateKey, source, ip string, device authentication.Device) error {
	mongoSession := a.database()
	user := model.NewUser()
	return user.RegisterByEmailAddress(ctx, username, encryptedPassword, emailAddress, locale, termsVersion, registrationCode, privateKey, source, ip, device, a.registrationDefaults(locale), mongoSession)
}

// RegisterByThirdPartyToken saves the registration details of a user.
func (a *Accounts) RegisterByThirdPartyToken(ctx context.Context, username string, tokenInfos validator.TokenInfos, tokenSource, locale, termsVersion, registrationCode, privateKey, source, ip string, device authentication.Device) error {
	mongoSession := a.database()
	user := model.NewUser()
	return user.RegisterByThirdPartyToken(ctx, username, tokenInfos, tokenSource, locale, termsVersion, registrationCode, privateKey, source, ip, device, a.registrationDefaults(locale), mongoSession)
}

// ValidateUserRegistration validates the registration of a user, by the link sent to the email address, if it is still
// the one of the user.
func (a *Accounts) ValidateUserRegistration(ctx context.Context, userID, emailAddress, registrationKey string) error {
	// Check the userID.
	if _, err := bson.ObjectIDFromHex(userID); err != nil {
		return err
	}

	mongoSession := a.database()

	user, err := a.unverifiedUser(ctx, userID)
	if err != nil {
		return err
	}

	return user.ValidateRegistrationByEmailAddress(ctx, emailAddress, registrationKey, a.settings().UserMaxValidateRegistrationAttemps, mongoSession)
}

// CancelUserRegistration cancels the registration of a user, by the link sent to the email address, if it is still the
// one of the user.
func (a *Accounts) CancelUserRegistration(ctx context.Context, userID, emailAddress, registrationKey string) error {
	// Check the userID.
	if _, err := bson.ObjectIDFromHex(userID); err != nil {
		return err
	}

	mongoSession := a.database()

	user, err := a.unverifiedUser(ctx, userID)
	if err != nil {
		return err
	}

	if err := user.CancelRegistrationByEmailAddress(ctx, emailAddress, registrationKey, mongoSession); err != nil {
		return err
	}

	a.deleteUser(userID)

	return nil
}

// RenewRegistrationCode replaces the registration code of a user not confirmed, so that the code sent before stops
// working, and gives back its tries. The email address is the one the new code is sent to.
func (a *Accounts) RenewRegistrationCode(ctx context.Context, userID, emailAddress, registrationCode string) error {
	user, err := a.unverifiedUser(ctx, userID)
	if err != nil {
		return err
	}

	return user.RenewRegistrationCode(ctx, emailAddress, registrationCode, a.database())
}

// ConfirmUserByThirdParty confirms the account of a user by a login with the third party of the method, which becomes
// its only login, see model.User.ConfirmByThirdParty.
func (a *Accounts) ConfirmUserByThirdParty(ctx context.Context, userID, method string, tokenInfos validator.TokenInfos) (map[string]time.Time, error) {
	user := &model.User{}
	if err := user.GetByID(ctx, userID, a.database()); err != nil {
		return nil, err
	}

	return user.ConfirmByThirdParty(ctx, method, tokenInfos, a.database())
}

// IsUserConfirmed reports whether the account of a user is confirmed.
func (a *Accounts) IsUserConfirmed(ctx context.Context, userID string) (bool, error) {
	return model.IsUserConfirmed(ctx, userID, a.database())
}

// GetRegistrationDetails returns the details of the registration of a user.
func (a *Accounts) GetRegistrationDetails(ctx context.Context, userID string) (*authentication.Details, error) {
	// Check the userID.
	if _, err := bson.ObjectIDFromHex(userID); err != nil {
		return nil, err
	}

	mongoSession := a.database()

	// Do not validate or cancel if the account is enabled already.
	user := &model.User{}
	if err := user.GetByID(ctx, userID, mongoSession); err != nil {
		return nil, err
	}

	return &authentication.Details{
		Device:       *user.RegistrationInfos.Device.ToDevice(),
		Source:       user.RegistrationInfos.Source,
		Method:       user.RegistrationInfos.Method,
		EmailAddress: user.RegistrationInfos.Email,
	}, nil
}

// unverifiedUser loads the user, and returns an error if its account is already confirmed.
func (a *Accounts) unverifiedUser(ctx context.Context, userID string) (*model.User, error) {
	user := &model.User{}
	if err := user.GetByID(ctx, userID, a.database()); err != nil {
		return nil, err
	}

	if !user.IsSaved() || user.IsConfirmed() {
		return nil, errors.New("user is already verified")
	}

	return user, nil
}
