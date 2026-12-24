package account

import (
	"time"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	"github.com/gin-gonic/gin"
)

// EndSessions ends the sessions of the user, except the one of the auth token keptTokenID unless it is empty. The
// sessions deleted end in every instance, in this one before the function returns, even with the error of their deletion.
func EndSessions(c *gin.Context, userID, keptTokenID string) error {
	tokens := StorageOf(c).Tokens
	if tokens == nil {
		return errNoTokens
	}

	var deletedTokens map[string]time.Time
	var err error
	if keptTokenID == "" {
		deletedTokens, err = tokens.DeleteTokensByUserID(c, userID)
	} else {
		deletedTokens, err = tokens.DeleteOtherTokensByUserID(c, userID, keptTokenID)
	}
	if len(deletedTokens) > 0 {
		ctxkey.Queue.Get(c).InvalidAuthTokens(deletedTokens)
	}

	return err
}
