// Package mongodb is the plugin that stores the data of the application in MongoDB: the users, their auth tokens,
// their notifications and the contacts. It plugs the functions of the API and of the workers into a ginamite.Server.
package mongodb

import (
	"context"
	"strconv"
	"time"

	"github.com/cygy-solutions/ginamite"
	"github.com/cygy-solutions/ginamite/api"
	"github.com/cygy-solutions/ginamite/api/route"
	"github.com/cygy-solutions/ginamite/common/config"
	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/common/queue"
	apiFunctions "github.com/cygy-solutions/ginamite/plugins/mongodb/api/functions"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/session"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
	workerFunctions "github.com/cygy-solutions/ginamite/plugins/mongodb/worker/functions"
	"github.com/cygy-solutions/ginamite/worker"

	"github.com/gin-gonic/gin"
)

// Service is the name of MongoDB as the database.service of the configuration.
const Service = "mongodb"

// Section is the name of the section of the plugin in the configuration, see SectionSettings.
const Section = "mongodb"

// SectionSettings holds the section "mongodb" of the configuration, read by Connect.
type SectionSettings struct {
	// AccountImage adds the routes PUT and DELETE /account/image, which save and delete the image of the account. True
	// by default: a site with images of its own sets it to false, and the routes are not added.
	AccountImage bool `yaml:"account_image"`
}

// DefaultSectionSettings returns the settings of the section "mongodb" filled with the default values.
func DefaultSectionSettings() SectionSettings {
	return SectionSettings{AccountImage: true}
}

// Plugin is the MongoDB plugin. Create it with NewPlugin, set the properties that differ from the defaults, then
// register it on the server, which calls Configure.
//
// The functions are optional hooks: the application provides them to extend the plugin with its own collections,
// indexes, default documents and documents that reference the users.
type Plugin struct {
	ExtraUserAbilities        []string
	ExtraDefaultUserAbilities []string

	UserMaxValidateRegistrationAttemps uint
	UserMaxDescriptionLength           uint
	UserMaxImageSize                   int64
	UserImagePath                      string
	UserImageWidth                     int64
	UserImageHeight                    int64
	UserImageSmallVersion              bool
	UserImageThumbVersion              bool

	UpdateDocumentsReferencingToDeletedUser               func(ctx context.Context, userID string, mongoSession store.Database) error
	UpdateDocumentsReferencingToDisabledUser              func(ctx context.Context, userID string, mongoSession store.Database) error
	UpdateDocumentsReferencingToEnabledUser               func(ctx context.Context, userID string, mongoSession store.Database) error
	UpdateDocumentsReferencingToUpdatedUserSocialNetworks func(ctx context.Context, userID string, mongoSession store.Database) error
	SanitizeAccounts                                      func(ctx context.Context, mongoSession store.Database) uint

	CollectionsToRemove    func() []string
	CollectionsToCreate    func() []workerFunctions.CollectionToCreate
	IndexesToRemove        func() []workerFunctions.IndexToDelete
	IndexesToCreate        func() []workerFunctions.IndexToCreate
	CreateDefaultDocuments workerFunctions.DefaultDocumentsHook
	RemoveDefaultDocuments workerFunctions.DefaultDocumentsHook
	UpdateDefaultDocuments workerFunctions.DefaultDocumentsHook
	StartUpTasks           func()

	IsUserEmpty func(context.Context, string, store.Database) bool

	session *session.Session // The session of the database, opened by Connect.
	// locationCacheDuration is geoip.cache_duration of the configuration, read by Connect.
	locationCacheDuration time.Duration
	// noAccountImage is account_image set to false in the section of the plugin, read by Connect: the routes of the
	// image of the account are not added.
	noAccountImage bool
	// trimIdentifiers is the argument -trim-identifiers: no server is started if set, see Command.
	trimIdentifiers string
	// trimSkipConflicts is the argument -trim-skip-conflicts, refused without trimIdentifiers.
	trimSkipConflicts bool
}

// NewPlugin returns a Plugin with the default settings of the model package.
func NewPlugin() *Plugin {
	settings := model.DefaultSettings()

	return &Plugin{
		ExtraUserAbilities:                 []string{},
		ExtraDefaultUserAbilities:          []string{},
		UserMaxValidateRegistrationAttemps: settings.UserMaxValidateRegistrationAttemps,
		UserMaxDescriptionLength:           settings.UserMaxDescriptionLength,
		UserMaxImageSize:                   settings.UserMaxImageSize,
		UserImagePath:                      settings.UserImagePath,
		UserImageWidth:                     settings.UserImageWidth,
		UserImageHeight:                    settings.UserImageHeight,
		UserImageSmallVersion:              settings.UserImageSmallVersion,
		UserImageThumbVersion:              settings.UserImageThumbVersion,
	}
}

var _ ginamite.Connector = (*Plugin)(nil)

// Connect reads the section "mongodb" of the configuration, see SectionSettings, and opens the MongoDB session with
// the database settings of the main configuration. It does nothing if the database service of the configuration is
// not MongoDB. The server calls it before Configure, if it is the API or the worker. It returns an error if the
// section is invalid or if the server is not reachable.
func (p *Plugin) Connect(configuration *config.Configuration) error {
	if configuration.Database.Service != Service {
		return nil
	}

	if err := p.readSection(configuration); err != nil {
		return err
	}

	p.locationCacheDuration = configuration.GeoIP.LocationCacheDuration()
	database := configuration.Database
	s := session.NewSession()
	if err := s.Initialize(database.Host+":"+strconv.Itoa(database.Port),
		database.Database,
		database.Username,
		database.Password,
		time.Duration(database.TimeOut)); err != nil {
		return err
	}
	p.session = s

	return nil
}

// readSection reads the section "mongodb" of the configuration, with the default values for the missing ones.
func (p *Plugin) readSection(configuration *config.Configuration) error {
	section := DefaultSectionSettings()
	if err := configuration.Section(Section, &section); err != nil {
		return err
	}
	p.noAccountImage = !section.AccountImage

	return nil
}

// Close closes the MongoDB session, if it is open.
func (p *Plugin) Close() {
	if p.session != nil {
		p.session.Close()
	}
}

// Configure sets the functions of the plugin on the worker and the API of the server, and the deduplicator of the
// messages, which remembers them in the database. The API saves the settings of
// the plugin, see Settings, in the context of the requests, and adds the routes of the plugin.
func (p *Plugin) Configure(server *ginamite.Server) error {
	p.configureWorker(server.Worker)
	p.configureAPI(server.API)
	server.Deduplicator = p.workers().Deduplicator()

	return nil
}

// Settings returns the settings of the plugin, with the extra abilities added to the default ones.
func (p *Plugin) Settings() model.Settings {
	settings := model.DefaultSettings()
	settings.UserMaxValidateRegistrationAttemps = p.UserMaxValidateRegistrationAttemps
	settings.UserMaxDescriptionLength = p.UserMaxDescriptionLength
	settings.UserMaxImageSize = p.UserMaxImageSize
	settings.UserImagePath = p.UserImagePath
	settings.UserImageWidth = p.UserImageWidth
	settings.UserImageHeight = p.UserImageHeight
	settings.UserImageSmallVersion = p.UserImageSmallVersion
	settings.UserImageThumbVersion = p.UserImageThumbVersion
	settings.AllUserAbilities = append(settings.AllUserAbilities, p.ExtraUserAbilities...)
	settings.DefaultUserAbilities = append(settings.DefaultUserAbilities, p.ExtraDefaultUserAbilities...)

	return settings
}

// database returns the database of the session of the plugin.
func (p *Plugin) database() store.Database {
	return p.session.Database()
}

// workers returns the functions of the workers working on the database of the plugin.
func (p *Plugin) workers() *workerFunctions.Functions {
	f := workerFunctions.New(p.database)
	f.LocationCacheDuration = p.locationCacheDuration
	f.Hooks = workerFunctions.Hooks{
		SanitizeAccounts:                                      p.SanitizeAccounts,
		IsUserEmpty:                                           p.IsUserEmpty,
		UpdateDocumentsReferencingToDeletedUser:               p.UpdateDocumentsReferencingToDeletedUser,
		UpdateDocumentsReferencingToDisabledUser:              p.UpdateDocumentsReferencingToDisabledUser,
		UpdateDocumentsReferencingToEnabledUser:               p.UpdateDocumentsReferencingToEnabledUser,
		UpdateDocumentsReferencingToUpdatedUserSocialNetworks: p.UpdateDocumentsReferencingToUpdatedUserSocialNetworks,
	}

	return f
}

// isValidID reports whether id is the hexadecimal representation of a MongoDB ObjectID.
func isValidID(id string) bool {
	_, err := bson.ObjectIDFromHex(id)
	return err == nil
}

// configureWorker sets the storages and the hooks of the worker.
func (p *Plugin) configureWorker(w *worker.Server) {
	workers := p.workers()

	w.Storage.Tokens = workers
	w.Storage.Accounts = workers
	w.Storage.Users = workers
	w.Storage.Notifications = workers
	w.Storage.Locations = workers
	w.Storage.Emails = workers
	w.Hooks.StartUpTasks = p.startUpTasks
}

// startUpTasks creates and cleans the collections, the indexes and the default documents, when the worker starts.
// The hooks of the plugin run after the default ones. A worker stopped during its start stops at the next step.
func (p *Plugin) startUpTasks(ctx context.Context, environment, version string) {
	workers := p.workers()
	var indexesToCreate []workerFunctions.IndexToCreate

	steps := []func(){
		func() {
			workers.RemoveUnusedCollections(ctx)
			if p.CollectionsToRemove != nil {
				workers.RemoveCollections(ctx, p.CollectionsToRemove())
			}
		},
		func() {
			workers.CreateAllCollections(ctx)
			if p.CollectionsToCreate != nil {
				workers.CreateCollections(ctx, p.CollectionsToCreate())
			}
		},
		// The indexes are created before the replaced ones are dropped: a query never runs without an index while its
		// replacement is built.
		func() {
			workers.CreateAllIndexes(ctx)
			if p.IndexesToCreate != nil {
				indexesToCreate = p.IndexesToCreate()
				workers.CreateIndexes(ctx, indexesToCreate)
			}
		},
		func() {
			workers.RemoveUnusedIndexes(ctx)
			if p.IndexesToRemove != nil {
				workers.RemoveIndexes(ctx, p.IndexesToRemove())
			}
		},
		// MongoDB refuses an index with the same keys as an existing one under another name: such an index is created
		// now, once the old one is dropped. The indexes that exist already are left as they are.
		func() {
			workers.CreateAllIndexes(ctx)
			workers.CreateIndexes(ctx, indexesToCreate)
		},
		func() { workers.RemoveUndatedIPLocations(ctx) },
		func() { workers.RemoveUndatedProcesses(ctx) },
		func() {
			workerFunctions.RemoveUnusedDefaultDocuments(environment, version)
			if p.RemoveDefaultDocuments != nil {
				workers.RemoveDefaultDocuments(ctx, environment, version, p.RemoveDefaultDocuments)
			}
		},
		func() {
			workerFunctions.CreateAllDefaultDocuments(environment, version)
			if p.CreateDefaultDocuments != nil {
				workers.CreateDefaultDocuments(ctx, environment, version, p.CreateDefaultDocuments)
			}
		},
		func() {
			workerFunctions.UpdateAllDefaultDocuments(environment, version)
			if p.UpdateDefaultDocuments != nil {
				workers.UpdateDefaultDocuments(ctx, environment, version, p.UpdateDefaultDocuments)
			}
		},
		func() {
			if p.StartUpTasks != nil {
				p.StartUpTasks()
			}
		},
	}

	for _, step := range steps {
		if ctx.Err() != nil {
			log.Info("start up tasks stopped", "reason", ctx.Err().Error())
			return
		}
		step()
	}
}

// configureAPI sets the storages and the hooks of the API, which work on the database of the plugin, and adds its
// routes.
func (p *Plugin) configureAPI(a *api.Server) {
	a.Hooks.IsValidID = isValidID

	tokens := apiFunctions.NewTokens(p.database)
	a.Hooks.BuildTokenFromID = tokens.BuildTokenFromID
	a.Hooks.ExtendTokenExpirationDateFromID = tokens.ExtendTokenExpirationDateFromID
	a.Account.Tokens = tokens
	a.Account.Processes = apiFunctions.NewProcesses(p.database)
	a.Account.Accounts = apiFunctions.NewAccounts(p.database, p.Settings,
		func(locale string) model.RegistrationDefaults {
			return model.RegistrationDefaults{
				Timezone:      model.RegistrationTimezone(locale, a.Timezones, a.Config.DefaultTimezone),
				Notifications: a.Notifications.Defaults(),
				Abilities:     p.Settings().DefaultUserAbilities,
			}
		},
		func(userID string) { a.Queue.DeleteUser(queue.TaskDeleteUser{UserID: userID}) },
	)

	a.Hooks.MiddlewareIsValidAuthToken = tokens.IsValid
	a.Hooks.MiddlewareGetUserAndLocaleFromAuthToken = apiFunctions.GetUserAndLocaleFromAuthToken

	a.Terms = apiFunctions.NewTerms(p.database)
	a.Account.Notifications = apiFunctions.NewNotifications(p.database, func() string { return a.Config.DefaultLocale })
	users := apiFunctions.NewUsers(p.database, p.Settings)
	a.Users = users
	a.Mail = users
	a.Hooks.MiddlewareGetUserAbilities = users.Abilities

	a.Contacts = apiFunctions.NewContacts(p.database)
	a.Audit = apiFunctions.NewAudit(p.database)

	a.AddCustomRoutes(addRoutes(apiFunctions.NewPublicAccount(p.database, p.Settings), !p.noAccountImage))
}

// addRoutes adds the routes of the plugin: the public profile of the account and, if image, the image of the account.
func addRoutes(account *apiFunctions.PublicAccount, image bool) route.ConfigureCustomRoutes {
	return func(v *gin.RouterGroup, handlers route.Middlewares, _ bool, _ func(admin bool, abilities []string) gin.HandlerFunc) {
		mustBeAuthenticated := handlers.MustBeAuthenticated
		mustAuthenticationBeValid := handlers.MustAuthenticationBeValid
		mustHaveAcceptedTheLatestVersionOfTerms := handlers.MustHaveAcceptedTheLatestVersionOfTerms

		if image {
			v.PUT("/account/image", mustBeAuthenticated, mustAuthenticationBeValid, mustHaveAcceptedTheLatestVersionOfTerms, account.UpdateImage)
			v.DELETE("/account/image", mustBeAuthenticated, mustAuthenticationBeValid, mustHaveAcceptedTheLatestVersionOfTerms, account.DeleteImage)
		}
		v.PUT("/account/public", mustBeAuthenticated, mustAuthenticationBeValid, mustHaveAcceptedTheLatestVersionOfTerms, account.UpdateProfile)
	}
}
