package api

import (
	"errors"

	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/route/mail"

	"github.com/gin-gonic/gin"
)

// addUndeliverableMail adds the endpoint of the mail check to the group if the setting undeliverable_mail.secret is
// set, whatever the features: else the endpoint does not exist. It returns an error if the storage is undefined. The
// requests are limited before the secret is checked, so that it can not be guessed.
func (s *Server) addUndeliverableMail(group *gin.RouterGroup) error {
	secret := s.Config.UndeliverableMail.Secret
	if secret == "" {
		return nil
	}
	if s.Mail == nil {
		return errors.New("the setting 'undeliverable_mail.secret' needs a storage which is undefined: Mail")
	}

	handlers := []gin.HandlerFunc{mail.MustHaveSecret(secret), mail.MarkUndeliverable}
	if limit := request.RateLimitFromConfiguration("undeliverable_mail", s.Config.APIRateLimiter.Limits.UndeliverableMail, s.Hooks.NewRateLimiter); limit != nil {
		handlers = append([]gin.HandlerFunc{limit}, handlers...)
	}
	group.POST(mail.UndeliverablePath, handlers...)

	return nil
}
