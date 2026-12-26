package account

import (
	"strings"
	"unicode/utf8"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	ctxUser "github.com/cygy-solutions/ginamite/api/context/user"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/common"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/common/texts"

	"github.com/gin-gonic/gin"
)

// UpdateSocialNetworks updates the social network profiles of the user.
func UpdateSocialNetworks(c *gin.Context) {
	if StorageOf(c).Accounts == nil {
		c.Error(errNoAccounts)
		response.InternalServerError(c)
		return
	}

	var jsonBody struct {
		Facebook  string `json:"facebook"`
		Twitter   string `json:"twitter"`
		Instagram string `json:"instagram"`
	}
	if !request.DecodeBody(c, &jsonBody) {
		return
	}

	errorMessageKey := "error.account.social.update.message"

	facebook, twitter, instagram := texts.Clean(jsonBody.Facebook), texts.Clean(jsonBody.Twitter), texts.Clean(jsonBody.Instagram)
	if !CheckSocialNetworkParameter(c, "facebook", facebook, common.FacebookPrefix, errorMessageKey, "error.account.social.facebook.prefix") ||
		!CheckSocialNetworkParameter(c, "twitter", twitter, common.TwitterPrefix, errorMessageKey, "error.account.social.twitter.prefix") ||
		!CheckSocialNetworkParameter(c, "instagram", instagram, common.InstagramPrefix, errorMessageKey, "error.account.social.instagram.prefix") {
		return
	}

	userID := ctxUser.GetID(c)
	if err := StorageOf(c).Accounts.UpdateUserSocialNetworks(c, userID, facebook, twitter, instagram); err != nil {
		response.InternalServerError(c)
		return
	}

	ctxkey.Queue.Get(c).UpdateUserSocialNetworks(queue.TaskUpdateUserSocialNetworks{
		UserID: userID,
	})

	response.OkWithStatus(c, ctxkey.Localization.Get(c).Translate(ctxLocale.Get(c))("status.account.social.updated"))
}

// CheckSocialNetworkParameter checks the URL of the account of a social network, already cleaned with texts.Clean: an
// empty one is accepted, another one has the prefix of the social network, something visible after it, and at most
// common.SocialNetworkMaxLength characters. Otherwise it answers the error and returns false. The translations of the
// error of the prefix are prefixKey followed by ".reason" and ".recovery".
func CheckSocialNetworkParameter(c *gin.Context, parameterName, url, prefix, messageKey, prefixKey string) bool {
	if url == "" {
		return true
	}

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	account, found := strings.CutPrefix(url, prefix)
	if !found {
		response.InvalidParameterValue(c, parameterName,
			t(messageKey),
			t(prefixKey+".reason"),
			t(prefixKey+".recovery", localization.H{"Prefix": prefix}),
		)
		return false
	}

	if texts.Clean(account) == "" {
		response.InvalidParameterValue(c, parameterName,
			t(messageKey),
			t("error.request.parameter.url.only_prefix.reason", localization.H{"Prefix": prefix}),
			t("error.request.parameter.url.only_prefix.recovery", localization.H{"Prefix": prefix}),
		)
		return false
	}

	if utf8.RuneCountInString(url) > common.SocialNetworkMaxLength {
		response.TooLongParameterValue(c, locale, parameterName, messageKey, common.SocialNetworkMaxLength)
		return false
	}

	return true
}
