package account

import (
	"errors"
	"strings"
	"time"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common/authentication"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	authError "github.com/cygy-solutions/ginamite/common/errors/auth"
	res "github.com/cygy-solutions/ginamite/common/response"

	"github.com/gin-gonic/gin"
)

func loginWithThirdParty(c *gin.Context, v validator.TokenValidator) {
	var jsonBody struct {
		Token  string                `json:"token"`
		Source string                `json:"source"`
		Device authentication.Device `json:"device"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	authenticationMethod := v.SourceName()
	isFacebookMethod := (authenticationMethod == authentication.MethodFacebook)
	isGoogleMethod := (authenticationMethod == authentication.MethodGoogle)

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	errorMessageKey := "error.login.unable.message"

	// Token is mandatory.
	token := jsonBody.Token
	if len(token) == 0 {
		response.NotFoundParameterValue(c, "token",
			t(errorMessageKey),
			t("error.login.third_party_service_token.not_found.reason"),
			t("error.login.third_party_service_token.not_found.recovery"),
		)
		return
	}

	// Source is mandatory.
	source := jsonBody.Source
	if len(source) == 0 {
		response.NotFoundParameterValue(c, "source",
			t(errorMessageKey),
			t("error.login.source.not_found.reason"),
			t("error.login.source.not_found.recovery"),
		)
		return
	}

	// Device is mandatory.
	device := jsonBody.Device
	if len(device.Type) == 0 || len(device.Name) == 0 {
		response.NotFoundParameterValue(c, "device",
			t(errorMessageKey),
			t("error.login.device.not_found.reason"),
			t("error.login.device.not_found.recovery"),
		)
		return
	}

	// Verify the token received
	tokenInfos, ok := v.VerifyTokenAndExtractInfos(token)
	if !ok {
		canNotLoginError(c, nil)
		return
	}
	tokenInfos.Email = strings.TrimSpace(tokenInfos.Email)

	// Get the user document, first by the userID, then by the email address.
	var user authentication.User
	var err error
	if isFacebookMethod {
		if StorageOf(c).Accounts == nil {
			err := errNoAccounts
			canNotLoginError(c, err)
			return
		}
		user, err = StorageOf(c).Accounts.GetUserDetailsByFacebookUserID(c, tokenInfos.UserID)
	} else if isGoogleMethod {
		if StorageOf(c).Accounts == nil {
			err := errNoAccounts
			canNotLoginError(c, err)
			return
		}
		user, err = StorageOf(c).Accounts.GetUserDetailsByGoogleUserID(c, tokenInfos.UserID)
	}
	if err != nil && !commonErrors.IsNotFound(err) {
		canNotLoginError(c, err)
		return
	}

	if !user.IsSaved() && tokenInfos.Email != "" {
		if StorageOf(c).Accounts == nil {
			err := errNoAccounts
			canNotLoginError(c, err)
			return
		}

		if user, err = StorageOf(c).Accounts.GetUserDetailsByIdentifier(c, tokenInfos.Email); err != nil && !commonErrors.IsNotFound(err) {
			canNotLoginError(c, err)
			return
		}

		// The lookup may ignore more than the case, such as the accents: only the same address designates the account.
		if !isSameEmailAddress(tokenInfos.Email, user.EmailAddress) {
			user = authentication.User{}
		}
	}

	if !user.IsSaved() {
		// Tell the user that no account was found, the user must create one.
		response.NotFound(c)
		return
	}

	// An account not confirmed is confirmed by a Google account with the same email address, which Google attests
	// (the validator refuses the addresses Google did not verify). Facebook does it only when the accounts need no
	// confirmation.
	confirmAccount := !user.Confirmed && (isGoogleMethod || !mustBeConfirmed(c)) && isSameEmailAddress(tokenInfos.Email, user.EmailAddress)
	if mustBeConfirmed(c) && !user.Confirmed && !confirmAccount {
		response.ForbiddenWithEmailAddressNotConfirmed(c, locale)
		return
	}

	// Save the token.
	if confirmAccount {
		// The provider becomes the only login of the account it confirms.
		var revokedTokens map[string]time.Time
		revokedTokens, err = StorageOf(c).Accounts.ConfirmUserByThirdParty(c, user.ID, authenticationMethod, tokenInfos)
		if len(revokedTokens) > 0 {
			ctxkey.Queue.Get(c).InvalidAuthTokens(revokedTokens)
		}
	} else if isFacebookMethod {
		if StorageOf(c).Accounts == nil {
			err := errNoAccounts
			canNotLoginError(c, err)
			return
		}
		err = StorageOf(c).Accounts.SaveFacebookUserTokenDetailsToUser(c, user.ID, tokenInfos)
	} else if isGoogleMethod {
		if StorageOf(c).Accounts == nil {
			err := errNoAccounts
			canNotLoginError(c, err)
			return
		}
		err = StorageOf(c).Accounts.SaveGoogleUserTokenDetailsToUser(c, user.ID, tokenInfos)
	}
	if err != nil {
		canNotLoginError(c, err)
		return
	}

	IPAddress := c.ClientIP()
	// The errors are already reported to the client.
	if _, err := createAuthenticationToken(c, user, IPAddress, source, device, authenticationMethod, true, false, nil); err != nil {
		return
	}
}

// isSameEmailAddress reports whether the two email addresses are the same, the case and the spaces around them apart. An
// empty address is the same as none.
func isSameEmailAddress(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)

	return a != "" && strings.EqualFold(a, b)
}

// mustBeConfirmed reports whether the accounts must be confirmed to log in, see the setting
// account.email_address_must_be_confirmed.
func mustBeConfirmed(c *gin.Context) bool {
	return ctxkey.Config.Get(c).Account.EmailAddressMustBeConfirmed
}

func canNotLoginError(c *gin.Context, err error) {
	if err != nil {
		c.Error(err)
	}
	if errors.Is(err, authentication.ErrBusy) {
		response.ServiceUnavailable(c)
		return
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	response.BadRequestWithError(c, res.Error{
		Domain:   authError.Domain,
		Code:     authError.CanNotLogin,
		Message:  t("error.login.unable.message"),
		Reason:   t("error.login.unable.reason"),
		Recovery: t("error.login.unable.recovery"),
	})
}
