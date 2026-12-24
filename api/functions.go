// Package api wires the HTTP API server: routes, middlewares and the functions provided by the application.
package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/cygy-solutions/ginamite/api/route/contact"

	tokencache "github.com/cygy-solutions/ginamite/api/cache/authtoken"
	ctxAuthToken "github.com/cygy-solutions/ginamite/api/context/authtoken"
	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/request"
	"github.com/cygy-solutions/ginamite/api/route"
	"github.com/cygy-solutions/ginamite/api/route/account"
	"github.com/cygy-solutions/ginamite/api/route/audit"
	"github.com/cygy-solutions/ginamite/api/route/mail"
	"github.com/cygy-solutions/ginamite/api/route/terms"
	"github.com/cygy-solutions/ginamite/api/route/user"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/broker"
	"github.com/cygy-solutions/ginamite/common/config"
	"github.com/cygy-solutions/ginamite/common/ctxkey"
	commonErrors "github.com/cygy-solutions/ginamite/common/errors"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/common/notifications"
	"github.com/cygy-solutions/ginamite/common/queue"
	commonRequest "github.com/cygy-solutions/ginamite/common/request"
	"github.com/cygy-solutions/ginamite/common/template/html"
	"github.com/cygy-solutions/ginamite/common/timezone"
	"github.com/cygy-solutions/ginamite/common/weburl"
	"github.com/cygy-solutions/ginamite/internal/httpserver"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

// errUndecodableCache is the error of a message of the cache which can not be decoded, which no retry can fix.
var errUndecodableCache = broker.Permanent(errors.New("undecodable message"))

// CreateConsumers returns an array of kafka consumers.
func (s *Server) CreateConsumers() []broker.MessageConsumer {
	consumers := []broker.MessageConsumer{}

	// Handle the messages of the cache. Every instance of the API must receive every message, so each one has its own
	// group. A message which can not be decoded is dead-lettered.
	consumers = append(consumers, broker.MessageConsumer{
		Topic:      queue.TopicCache,
		Group:      broker.UniqueGroup(queue.TopicCache),
		Idempotent: true,
		Action: func(value []byte) error {
			msgType, payload, ok := queue.ParseMessageAndPayload(value, queue.TopicCache)
			if !ok {
				return errUndecodableCache
			}

			switch msgType {
			case queue.MessageCacheInvalidAuthToken:
				p := queue.CacheAuthToken{}
				if err := queue.UnmarshalPayload(payload, &p); err != nil {
					return broker.Permanent(err)
				}
				s.RevokedTokens.Add(p.Tokens)
			default:
				if s.Hooks.NewMessageFromQueueCache == nil || !s.Hooks.NewMessageFromQueueCache(msgType) {
					log.Warn("unknown kafka message",
						"topic", queue.TopicCache,
						"type", msgType,
					)
				}
			}

			return nil
		},
	})

	return consumers
}

// Run sets up the routes, then serves the API until ctx is done; the background tasks stop with ctx too. It returns an
// error if the set up fails or if the server stops for another reason.
func (s *Server) Run(ctx context.Context) error {
	s.warnWeakSecret()

	// Enable debug mode if needed.
	if s.Config.IsDebugModeEnabled() {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}

	// Create the server.
	// The body is limited before any middleware reads it.
	server := gin.New()
	server.Use(gin.Recovery(), commonRequest.LimitBodySize(s.Config.Server.MaxBodySize), s.requestLogger())

	if err := s.configureProxies(server); err != nil {
		return err
	}

	// Enable server settings
	if s.Config.Server.GZip.Enabled {
		server.Use(gzip.Gzip(s.Config.Server.GZip.Level))
	}

	// Set up some global functions.

	// Load the middlewares.
	if s.Requests != nil {
		server.Use(s.Requests.Middleware())
	}
	server.Use(ctxkey.Config.Inject(s.Config), s.injectQueue(), ctxkey.Localization.Inject(s.Localization), ctxkey.Timezones.Inject(s.Timezones), ctxkey.Notifications.Inject(s.Notifications), weburl.Inject(s.WebRoutes))
	server.Use(s.Middlewares...)
	server.Use(s.idValidator())
	server.Use(ctxAuthToken.InjectRevoked(s.RevokedTokens.IsRevoked))
	if s.Config.Account.EmailAddressMustBeConfirmed && s.Account.Accounts != nil {
		server.Use(ctxAuthToken.InjectConfirmation(s.confirmation()))
	}
	server.Use(ctxAuthToken.InjectHooks(authentication.Hooks{
		BuildTokenFromID:                s.Hooks.BuildTokenFromID,
		ExtraPropertiesForTokenWithID:   s.Hooks.ExtraPropertiesForTokenWithID,
		ExtendTokenExpirationDateFromID: s.Hooks.ExtendTokenExpirationDateFromID,
	}))
	server.Use(
		account.Inject(&s.Account),
		user.Inject(s.Users),
		contact.Inject(s.Contacts),
		terms.Inject(s.Terms),
		audit.Inject(s.Audit),
		mail.Inject(s.Mail),
	)
	server.Use(ctxLocale.Inject(s.Config.DefaultLocale, s.Config.SupportedLocales))

	// Load the HTML templates into the engine, for the custom routes of the application.
	if s.Config.TemplatesPath != "" {
		if _, err := html.LoadTemplatesWithDelimiters(s.Config.TemplatesPath+"/html", "[[", "]]", server); err != nil {
			return err
		}
	}

	// Set up the routes.
	router := route.NewRouter(
		server, s.Config.APIVersion, s.Config.IsProductionEnvironment(), s.Config.JWT.Secret, s.Config.Terms.Version,
		s.Hooks.MiddlewareIsValidAuthToken,
		s.Hooks.MiddlewareGetUserAndLocaleFromAuthToken,
		s.Hooks.MiddlewareGetUserAbilities,
	)
	needsJWT, err := s.selectRoutes(&router.DefaultRoutes, s.Config.APIFeatures)
	if err != nil {
		return fmt.Errorf("unable to load the routes of the API: %w", err)
	}
	if err := s.checkProviders(); err != nil {
		return err
	}
	if s.Config.JWT.Secret == "" {
		if needsJWT {
			return errors.New("the setting 'jwt.secret' is required by the features of the setting api_features")
		}

		router.DisableAuthentication()
	}
	if s.Hooks.RouterConfigureDefaultRoutes != nil {
		s.Hooks.RouterConfigureDefaultRoutes(&router.DefaultRoutes)
	}
	router.Notifications = s.Notifications
	// The middlewares are built here, not called: each request limits itself with its own context.
	if s.Hooks.NewRateLimiter == nil {
		s.Hooks.RateLimiterStore = "memory"
	}
	log.Info("rate limiter", "store", s.Hooks.RateLimiterStore)
	router.Limits = route.RateLimits{
		Authentication:       request.RateLimitFromConfiguration("authentication", s.Config.APIRateLimiter.Limits.Authentication, s.Hooks.NewRateLimiter),  //nolint:contextcheck // see above
		Registration:         request.RateLimitFromConfiguration("registration", s.Config.APIRateLimiter.Limits.Registration, s.Hooks.NewRateLimiter),      //nolint:contextcheck // see above
		ForgotPassword:       request.RateLimitFromConfiguration("forgot_password", s.Config.APIRateLimiter.Limits.ForgotPassword, s.Hooks.NewRateLimiter), //nolint:contextcheck // see above
		ForgotPasswordEmails: request.RateLimiterFromConfiguration("forgot_password_emails", s.Config.APIRateLimiter.Limits.ForgotPasswordEmails, s.Hooks.NewRateLimiter),
		Confirmation:         request.RateLimitFromConfiguration("confirmation", s.Config.APIRateLimiter.Limits.Confirmation, s.Hooks.NewRateLimiter), //nolint:contextcheck // see above
		Contact:              request.RateLimitFromConfiguration("contact", s.Config.APIRateLimiter.Limits.Contact, s.Hooks.NewRateLimiter),           //nolint:contextcheck // see above
	}
	router.LoadDefaultRoutes()
	if err := s.addUndeliverableMail(router.Group); err != nil { //nolint:contextcheck // see above
		return err
	}
	for _, customRoute := range s.customRoutes {
		customRoute(router.Group, router.Handlers, router.ProductionEnvironment, router.Rights)
	}

	// Start the built-in recurring tasks.
	s.RevokedTokens.StartDeletingExpired(ctx, time.Duration(s.Config.ExpiredAuthTokens.FlushCacheInterval))

	// Start the custom recurring tasks.
	if s.Hooks.RecurringTasks != nil {
		s.Hooks.RecurringTasks(ctx)
	}

	// Start the server.
	address := fmt.Sprintf(":%d", s.Config.Server.Port)
	if s.Config.Server.SSL.Enabled {
		err = httpserver.ListenAndServeTLS(ctx, address, s.Config.Server.SSL.CertPath, s.Config.Server.SSL.KeyPath, server)
	} else {
		err = httpserver.ListenAndServe(ctx, address, server)
	}
	if err != nil {
		return fmt.Errorf("the API stopped: %w", err)
	}

	return nil
}

// AddCustomRoutes adds some suctom routes.
func (s *Server) AddCustomRoutes(configuration route.ConfigureCustomRoutes) {
	s.customRoutes = append(s.customRoutes, configuration)
}

// NewServer returns a new struct 'Server'.
func NewServer() *Server {
	return &Server{
		Config:        config.NewConfiguration(),
		Localization:  localization.NewEngine(),
		Timezones:     timezone.NewConfiguration(),
		Notifications: notifications.NewRegistry(),
		Queue:         queue.New(nil),
		RevokedTokens: tokencache.NewRevoked(),
		customRoutes:  []route.ConfigureCustomRoutes{},
	}
}

// confirmation returns the check of the confirmation of the accounts, which refuses the auth tokens of the accounts not
// confirmed. Revoking a token deletes it, and tells every instance of the API: the local set of the revoked tokens is
// updated at once, not when the message is received.
func (s *Server) confirmation() ctxAuthToken.Confirmation {
	return ctxAuthToken.Confirmation{
		IsConfirmed: s.Account.Accounts.IsUserConfirmed,
		Revoke: func(ctx context.Context, tokenID string, expirationDate time.Time) {
			if s.Account.Tokens != nil {
				if err := s.Account.Tokens.DeleteTokenByID(ctx, tokenID); err != nil && !commonErrors.IsNotFound(err) {
					log.Error("unable to delete the auth token of an account not confirmed", "error", err.Error())
				}
			}

			s.RevokedTokens.Add(map[string]time.Time{tokenID: expirationDate})
			s.Queue.InvalidAuthToken(tokenID, expirationDate)
		},
	}
}

// injectQueue returns the middleware giving the queue to the handlers. The auth tokens a handler invalidates are
// revoked in this instance before its answer; the message tells the other instances.
func (s *Server) injectQueue() gin.HandlerFunc {
	return ctxkey.Queue.Inject(s.Queue.OnInvalidAuthTokens(s.RevokedTokens.Add))
}

// idValidator returns the middleware making the requests use the IsValidID function of the server, if any, to validate
// the identifiers. It does nothing if the function is undefined.
func (s *Server) idValidator() gin.HandlerFunc {
	if s.Hooks.IsValidID == nil {
		return func(*gin.Context) {}
	}

	return request.InjectIDValidator(s.Hooks.IsValidID)
}

// requestLogger returns the middleware logging the requests: in production, the request logger, without the request
// and response bodies, which hold personal data and make lines too long for the log collectors; else the default
// logger of Gin.
func (s *Server) requestLogger() gin.HandlerFunc {
	if s.Config.IsProductionEnvironment() {
		return log.InjectRequestLogger(false)
	}

	return gin.Logger()
}

// configureProxies sets the proxies trusted to give the address of the client, which limits the requests and is saved
// with the auth tokens. No proxy is trusted unless the setting server.trusted_proxies lists them: Gin trusts every proxy
// by default, so a client could forge its address. List the web servers too: they give the address of the user in the
// header X-User-IP. It returns an error if the setting is invalid.
func (s *Server) configureProxies(server *gin.Engine) error {
	if err := commonRequest.ConfigureClientIP(server, s.Config.Server.TrustedProxies); err != nil {
		return fmt.Errorf("invalid setting 'server.trusted_proxies': %w", err)
	}

	return nil
}

// checkProviders returns an error if the features facebook or google are enabled without the settings which verify the
// tokens of their users.
func (s *Server) checkProviders() error {
	if slices.Contains(s.Config.APIFeatures, FeatureFacebook) && (s.Config.Facebook.AppID == "" || s.Config.Facebook.AppSecret == "") {
		return errors.New("the feature facebook needs the settings 'facebook.app_id' and 'facebook.app_secret'")
	}
	if slices.Contains(s.Config.APIFeatures, FeatureGoogle) && s.Config.Google.ClientID == "" {
		return errors.New("the feature google needs the setting 'google.client_id'")
	}

	return nil
}

// minimumSecretLength is the length under which the secret of the JWT can be guessed.
const minimumSecretLength = 32

// warnWeakSecret logs a warning if the secret signing the auth tokens is short.
func (s *Server) warnWeakSecret() {
	if secret := s.Config.JWT.Secret; secret != "" && len(secret) < minimumSecretLength {
		log.Warn(fmt.Sprintf("The setting 'jwt.secret' is shorter than %d characters: the auth tokens can be forged.", minimumSecretLength))
	}
}
