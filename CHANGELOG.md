# Changelog

## [Unreleased]

## [0.32.1] - 2027-01-02

### 🐛 Bug fixes

- A mail to an accented domain is sent to its ASCII (IDNA) form, in `RCPT TO` and in the `To` header. An address
  reported as undeliverable in this form still marks the account, never one whose address differs by an accent; the
  case of an accented letter counts (#183).

### ⚙️ Internal

- Dependency updates: github.com/gin-contrib/gzip 1.2.11, Go 1.27 in the Docker images of the examples
  (#179, #180, #181).

## [0.32.0] - 2026-12-26

Each **Breaking** entry says what an application does to upgrade.

### 🐛 Bug fixes

- **Breaking:** the texts of an account and of the contact form follow the same rules for the user and for a manager.
  They are saved without the spaces and line breaks around them, and a text without a visible character is an empty
  one. Newly refused with a `400`, with the name of the text in `error.field`: a blank first or last name (user), a
  blank subject or text of a contact, a first or last name over 100 characters, the URL of a social network over 255 or
  without anything after its prefix, an email address over 254 characters or without a name, `@` and a domain with a
  dot (registration by password, change by the user or by a manager, contact), a description over
  `UserMaxDescriptionLength` saved by a manager. Added: `texts.Clean`, `texts.IsEmailAddress`, `texts.TooLongError`,
  `common.NameMaxLength`, `common.SocialNetworkMaxLength`, `common.EmailAddressMaxLength`,
  `response.TooLongParameterValue`, `account.CheckNameParameter` and `account.CheckSocialNetworkParameter`. To upgrade:
  add the translations `error.request.parameter.text.too_long.reason` and `.recovery` (with `{{.Count}}`) and
  `error.request.parameter.url.only_prefix.reason` and `.recovery` (with `{{.Prefix}}`) in each language. An
  application with its own `user.Storage` returns a `texts.TooLongError` from `UpdateDescriptionByAdmin` to limit the
  descriptions (#174).
- **Breaking:** `Content.Title` and the `Meta` texts (title, description, keywords, OpenGraph texts, Twitter image alt,
  alternate and canonical URLs) are no longer escaped in advance: the template which prints them escapes them once. To
  upgrade: a template must not print them through `HTMLSafe`, nor the code of an application write them into HTML
  without escaping them. A template which prints them with `{{...}}` has nothing to change (#173).
- The parameters of the alternate URLs are inserted as literal text, and the variables of such a URL have their value
  when `SetVar` is called before `SetHrefLangParam` (#175).
- The parameters of a URL (`:id`) are replaced in one pass, in the pages and the sitemaps: a value which looks like a
  parameter is no longer replaced again, and every occurrence of a parameter is replaced, not only the first (#178).

### ⚙️ Internal

- The deletion and the disabling of an account (`POST /account/delete`, `POST /account/disable`) no longer ask for the
  acceptance of the latest terms. An application which relied on this check must add its own (#177).

## [0.31.0] - 2026-12-24

Each **Breaking** entry says what an application does to upgrade.

### 🚀 Features

- `account.max_password_hashes` (`2` by default, at least `1`) is how many password hashes an instance computes at
  once, new passwords and checks together. The other requests wait for their turn within the context of their request,
  and one which ends while it waits is answered a `503`. Count one per CPU of the container, about 45 MiB of memory
  each: see `documentation/security.md`. Added: `authentication.EncryptPasswordContext`, `ComparePasswordContext`,
  `DummyCompareContext`, `ErrBusy`, `SetMaxPasswordHashes`, `MaxPasswordHashes` and `response.ServiceUnavailable`.
  An application with its own `user.Storage` hashes the password of `UpdatePasswordByAdmin` with
  `EncryptPasswordContext` and the context it receives, and returns `ErrBusy` as it is, to answer the `503` (#156).
- `account.max_password_hash_wait` (`10s` by default, a duration with its unit, positive, `30s` at most) is how long a
  request waits for its turn to compute a password hash; past it, the answer is a `503`. It applies to the functions
  with a context, also outside a request, which then return `authentication.ErrBusy`; the functions without context
  wait as long as needed. Added: `authentication.SetMaxPasswordHashWait` and `MaxPasswordHashWait` (#167).

### 🐛 Bug fixes

- `GET /` redirects to `/<default locale><index path>` with the query of the request, as it was received (#163).

### ⚙️ Internal

- The instance which handles a logout, or another invalidation of auth tokens, records the ended tokens before it
  answers, then tells the other instances. Added: `(*queue.Queue).OnInvalidAuthTokens` (#158).
- **Breaking:** `request.DecodeBody` reads the body of a request to its end, within the size limit: only spaces may
  follow the JSON value, anything else is answered the `400` of an invalid body (#164).
  To upgrade: clients of the API send one JSON value per request.
- **Breaking:** one rule for the session middlewares of the default routes, described in
  `documentation/custom-routes.md`. These routes now call the hook `MiddlewareIsValidAuthToken`, once per request, and
  answer `401` (revoked) when it reports `false`: `POST /account/password`, `POST /account/emailAddress`,
  `POST /account/confirmEmailAddress`, `PUT /contact/:id`, `GET /auth/tokens`, `GET /auth/token/:id`,
  `GET /account/notifications`, `GET /account/notifications/:id`, `GET /account/settings/notifications`,
  `GET /users/enabled`, `GET /users/disabled`, `GET /users/enabled/:id/tokens`, `GET /contact`, `GET /contact/:id` and
  `GET /admin/audit` (#164).
  To upgrade: nothing with the MongoDB plugin. An application with its own storage sets
  `API.Hooks.MiddlewareIsValidAuthToken`, whose default accepts no token.
- **Breaking:** the API ends the sessions of an account itself, before it answers, when its password changes or when it
  is disabled or deleted (#165):
  - A new password confirmed from the account ends all the sessions but the current one, and all of them when the
    request has no valid auth token of the account. A password set by a users manager or by the link of the forgot
    password, an account disabled or deleted, and a registration cancelled by the link of its email end all of them.
  - A password set by a link is recorded in the audit log and confirmed by its mail once it is saved, before the
    sessions are ended. A new password whose sessions can not be ended answers an error: the same request can be sent
    again.
  - Added: `account.EndSessions` and `authtoken.GetIDOfUser`; in the MongoDB plugin, `Tokens.DeleteOtherTokensByUserID`
    and `model.RevokeOtherAuthTokens`.

  To upgrade:
  - Own `account.TokensStorage`: add `DeleteOtherTokensByUserID(ctx, userID, keptTokenID)`, the same as
    `DeleteTokensByUserID` but keeping the auth token given.
  - The features `account` and `registration` need `Account.Tokens`: the API does not start without it.
    `account.ValidateUpdatePassword` and `user.AdminUpdatePassword` need it also when the application adds their routes
    itself: they answer an error without it. The MongoDB plugin sets it.
  - Every client of `PUT /account/password/:id/:key` sends the auth token in `Authorization` to keep its session: an
    application or a script which calls the API directly, and a page of the web server, with `Authenticated` in its
    `api.Request`. Without it, the user logs in again.
- **Breaking:** a new password deletes the pending requests of the account, however it is set: confirmed from the
  account, set by a users manager or by the link of the forgot password (#168):
  - The password is saved, then the sessions are ended, then the requests are deleted. When a request can not be
    deleted, the password stays saved and the answer is an error (`400` for a link, `500` for a users manager). The
    request of the link is deleted last: the same request can be sent again.
  - Added: `account.DeletePendingProcesses`.

  To upgrade (nothing with the MongoDB plugin and the default routes):
  - `user.AdminUpdatePassword` needs `Account.Processes`: an application which adds its route itself sets it, or the
    handler answers an error and leaves the password as it is.
  - Own `account.ProcessesStorage`: a new password calls `DeleteForgotPasswordProcessByUserID`, then
    `DeleteUpdateProcessesByUserID`, which deletes the request of the new password last, keeps it when it returns an
    error, and returns no error for a user without any request. `DeleteForgotPasswordProcess` returns a "not found"
    error (`errors.IsNotFound`) for a request already deleted: its error is now the answer of the link of the forgot
    password.
  - A handler of the application which sets a password itself calls `account.DeletePendingProcesses` after
    `account.EndSessions`, to follow the rule.

## [0.30.0] - 2026-12-23

Each **Breaking** entry ends with what an application does to upgrade. The MongoDB plugin implements every new and
changed storage method: the steps about storages concern only an application with its own.

### 🚀 Features

- **Breaking:** the registration link works only while the account has the address it was sent to, and an account
  confirmed another way no longer accepts it. The links sent before the upgrade answer as expired ones (400). A change
  of address refused by the write because another account has it answers 412 (#151).
  To upgrade:
  - Own `AccountsStorage`: `ValidateUserRegistration` and `CancelUserRegistration` take the address of the link,
    before the key, write only if the account still has it, and return a "not found" error otherwise.
    `RenewRegistrationCode` takes the address the new code is sent to, before the code, and saves both.
    `RegisterByEmailAddress` saves the address with the registration code. `GetRegistrationDetails` returns it in
    `authentication.Details.EmailAddress`, for a cancellation too.
  - Direct calls of `model.User.ValidateRegistrationByEmailAddress`, `CancelRegistrationByEmailAddress` or
    `RenewRegistrationCode` pass the address before the code.
  - Users who hold an older link ask for a new one.
- **Breaking:** the password set by the link of the forgot password ends the sessions of the account, and the forgot
  password emails are limited to 5 an hour per account; past the limit the answer is the same 200 and no email is sent.
  The feature `forgot_password` needs `Account.Tokens`: the API does not start without it (#146).
  To upgrade:
  - Set `Account.Tokens` wherever `forgot_password` is enabled.
  - Own `TokensStorage`: add `DeleteTokensByUserID(ctx, userID) (deletedTokens map[string]time.Time, err error)`.
  - Optional: set `api_rate_limiter.limits.forgot_password_emails` (`{ requests: 5, seconds: 3600 }` by default, `0`
    turns it off).
  - An application which adds the route of `account.ForgotPassword` itself puts
    `account.LimitForgotPasswordEmails(limiter)` before it, with the limiter of `request.RateLimiterFromConfiguration`.
  - Tests which ask for more than 5 links for one account in the `test` environment raise the limit or set it to `0`:
    past it, the answer has no `id` nor `key`.
- **Breaking:** a new email address replaces the current one only once the link sent to it is opened. When the current
  address is not valid, `POST /account/emailAddress` needs the `password`. The link of the current address answers
  `status.update_email_address.email_sent_to_new_address`; `status.update_email_address.confirmed` is now the answer of
  the link of the new address. The links of a change of address and of a confirmation of the current address sent before
  the upgrade answer as expired ones. A change of address deletes the other pending requests of the account (#140).
  To upgrade:
  - Own `ProcessesStorage`: add `CreateNewApplyEmailAddressProcess`, `AcceptUpdateEmailAddressProcess`,
    `DeleteUpdateEmailAddressProcessesByUserID` and `DeleteForgotPasswordProcessByUserID`; `VerifyProcess` returns
    `(authentication.Process, error)`; `CreateNewUpdateEmailAddressProcess` takes the current address before the new
    one; `CreateNewVerifyEmailAddressProcess` takes the address.
  - Own `AccountsStorage`: add `GetEncryptedPasswordByUserID`; `UpdateUserEmailAddress` takes the former address before
    the new one, writes only if the account still has it, and makes the new one valid;
    `UserEmailAddressIsVerified` takes the address and marks it valid only if the account still has it.
  - Own `user.Storage`: `UpdateInformationsByAdmin` deletes the pending requests when the address is another one.
  - Clients of the API send `password` when the current address is not valid, and handle the new answer.
  - An application which adds the route of `account.UpdateEmailAddress` itself puts
    `account.LimitPasswordTries(limit)` before it.
  - Add the new mail `email.update_email_address.accepted` (message `update_email_accepted`), sent to the current
    address when it accepts the change: `.subject`, `.title`, `.html.message`, `.html.footer`, `.text.message` and
    `.text.footer` (variable `Username`), in each language.
  - Add in each language `status.update_email_address.email_sent_to_new_address`,
    `error.update_email_address.wrong_password.reason` and `.recovery`,
    `error.update_email_address.no_password.reason` and `.recovery`.
  - Check the text of `email.validate_new_email_address`: it is sent before the new address is applied, and also to
    confirm the current address, so it must suit both. `email.update_email_address.confirmed` is sent once the new
    address is applied.
  - The audit log has the new event `account.update_email.accept`; `account.update_email.validate` is written when the
    new address is applied.
- `charge.refunded` is handled: `Plugin.Refunded` (`Service.OnRefunded` without the plugin), optional, is called for a
  payment refunded in full, and must be idempotent by reference (`documentation/stripe.md`) (#144).
  To use it: in each environment which sets it, enable the event `charge.refunded` on the webhook endpoint in the
  dashboard of Stripe; an own store implements `RefundStore`, its `Claim` refuses a payment `refunding` or `refunded`
  and its `Complete` saves that the payment is delivered.

### 🐛 Bug fixes

- **Breaking:** the forgot password of an account never confirmed sends its email, unless the mail check reported the
  address; `POST /mail/undeliverable` applies to these accounts too. The password set by its link deletes the other
  pending requests of the account (#141).
  To upgrade:
  - Own `ProcessesStorage`: add `DeleteUpdateProcessesByUserID`.
  - Own storages: save the address reported for an account never confirmed, and set `AwaitsConfirmation` from it
    (contract of `MarkEmailAddressUndeliverable`).
  - An application which sends `MessageMailForgotPasswordConfirmation` itself copies `AwaitsConfirmation` into the
    payload.
- The lengths of the texts typed by a user are counted in characters: contact form, new password, description of an
  account. A new password needs 10 characters; the passwords already saved still log in (#152).
- The claim of a Stripe payment or refund is saved even when the request is cancelled (#152).
- The end of a session is told to every instance even when the deletion of its token returns an error: a logout or a
  deletion of a session which answers 500 has ended it, and the same request with its token gets a 401 (#152).

### ⚙️ Internal

- The Kafka integration test closes its client and fails when the consumer does not stop in time (#152).

## [0.29.0] - 2026-12-22

### 🚀 Features

- **Breaking:** a login with Google or Facebook which confirms an account becomes its only login: the password and the
  other third parties are removed, the sessions are revoked, the pending requests and the registration link stop
  working. An account already confirmed keeps them. An account found by email address is used only when its address is
  the one of the third party, the case and the spaces around it apart; otherwise the login answers 404 (#135).
- **Breaking:** in `AccountsStorage`, `ConfirmUser` is replaced by
  `ConfirmUserByThirdParty(ctx, userID, method, tokenInfos)`, which returns the auth tokens it deleted, and
  `UpdateEncryptedPasswordByUserID` takes the former hash: it writes only if that hash is still stored, and returns a
  "not found" error otherwise. The MongoDB plugin implements both; an application with its own storage implements them
  (`documentation/security.md`) (#135).
- **Breaking:** an identifier with `@` is looked up by email address first, then by username, at the login, the forgot
  password and the resend of the confirmation email. An application with its own `AccountsStorage` applies this order in
  `GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser` (#132).
- **Breaking:** a username which is an email address is refused with a 400 at the registration and by
  `POST /username/availability`. An application must send another name as `username`, and add the translations
  `error.username.email_address.reason` and `error.username.email_address.recovery` in each of its languages. Existing
  accounts keep their username (#136).
- `-trim-skip-conflicts`, with `-trim-identifiers`, leaves each identifier in conflict as it is stored and trims the
  others (#129).

## [0.28.0] - 2026-12-22

### 🚀 Features

- `POST /mail/undeliverable` marks an email address whose mailbox does not exist as not valid. The route exists only
  once `undeliverable_mail.secret` is set, at least 32 characters (#122).

### 🐛 Bug fixes

- An administrator update to the email address of another account is refused with a 412 (#125).
- Closing the kafka client waits for its goroutines, which ends a data race (#124).
- The 412 answers of the refused uploads set `error.field` to the name of the form field (#121).

## [0.27.0] - 2026-12-21

### 🐛 Bug fixes

- **Breaking:** login, forgot password and resend now trim the identifier before the lookup. Before deploying this
  version, a product must run the `-trim-identifiers count` migration (read only), fix the conflicts, then
  `-trim-identifiers apply` (`documentation/database-plugins.md`) (#117).

### ⚙️ Internal

- Dependency updates: the go-dependencies group, 3 updates (#110).

## [0.26.0] - 2026-12-21

### 🚀 Features

- `POST /contact` is rate limited and answers a translated error on 429; products must provide the three
  `error.request.too_many_requests.*` strings (#112, fixes #107).
- Default route `GET /favicon.ico` redirecting to the static host (#111, fixes #108).

### 🐛 Bug fixes

- An image the client got wrong answers 412 and logs a warning; new `image.ErrInvalidImage`, products must switch
  their route from `ErrTooManyPixels` (#114, fixes #109).
- Usernames and emails are trimmed at every write path (#115, fixes #105).
- A duplicate key error is no longer logged as a database error (#113, fixes #106).

## [0.25.1] - 2026-12-21

### 🐛 Bug fixes

- `DatabaseOperationError` no longer logs a `context.Canceled` error (#103, fixes #101).
- An identifier made only of spaces gets the "identifier required" error on forgot password, resend and login;
  a padded identifier is looked up as sent (#104, fixes #102).

## [0.25.0] - 2026-12-20

### 🚀 Features

- A page template can read the current time with `.Now`, from a clock tests can fix: `Settings.Now`,
  `(*Page).Now()` and `web.Server.Now` (#100, fixes #97).

### 🐛 Bug fixes

- A worker stopped during its start skips its start-up tasks and logs no error for `context.Canceled`
  (#99, fixes #98).

## [0.24.2] - 2026-12-20

### 🐛 Bug fixes

- The mail validating a new email address is sent whatever its validity (#96, fixes #95).

## [0.24.1] - 2026-12-18

### ⚙️ Internal

- A token refused by the provider with a 4xx is logged as a warning (#94, fixes #93).

## [0.24.0] - 2026-12-17

### ⚙️ Internal

- **Breaking:** the unused `DropAll` method is removed from the store `IndexView` interface (#92, fixes #91).

## [0.23.2] - 2026-12-17

### 🐛 Bug fixes

- The worker drops no missing index or collection indexes, so no useless warning is emitted (#90, fixes #88, #89).

## [0.23.1] - 2026-12-17

### 🐛 Bug fixes

- `removeindexes` drops only the indexes that exist, so a missing index no longer fails the migration (#87, fixes #86).

## [0.23.0] - 2026-12-16

### 🚀 Features

- A Google or Facebook registration logs the user in: it answers with `auth_token` even when the email address must
  be confirmed (#85).

## [0.22.1] - 2026-12-15

### 🐛 Bug fixes

- A Google or Facebook login of an unknown account answers 404 and leaves the accounts untouched (#83).

### ⚙️ Internal

- The replacement indexes are created before the replaced ones are dropped (#82).
- Dependency updates: go-dependencies group, 4 updates (#74).

## [0.22.0] - 2026-12-14

### 🚀 Features

- The checkout session sends a line item description and the order metadata (#75).

### 🐛 Bug fixes

- No request nor response body is logged in production; `InjectRequestLogger(false)` now also drops the request body
  (#76).
- A Kafka connection error read before a later one is logged at the outage level (#73).

## [0.21.0] - 2026-12-11

### 🚀 Features

- **Breaking:** an email update refuses another account's address, and the pending email, password, forgot-password,
  delete and disable requests expire after 2 hours; the requests made before the deployment are deleted at the first
  start of the worker (#71).

### ⚙️ Internal

- A missing or an expired authentication token is logged below the error level (#69).

## [0.20.2] - 2026-12-11

### 🐛 Bug fixes

- A short Kafka broker outage (restart, unreachable) is logged by a running consumer as a warning, and as an error
  only once it lasts 2 minutes; a consumer closed during an outage logs it at the info level (#65).

### ⚙️ Internal

- Dependency updates: Go toolchain 1.27.5, golang.org/x/crypto 0.60.0, golang.org/x/net 0.64.0 (#65).

## [0.20.1] - 2026-12-07

### 🐛 Bug fixes

- Behavior change for the sites: a `limit` of 0, negative, not a number, too big or empty (`limit=`) now answers 400
  on the field `limit`. Before, 0 meant no limit, and a value not a number or empty gave the default. Without a `limit`,
  the default still applies (#62).
  - Translation keys to add: `error.request.parameter.limit.invalid.message`,
    `error.request.parameter.limit.invalid.reason` and `error.request.parameter.limit.invalid.recovery` (the reason
    and the recovery get `{{.LimitMax}}`).
  - Translation keys no longer used: `error.request.parameter.limit.negative.*`.
- The supported locales are sorted, so their order (`GET /locales`) no longer changes at each start (#60).
- A Kafka consumer close refused by a broker that is not its coordinator is logged at the info level, no longer as an
  error; both close logs carry the group (#63).

## [0.20.0] - 2026-12-07

### 🚀 Features

- Global audit log of the changes made by the managers or with the key of an e-mail, read by the admins with
  `GET /admin/audit` (new `audit` feature, needs `api.Server.Audit`; storage in the MongoDB plugin) (#55).
- The web shows the `error.authentication.expired` page for an expired authentication; a site without this page
  answers a bare 401 (#52).
- The username spam filters run before the format rules, the minimum length is counted in characters, and there are
  new optional `account.maximum_username_length` and `account.reserved_username_pattern` settings (#51).

### 🐛 Bug fixes

- The API clients of the web and of the token validators never log their requests, which held passwords, tokens and
  keys; their debug parameter is now ignored (#50).
- A Google or Facebook registration of an account already linked answers "account already exists" (412) instead of an
  empty 200, and a storage error answers 500 (#49).

### ⚙️ Internal

- The audit lines of a deleted account lose their values (#57).
- An expired auth token of the web cookie is logged at the info level (#54).
- The issue templates set the issue type instead of a label (#42).
- Dependency updates: github.com/golang-jwt/jwt/v5 5.4.0, which rejects some tokens accepted before (line breaks,
  `exp` of 0) (#48).

## [0.19.0] - 2026-12-04

### 🚀 Features

- **Breaking:** the accounts not confirmed are refused when the e-mail address must be confirmed; the
  `AccountsStorage` interface has three new methods and the accounts have a `Confirmed` field (#40).
- New `account_image` option of the `mongodb` configuration to turn off the account image routes (#39).

### ⚙️ Internal

- The unit tests run in parallel and the CI builds are cached (#37).
- The CI shares the module cache and saves the caches only from main (#38).

## [0.18.0] - 2026-12-04

### 🚀 Features

- **Breaking:** new optional `start_in` setting of a recurring task, the delay in seconds before its first run
  (`0` is when the worker starts; it takes precedence over `start_at`). An `interval` of 1 to 4 seconds is now raised
  to 5 seconds with an error logged, and an `interval` or a `start_in` longer than a `time.Duration` is lowered to
  the longest one (#35).

### ⚙️ Internal

- The release command accepts the `## [X.Y.Z]` headings of the changelog (#36).
- The Dockerfiles of the examples are watched by dependabot (#33).
- Dependency updates: github.com/redis/go-redis/v9 9.24.1 (#34).

## [0.17.2]

### 🐛 Bug fixes

- A collection that already exists with other options is logged as a warning instead of an error (#32).

### ⚙️ Internal

- The CI runs on main once per release and skips the documentation-only pull requests (#30).
- Dependency updates: github.com/alicebob/miniredis/v2 2.41.0, github.com/redis/go-redis/v9 9.24.0 (#31).

## [0.17.1]

### Fixed

- `request.SaveUploadedFile` no longer changes the mode of the destination directory: since gin 1.12,
  `gin.Context.SaveUploadedFile` runs a `chmod` on it, which failed with `chmod /tmp: operation not permitted` for an
  application not running as root and saving to the system temporary directory. The missing directories are still
  created, and the partial file is removed when the copy fails (#29).

### Changed

- Dependencies: `github.com/IBM/sarama` 1.62.0, `github.com/stripe/stripe-go/v87` 87.2.0,
  `go.mongodb.org/mongo-driver/v2` 2.10.1, and the indirect `klauspost/compress` and `golang.org/x/net` (#28).

## [0.17.0]

### Changed

- **Breaking:** the module moves from the `cygy` account to the `cygy-solutions` organization: its path is now
  `github.com/cygy-solutions/ginamite`, instead of `github.com/cygy/ginamite`. Update the `require` of the `go.mod`
  and the imports of the applications (`go get github.com/cygy-solutions/ginamite@v0.17.0`); the badges, the links
  and the git URLs of the documentation follow (#26).

## [0.16.0]

### Added

- `web.HandleAPICallToDataPage` handles the result of an API call made for a page which can not be rendered without
  the data of the call (the page of an object, a list...). Unlike `web.HandleAPICallToPage`, it never renders the page
  with the error of the API (a 200 with a template running without data): the response is an error page, not found
  for 404 and 400, unauthorized for 401, internal server error otherwise (#25).

## [0.15.0]

### Added

- The `database error` log of the MongoDB plugin tells where it comes from (#24): the `operation` (`FindOne`,
  `Aggregate`, ...), the `caller` function with its `source` file and line, and the `request_id`, `method` and `route`
  of the request being served. `log.DatabaseOperationError(ctx, err, operation, collection)` reports such an error;
  `log.ContextWithAttributes` and `log.AttributesFromContext` save and read the attributes of a context, and
  `log.InjectRequestLogger` saves the request ones. The storage calls must receive the context of the request (or the
  `*gin.Context`) for them to be logged.
- `Server.ApplicationVersion` (`log.SetApplicationVersion`): when set, usually with
  `-ldflags "-X main.version=1.2.3"`, every log record carries the `version` of the application (#24).

### Changed

- `log.DatabaseError` also logs the `caller` and the `source` (#24).

### Documentation

- The READMEs and the guides are up to date with the plugins, the Makefile targets and the CI jobs (#23).

## [0.14.0]

### Added

- The location of an IP address keeps its `source` (`icloud-private-relay`, `cloudflare`, `google-cloud`, `dbip`) and
  its `region_code` (ISO 3166-2), given by the geoip API: `IPAddressDetails`, `IPLocation`, `OwnIPLocation` and
  `AdminIPLocation` (#20). A cached location without source is asked again to the API.
- `geoip.cache_duration` (`24h` by default): how long a location is kept in the database and reused before the API is
  asked again (#21).

### Changed

- The IP locations are kept one day instead of for ever (#21): the TTL index `updatedAt_1_1` of the collection
  `IPLocation` deletes them, and the unique index `IP_1_1` has no TTL anymore. All the workers must use the same
  `geoip.cache_duration`: at its start, a worker creates the index again with its own value.
- At the start, the worker deletes the locations saved without `updatedAt`, which the TTL index never deleted (#21).

## [0.13.0]

### Added

- `model.IPLocationCountry.Flag()` returns the emoji of the flag of the country from its ISO 3166-1 alpha-2 code
  (#17), for the templates: `{{.Location.Country.Flag}}` on the auth tokens.

## [0.12.0]

### Changed

- **Breaking:** the location of the IP addresses of the auth tokens comes from the
  [geoip](https://github.com/cygy-solutions/geoip) API instead of ipstack (#12). The section `ipstack` (`host`, `key`) of the
  configuration is replaced by `geoip`: `host` (such as `http://geoip:8080`) and `timeout` (`5s` by default).
  `config.IPStackConfiguration` is replaced by `config.GeoIPConfiguration`, `location.GetIPAddressDetails` returns
  only the details, and `IPAddressDetails` reads `region` instead of `region_name`.
- The location is optional (#12, #13, #14, #15): without `geoip.host` no request is sent and the database is not read,
  and a worker consuming `task_location` or `task` logs a warning when it starts. A failure of the API (unreachable,
  timeout, unexpected status, invalid response) is logged as an error and no longer retried, so it no longer ends in a
  dead letter; an unknown address (`404`) is not logged.
- Dependencies updated: `go.mongodb.org/mongo-driver/v2` v2.10.0 (#10), `github.com/gin-contrib/gzip` v1.2.10,
  `golang.org/x/text` v0.44.0, `golang.org/x/crypto` v0.59.0, `golang.org/x/image` v0.48.0 (#11).

### Security

- The Go toolchain is 1.27.4 (#9): it fixes GO-2026-6859, a crash of the HTTP/1 server (`MaxBytesReader` header race
  in `net/http`). The minimum Go version of the applications is unchanged, 1.26.10.

## [0.11.2]

### Changed

- Dependencies updated: `go.mongodb.org/mongo-driver/v2` v2.9.3, `github.com/xdg-go/scram` v1.4.0 and the indirect
  modules (`gin-contrib/sse`, `validator/v10`, `klauspost/cpuid/v2`, `quic-go`, `shopspring/decimal`). The integration
  tests pass against MongoDB 9 and Kafka 4.4.0.
- `make integration` also runs the integration test of the MongoDB rate limiter (`plugins/ratelimit/mongodb`), which
  its documentation announced but the target did not run.

## [0.11.1]

### Fixed

- The translations accept the unsigned integers (`uint`, `uint8` to `uint64`) as plural counts, like the signed ones.
  go-i18n does not accept them as they are: they are now converted to strings, as the floats already were.

## [0.11.0]

### Added

- The package `common/yaml` is public: `yaml.Unmarshal(source, outs...)` decodes a YAML document after replacing the
  scalars tagged `!file` (content of a file, without its trailing line break) and `!env` (environment variable), and
  `yaml.Resolve(node, key)` does it on a `yaml.Node`. The applications use it to read their own configuration file
  with the same secrets as ginamite. The behaviour of the server configuration is unchanged.
- `plugins/stripe` adds the API routes creating the payments: `POST intent_path` (payment intent, for Stripe.js) and
  `POST checkout_path` (checkout session), behind the middlewares checking the authentication and the acceptance of the
  latest terms. The application says what is bought with `Plugin.OrderFunc` (`func(c *gin.Context) (stripe.Order, bool)`):
  the items and their prices, the customer, the metadata, and the keys of the web routes where Stripe sends the user back.
  The function answers the request itself when it refuses the order. The plugin builds the success and cancel URLs from
  the web routes of the server, in the locale of the request. The handlers are also exported
  (`Service.IntentHandler`, `Service.CheckoutHandler`).
- New settings of the section `stripe`: `intent_enabled`, `checkout_enabled` (both `false` by default), `intent_path`
  (default `/stripe/intent`) and `checkout_path` (default `/stripe/checkout`), which may hold path parameters such as
  `/store/packs/:id/purchase/intent`.
- `Plugin.WebVars()` gives the variables of the pages paying with Stripe (`StripePublishableKey`, `IntentEnabled`,
  `CheckoutEnabled`) from the settings, to set in the templates of the application.
- `ginamite.Server.Role()` (`RoleAPI`, `RoleWorker`, `RoleWeb`, `RoleNone`) tells a plugin which server runs, set by `Run`
  before the plugins are configured. The Stripe plugin uses it: the web server only reads the settings, so its section
  `stripe` needs no secret, store or `OrderFunc`.

### Migration

- Nothing changes for an application which only uses the webhook: both new routes are disabled until
  `intent_enabled` or `checkout_enabled` is set.
- An application which had its own routes creating payments with `Plugin.Service()` can keep them, or move to
  `Plugin.OrderFunc` and delete its handlers. In that case, set `intent_path` and `checkout_path` to its current
  paths so the clients do not change, check that the checks its route middlewares did (identifying the item, its
  availability) are in the `OrderFunc`, and move the settings it kept elsewhere to the section `stripe` (or keep
  `Plugin.SettingsFunc`).
- Enabling the intents or the checkouts without an `OrderFunc` makes the API fail at startup.
- The web server now runs the plugin with the section `stripe` of **its own** configuration file (before, an
  application using `SettingsFunc` could share one source): add `enabled`, `publishable_api_key` and the two
  `*_enabled` flags to it; the secrets are not needed there.

## [0.10.0]

### Breaking changes

- The command line argument `-routes` is **removed** and replaced by `-web-routes` (`flags.Flags.WebRoutesFile`), with
  no alias: a server started with `-routes` fails with `flag provided but not defined: -routes`. It is mandatory for
  the web server, and optional for the API and the worker.
- `worker.Server.RoutesFile` is replaced by `worker.Server.Routes`, the routes already loaded; the worker no longer
  reads the file itself.
- A web routes file that can not be read now makes the API and the worker fail to start, when given.
- The rate limiter of the API is **no longer provided by the MongoDB plugin**: `plugins/mongodb` does not set
  `api.Server.Hooks.NewRateLimiter` any more, and the worker no longer creates the collection `rateLimits` and its index
  (`model.RateLimitCollection` and `apiFunctions.NewRateLimiters` are removed). An application which relied on it to share
  the counters now counts in memory, by instance, until it adds a rate limiting plugin.
- The configuration section `rate_limits` is **replaced by `api_rate_limiter.limits`** (same keys `authentication`,
  `registration`, `forgot_password`), with no alias: a file which still has `rate_limits` is refused at startup, so that
  the default limits are not applied silently. `config.Configuration.RateLimits` becomes
  `config.Configuration.APIRateLimiter.Limits`.
- `connectPlugins` skips the connectors which implement the new `ginamite.APIOnly` when the API does not run.

### Added

- The web routes file is loaded once by `Run`, after the configuration, and shared by the three servers and the
  plugins: `Server.WebRoutes()` (available in `Plugin.Configure`), `api.Server.WebRoutes`, `worker.Server.Routes` and
  `web.Server.Routes`. Without the argument, the routes are `nil`.
- A middleware, installed by default in the API and web servers, saves the routes in the Gin context; read them with
  `weburl.Of(c)`.
- `(*weburl.Configuration).GetURLWithParams(key, locale, params)` replaces the `:id`, `:slug`... of a path.
- `(*weburl.Configuration).GetURL` accepts a `nil` receiver: it logs a warning and returns an empty string.
- The rate limiting plugins `plugins/ratelimit/redis` (Redis, atomic Lua script `INCR` + `PEXPIRE`) and
  `plugins/ratelimit/mongodb` (the former limiter, with its own connection and its collection and expiration index
  created when the API starts). They are independent of the database plugins, only run for the API, and read the
  subsections `api_rate_limiter.redis` and `api_rate_limiter.mongodb` (passwords with `!env` or `!file`).
- `plugins/ratelimit.Register` sets the limiters and refuses a second rate limiting plugin: the API fails to start.
- `config.Configuration.RateLimiterStore` decodes the subsection of a rate limiting plugin.
- The API logs the storage of its rate limiter when it starts (`memory`, `redis` or `mongodb`), see
  `api.Server.Hooks.RateLimiterStore`.
- [Rate limiting](documentation/rate-limiting.md).

### Changed

- Without web routes, the worker does not schedule the generation of the sitemaps.

### Migration from v0.9

1. Rename `-routes` into `-web-routes` everywhere the servers are started (compose files, Dockerfiles, services,
   Makefiles, deployment tools).
2. Replace `worker.Server.RoutesFile` and `flags.Flags.RoutesFile` by `Routes` and `WebRoutesFile`, if the application
   uses them.
3. Drop the plugins or the code that loaded the routes file to give the URLs of the website to the API: use
   `server.WebRoutes()` in a plugin, `weburl.Of(c)` in a handler, and `GetURLWithParams` instead of replacing `:id` by
   hand. Pass `-web-routes` to the API, or the URLs are empty.
4. Rename `rate_limits` into `api_rate_limiter.limits` in the configuration files:

   ```yaml
   api_rate_limiter:
     limits:
       authentication: { requests: 10, seconds: 60 }
   ```

5. With a single instance of the API, nothing else: the counters are in memory.
6. With several instances, add a plugin before `Run` and its subsection: `server.AddPlugin(redis.NewPlugin())`
   (`github.com/cygy-solutions/ginamite/plugins/ratelimit/redis`) with `api_rate_limiter.redis`, or
   `mongodb.NewPlugin()` (`github.com/cygy-solutions/ginamite/plugins/ratelimit/mongodb`) with `api_rate_limiter.mongodb`.
7. The collection `rateLimits` of the database of the MongoDB plugin is no longer used: drop it
   (`db.rateLimits.drop()`). The MongoDB rate limiting plugin has its own settings, and can use another database.

See [Web routes](documentation/web-routes.md) and [Rate limiting](documentation/rate-limiting.md).

[Unreleased]: https://github.com/cygy-solutions/ginamite/compare/v0.32.1...HEAD
[0.32.1]: https://github.com/cygy-solutions/ginamite/compare/v0.32.0...v0.32.1
[0.32.0]: https://github.com/cygy-solutions/ginamite/compare/v0.31.0...v0.32.0
[0.31.0]: https://github.com/cygy-solutions/ginamite/compare/v0.30.0...v0.31.0
[0.30.0]: https://github.com/cygy-solutions/ginamite/compare/v0.29.0...v0.30.0
[0.29.0]: https://github.com/cygy-solutions/ginamite/compare/v0.28.0...v0.29.0
[0.28.0]: https://github.com/cygy-solutions/ginamite/compare/v0.27.0...v0.28.0
[0.27.0]: https://github.com/cygy-solutions/ginamite/compare/v0.26.0...v0.27.0
[0.26.0]: https://github.com/cygy-solutions/ginamite/compare/v0.25.1...v0.26.0
[0.25.1]: https://github.com/cygy-solutions/ginamite/compare/v0.25.0...v0.25.1
[0.25.0]: https://github.com/cygy-solutions/ginamite/compare/v0.24.2...v0.25.0
[0.24.2]: https://github.com/cygy-solutions/ginamite/compare/v0.24.1...v0.24.2
[0.24.1]: https://github.com/cygy-solutions/ginamite/compare/v0.24.0...v0.24.1
[0.24.0]: https://github.com/cygy-solutions/ginamite/compare/v0.23.2...v0.24.0
[0.23.2]: https://github.com/cygy-solutions/ginamite/compare/v0.23.1...v0.23.2
[0.23.1]: https://github.com/cygy-solutions/ginamite/compare/v0.23.0...v0.23.1
[0.23.0]: https://github.com/cygy-solutions/ginamite/compare/v0.22.1...v0.23.0
[0.22.1]: https://github.com/cygy-solutions/ginamite/compare/v0.22.0...v0.22.1
[0.22.0]: https://github.com/cygy-solutions/ginamite/compare/v0.21.0...v0.22.0
[0.21.0]: https://github.com/cygy-solutions/ginamite/compare/v0.20.2...v0.21.0
[0.20.2]: https://github.com/cygy-solutions/ginamite/compare/v0.20.1...v0.20.2
[0.20.1]: https://github.com/cygy-solutions/ginamite/compare/v0.20.0...v0.20.1
[0.20.0]: https://github.com/cygy-solutions/ginamite/compare/v0.19.0...v0.20.0
[0.19.0]: https://github.com/cygy-solutions/ginamite/compare/v0.18.0...v0.19.0
[0.18.0]: https://github.com/cygy-solutions/ginamite/compare/v0.17.2...v0.18.0
[0.17.2]: https://github.com/cygy-solutions/ginamite/compare/v0.17.1...v0.17.2
[0.17.1]: https://github.com/cygy-solutions/ginamite/compare/v0.17.0...v0.17.1
[0.17.0]: https://github.com/cygy-solutions/ginamite/compare/v0.16.0...v0.17.0
[0.16.0]: https://github.com/cygy-solutions/ginamite/compare/v0.15.0...v0.16.0
[0.15.0]: https://github.com/cygy-solutions/ginamite/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/cygy-solutions/ginamite/compare/v0.13.0...v0.14.0
[0.13.0]: https://github.com/cygy-solutions/ginamite/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/cygy-solutions/ginamite/compare/v0.11.3...v0.12.0
[0.11.2]: https://github.com/cygy-solutions/ginamite/compare/v0.11.1...v0.11.2
[0.11.1]: https://github.com/cygy-solutions/ginamite/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/cygy-solutions/ginamite/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/cygy-solutions/ginamite/compare/v0.9.1...v0.10.0
