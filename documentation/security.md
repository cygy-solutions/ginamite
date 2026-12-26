# Security

- **Passwords** are hashed with Argon2id (PHC format, random salt, constant-time comparison). The legacy SHA-512 crypt
  hashes (`$6$`) are still accepted, up to 1024 bytes of password, and replaced by an Argon2id hash after a successful
  login, only if the hash stored is still the one of the login. A login with a password reads the account again once its
  auth token is saved: if the password is not the one of the account anymore, the token is deleted and the login
  answers as with a wrong password. Logging in with an unknown email, or to an account without password, costs as much
  time as with a wrong password. A new password has at least 10 characters, counted in characters, not in bytes.
  An instance computes at most `account.max_password_hashes` hashes at once, see [Password hashes](#password-hashes).
- **JWT**: only HS256, HS384 and HS512 are accepted, and the `exp` claim is required. The tokens are never logged.
  A `jwt` secret shorter than 32 characters logs a warning.
- **Sessions**: a logout, the deletion of a session by its user, with or without the key of its email, or by a users
  manager ends the session in every instance (`401` revoked), even when the deletion of its auth token fails: the error
  is returned all the same. A new password, the disabling and the deletion of an account end its sessions too, see
  [Sessions of an account](#sessions-of-an-account).
- **Accounts not confirmed**: with `account.email_address_must_be_confirmed` (`true` by default), an account whose email
  address is not confirmed can not use the API, see [Confirmation of the accounts](#confirmation-of-the-accounts). With
  `false`, it can.
- **Rate limiting**: the sign-in, registration, forgot-password and confirmation resend routes are limited per client
  IP, the contact form when `contact` is set, and the endpoint of the mail check when it is on. The password asked to
  change an email address which is not valid counts as a sign-in. A refused request gets a
  `429`, a `Retry-After` header and a translated JSON error, see [Rate limiting](rate-limiting.md). By
  default the counters are a token bucket in the memory of each instance, so the limit applies per API instance. A rate
  limiting plugin shares the counters between the instances, see [Rate limiting](rate-limiting.md). A failure of the
  limiter lets the request through. The forgot password emails are also limited per account, 5 an hour by default, see
  [Rate limiting](rate-limiting.md#forgot-password-emails).

  ```yaml
  api_rate_limiter:
    limits:
      authentication:  { requests: 10, seconds: 60 }
      registration:    { requests: 5,  seconds: 60 }
      forgot_password: { requests: 5,  seconds: 60 }
      forgot_password_emails: { requests: 5, seconds: 3600 }  # per account
      confirmation:    { requests: 5,  seconds: 3600 }
      contact:         { requests: 3,  seconds: 3600 }  # not limited by default
  server:
    trusted_proxies: ["10.0.0.0/8"]  # the proxies allowed to give the client IP
  ```

  No proxy is trusted by default: the client IP, hence the limit and the IP saved with the auth tokens, is the one of
  the connection. Set `server.trusted_proxies` behind a reverse proxy, otherwise every client has the IP of the proxy.
  Only the trusted proxies can give the client IP, in `X-User-IP`, `X-Forwarded-For` or `X-Real-IP`: list the web
  servers in the setting of the API, since they send the IP of the user in `X-User-IP`.

- **Mail check**: `POST /mail/undeliverable` is closed (`404`) unless `undeliverable_mail.secret` is set. The secret is
  dedicated to this endpoint, has at least 32 characters (the start fails otherwise), is sent in the header
  `Authorization`, which is never logged, and is compared in constant time. The calls are limited before the secret is
  checked. The answer never tells whether an account has the address, see
  [API features](api-features.md#undeliverable-email-addresses).
- **Request bodies** are limited to `server.max_body_size` bytes, 10 MiB by default (`0` disables the limit), on the
  API and the web server: a larger body gets a `413`, or a `412` for an uploaded file. Set it above the largest file
  the application accepts.
- **Images**: an uploaded image declaring more than 50 megapixels (`image.MaxPixels`) is refused before it is decoded,
  so that a small file can not exhaust the memory. `image.SaveFill` and `image.SaveFit` return `image.ErrInvalidImage`
  for a fault of the file (too many pixels, not decodable, a name whose extension is not `.jpg`, `.jpeg`, `.png`,
  `.gif`, `.bmp`, `.tif` or `.tiff`), logged as a warning: answer it with a `412` (`response.InvalidMimeTypeForField`),
  as the image route of the account does, and keep the `500` for the other errors. An empty file gets a `412` too.
- **Refused uploads**: the `412` answers of `request.GetUploadedFile` (body or file too big, empty file, not an image)
  and of the image route of the account have the name of the form field in `error.field`.
  `response.InvalidMimeTypeForField` and `response.MaxFileSizeExceededForField` set it in the answers of the
  application; the shorthands without `ForField` set none.
- **CSRF**: the web server rejects with a `403` the cross-origin requests whose method is not safe (POST, PUT, PATCH,
  DELETE), using the headers `Sec-Fetch-Site` and `Origin`; `hosts.web` is trusted. The authentication cookie is
  `SameSite=Lax` by default, see `cookie.same_site`.
- **Security headers**: every response of the web server has `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`
  and `Content-Security-Policy: frame-ancestors 'none'` (no page in a frame of another site), and
  `Referrer-Policy: strict-origin-when-cross-origin`; `Strict-Transport-Security` (one year) is added in production. A
  handler can replace a header with `c.Header`. Add a full `Content-Security-Policy` in the reverse proxy or with a
  middleware of the application, since it depends on the scripts and styles of the pages.
- **Logs**: the API and the web server never log the request and response bodies. The request logger masks the
  `Authorization`, `Proxy-Authorization` and `Cookie` headers and the query parameters whose name contains `password`,
  `token` or `secret`; with `log.InjectRequestLogger(true)`, which logs the bodies, it also masks the JSON values whose
  key contains one of them (such as the `auth_token` of a login response) and the local part of the email addresses,
  and never logs the multipart bodies.

## Password hashes

`account.max_password_hashes` is how many password hashes an instance computes at once, new passwords and checks of the
existing ones together. It is `2` by default; a value under `1` stops the start. `account.max_password_hash_wait` is how
long a request waits for its turn. It is `10s` by default; a value which is not positive, or over `30s`, stops the
start.

```yaml
account:
  max_password_hashes: 4
  max_password_hash_wait: 15s
```

- **Wait**: the other requests wait for their turn, the same way for a known and an unknown account. A request which
  ends while it waits, or waits for `max_password_hash_wait`, computes nothing, and is answered a `503` without body.
- **How to choose it**: one hash per CPU of the container; more does not compute more hashes per second. Each one needs
  about 45 MiB of memory: keep the total well under the memory of the container, next to what the application uses.
- **How long to wait**: the server has 120 seconds to answer a request, and a login computes up to three hashes, with a
  wait for each: hence the maximum of `30s`. The wait goes with the number of hashes: set `max_password_hashes` for the
  CPUs first, since the more hashes per second, the shorter the waits. A duration too short refuses logins that a few
  seconds would serve.

The default number suits a container of 1 or 2 CPUs and 256 MiB. It comes from `BenchmarkEncryptPassword`
(`common/authentication`), whose comment gives the command to measure your own container, with 32 requests at the same
time on an x86-64 development machine:

| Container | Setting | Hashes per second | 95% of the requests under | Memory of the container |
| --- | --- | --- | --- | --- |
| 1 CPU, 256 MiB | 1 | 23 | 1.4 s | 60 MiB |
| 1 CPU, 256 MiB | **2** | 23 | 1.4 s | 94 MiB |
| 1 CPU, 256 MiB | 4 | 22 | 1.7 s | 208 MiB |
| 2 CPUs, 512 MiB | 1 | 24 | 1.6 s | 56 MiB |
| 2 CPUs, 512 MiB | **2** | 43 | 1.0 s | 94 MiB |
| 2 CPUs, 512 MiB | 4 | 44 | 0.8 s | 171 MiB |

The settings cover the functions of `common/authentication`, called by the application too. In a handler, prefer
`EncryptPasswordContext`, `ComparePasswordContext` and `DummyCompareContext`, which take the context of the request (the
gin context works) and return `authentication.ErrBusy` once it ends or the longest wait passes: answer it with
`response.ServiceUnavailable`. The functions without context wait as long as needed. An application with its own
`user.Storage` hashes the password of `UpdatePasswordByAdmin` with the context it receives, and returns the error as it
is.

## Sessions of an account

The API ends these sessions before it answers; the instance which answers refuses them at once (`401` revoked), and
tells the other ones:

| Change of the account | Sessions ended |
| --- | --- |
| New password confirmed from the account (`PUT /account/password/:id/:key`) | All but the current one: the session whose auth token is sent with the request of the link. Without a valid auth token of the account, all of them. |
| Password set by a users manager | All of them. |
| Password set by the link of the forgot password | All of them. |
| Account disabled or deleted, by its user or by a users manager | All of them. |
| Registration cancelled by the link of its email, which deletes the account | All of them. |

- **Current session**: the route of the link needs no session. An auth token missing, expired, revoked or of another
  account is ignored, and the password is changed all the same. Every client which calls this route sends the auth
  token in `Authorization` to keep its session; a page of the web server does it with `Authenticated` in its
  `api.Request`.
- **Failure of the storage, new password**: the password is saved, its line of the audit log written and, for a link,
  its confirmation mail sent; then the answer is an error (`400` for a link, `500` for a users manager). The same
  request can be sent again: it ends the sessions left, deletes the
  [pending requests](#requests-confirmed-by-an-email) left, and repeats the line and the mail.
- **Failure of the storage, account disabled or deleted**: the answer does not change and the error is logged. The task
  is sent to the worker, which ends the sessions left.

An application with its own `TokensStorage` implements `DeleteTokensByUserID`, and `DeleteOtherTokensByUserID`, which
does the same but keeps the auth token given. A handler of the application ends the sessions of an account the same way
with `account.EndSessions`; `authtoken.GetIDOfUser` gives the auth token to keep. The features `account`,
`forgot_password` and `registration` need `Account.Tokens`. So do the handlers which set a password when the application
adds their routes itself: without it, they answer an error and leave the password as it is.

## Confirmation of the accounts

With `account.email_address_must_be_confirmed` set (the default), an account is usable once its email address is
confirmed (the field `verified`: the link of the registration email, a login with Google, or a users manager). The
accounts created before `verified`, whose email address is valid, are confirmed too:

- **Registration**: `POST /registration` answers no auth token, the account waits for its confirmation;
  `POST /registration/google` and `/registration/facebook` create a confirmed account (the provider verified the email
  address) and answer its `auth_token`, as when the setting is off.
- **Login with a password**: an account not confirmed gets a `403` (domain `auth`, code `7`, `EmailAddressNotConfirmed`)
  and no auth token. It is answered only once the password matched: a wrong password, or an unknown account, gets the
  same error as always.
- **Auth tokens**: a request with the token of an account not confirmed gets the same `403`, and the token is revoked
  (deleted, and refused in every instance at once): the next requests get a `401` revoked, and the web server deletes
  the cookie and renders the page `error.authentication.not_confirmed` (a bare `403` when the application has no such
  page). Only `authtoken.Parse` makes the check, so every route which parses the token does (`MustBeAuthenticated`, the
  rights, the web server through the API); `authtoken.Verify` only looks the token up and does not. The check is one
  count of the user by `_id` for each request, with no cache, so that a confirmation or an unconfirmation applies at
  once.
- **Registration link**: the link of the registration email, which confirms the account or cancels the registration,
  works only while the account has the address it was sent to. Once a users manager gave another address to an account
  not confirmed, the former link answers as an unknown request (`400`) and the account is left as it is; the link asked
  for since (the resend below, or `POST /account/confirmEmailAddress` when the setting is off) is sent to the new
  address and confirms it. The link stops working too once the link of `POST /account/confirmEmailAddress` confirmed the
  account.
- **Resend of the confirmation email**: `POST /registration/resend` (feature `registration`), with the `identifier` and
  the `password` of the account in the JSON body. It sends the email again with a new key, which invalidates the old
  ones, and answers `200`; an account already confirmed gets a `412` (domain `registration`, code `2`), and a wrong
  identifier or password the error of a login. It is limited to 5 an hour per IP
  (`api_rate_limiter.limits.confirmation`). With the option off the route answers `404`. In the `test` environment the
  key and the user ID are returned in the response instead of being sent.
- **Forgot password**: its email is sent to an account never confirmed too, unless the mail check reported its address,
  see [Undeliverable email addresses](api-features.md#undeliverable-email-addresses). Its link sets the new password and
  leaves the account not confirmed, its email address not valid: the user then asks for the confirmation email with the
  new password (the resend above), whose link confirms the account. Whatever the account, the password set by the link
  ends its sessions (`401` revoked, in every instance: the user logs in again with the new password), then deletes its
  other pending requests (change of the email address or of the password, verification of the address, deletion,
  disabling): their links then answer as an unknown request. A link expired or already used ends no session.
- **Google**: a login with Google confirms an account not confirmed only when the address of the Google token, which
  Google has verified, is the address of the account (found by its address, or already linked to Google); an account
  linked to Google with another address gets the same `403` and nothing is saved. A Google token whose address Google
  has not verified is refused. Google becomes the only login of the account it confirms, see
  [Login with Google or Facebook](#login-with-google-or-facebook). Facebook never confirms an account.
- **Users managers**: `Users.ConfirmUserByAdmin(ctx, userID)` of the MongoDB plugin confirms an account without
  opening a session and without returning a token; the email address is left as it is.

The application provides the translations `error.login.email_address_not_confirmed.reason` and `.recovery`,
`error.registration.resend.message`, `error.registration.resend.already_confirmed.reason` and `.recovery`, and
`status.registration.email_sent_again`. `AccountsStorage` has three more methods for it (`RenewRegistrationCode`,
`ConfirmUserByThirdParty`, `IsUserConfirmed`): an application with its own implementation adds them. It saves the
address each registration code is sent to, given to `RegisterByEmailAddress` and `RenewRegistrationCode`, and returns it
in `GetRegistrationDetails` (`authentication.Details.EmailAddress`): without it, no registration link works.
`ValidateUserRegistration` and `CancelUserRegistration` take this address, and write only if it is still the one of the
account.
`authentication.User` has the fields `Confirmed` and `AwaitsConfirmation` (never confirmed, and the address not reported
by the mail check). An application which sends `MessageMailForgotPasswordConfirmation` itself copies
`AwaitsConfirmation` into the payload; without it, the email is sent to a valid address only.
`ProcessesStorage` has two more methods, `DeleteForgotPasswordProcessByUserID` and `DeleteUpdateProcessesByUserID`,
which delete the pending requests of an account, the forgotten password and the others: an application with its own
implementation adds them.
`TokensStorage` has one more method, `DeleteTokensByUserID`, which deletes the auth tokens of an account and returns the
expiration date of each, by token ID, even when their deletion fails: an application with its own implementation adds
it. The feature `forgot_password` needs `Account.Tokens` for it.

## Login with Google or Facebook

A login with a third party looks the account up by the ID of the third party, then by email address:

- **Same address only**: an account found by email address is linked, confirmed or not, only when its address is the one
  of the third party, the case and the spaces around it apart. An address which differs by an accent is another one,
  even if the collation of the database ignores the accents; the login then answers a `404`, as for an unknown
  account. A third party which gives no address finds an account only by its ID.
- **Confirmed account**: it keeps its password, its sessions and its other third party, even if another request (the
  registration link, or the same login sent twice) confirmed it during the login.
- **Account not confirmed**: the third party which confirms it becomes its only login. Its password and its other third
  parties are removed, its sessions are revoked (`401`), its pending requests (forgotten password, change of the email
  address or of the password, deletion, disabling) and its registration link stop working, then the account is linked
  and confirmed in one write, before the new session opens: if a step fails, the login gets a `400`, the account stays
  not confirmed, and the next login does it again. Everything else is kept: the username, the profile and the data of
  the application. The user sets a new password with the forgot password, or in the account.
- **`account.email_address_must_be_confirmed: false`**: the rule is the same, and a login with Facebook follows it too.

The confirmation by the link of the registration email, or by a users manager, keeps the password and the sessions. An
application with its own `AccountsStorage` implements the rule in `ConfirmUserByThirdParty`.

## Requests confirmed by an email

- **Expiry**: a change of the email address or of the password, a deletion or a disabling of an account, a
  verification of an email address, and a forgotten password expire 2 hours after the request (`model.ProcessTTL`,
  the TTL index `createdAt_1_1` of the collections `updateProperty` and `forgotPassword`, which MongoDB applies within
  a minute or so); their links then answer as an unknown request. A new request replaces the pending one, and 3 wrong
  keys delete it. A link works only for the kind of request it was sent for. The worker deletes at its start the
  requests saved without `createdAt` by the versions before.
- **Change of the email address**: the new address replaces the current one only once the link sent to it is opened.
  Until then the account shows its current address, signs in and receives its mails with it:
  1. `POST /account/emailAddress`, with the new `email_address`, sends a link to the current address.
  2. That link (`PUT /account/emailAddress/:id/:key`) accepts the change, once: it sends a link to the new address,
     which has its own 2 hours, tells the current address that this link was sent, and changes nothing in the account.
     `DELETE` on the same path cancels the change, as long as one of the two links works: once the change is accepted,
     the key of the first link only cancels it, until the link of the new address is opened or expires.
  3. The link of the new address (`PUT /account/validateEmailAddress/:id/:key`) applies the change: the new address is
     valid, the account is confirmed with it, and the former address is told, if it was valid.

  A link expired, cancelled or replaced by a newer request, whatever its step, leaves the account unchanged; 3 wrong
  keys delete the change with its two links. Both links work only while the account has the address it had at the
  request.
- **New address applied**: when the address of an account changes, by the user or by a users manager, every other
  pending request of the account is deleted (forgotten password, change of the email address or of the password,
  verification of an email address, deletion, disabling): their links then answer as an unknown request.
- **New password**: a new password, confirmed from the account, set by a users manager or by the link of the forgot
  password, deletes every pending request of the account, whatever its type, the one of its own link included. They are
  deleted once the password is saved and the [sessions](#sessions-of-an-account) ended, the one of the link last. If the
  deletion of one fails, its own included, the password stays saved and the answer is an error (`400` for a link, `500`
  for a users manager): the same request can be sent again, its link still works, and it deletes the requests left.
- **Confirmation of the current address** (`POST /account/confirmEmailAddress`): the link confirms only the address it
  was sent to. Once the account has another one, it answers as an unknown request.
- **Change of an email address which is not valid** (never confirmed, or marked by the
  [mail check](api-features.md#undeliverable-email-addresses)): no link is sent to the current address. The request
  has the current `password` of the account next to the new `email_address`, and sends the link of the step 3 to the new
  address at once. The password is checked before the new address:
  - a missing or wrong password gets a `400` with `password` in `error.field`, and no mail is sent; each password
    checked counts in the limit of the sign-in (`api_rate_limiter.limits.authentication`);
  - an account without password (it signs in with Google or Facebook only) gets a `412` (domain `account`, code `1`,
    `NoPassword`), whose text tells the user to contact the support: a users manager changes the address.

  With a valid address the password is not needed, and is ignored.
- **New email address**: the address of another account, enabled or disabled, confirmed or not, is refused with a
  `412` (domain `registration`, code `0`, `AccountAlreadyExists`) and the translations of the registration,
  `error.registration.account.already_exists.reason` and `.recovery`: two accounts never share an address. It is
  checked again by both links, whose request is deleted if another account took the address in the meantime.
  The update of the informations of a user by a users manager is refused the same way, with `email_address` in
  `error.field`, also when the write refuses the address; the account may keep its own address, or change its case. The
  route needs `Account.Accounts` for it.

The application provides the translations `status.update_email_address.email_sent` (the link is sent to the current
address), `status.update_email_address.email_sent_to_new_address`, `status.update_email_address.confirmed` (the new
address is applied), `error.update_email_address.wrong_password.reason` and `.recovery`, and
`error.update_email_address.no_password.reason` and `.recovery` (contact the support). The mail
`email.validate_new_email_address` has the link of the new address, and the one asked by
`POST /account/confirmEmailAddress` for the current address: its text must suit both. The mail
`email.update_email_address.accepted` tells the current address that a link was sent to the new one: `subject`, `title`,
`html.message`, `html.footer`, `text.message` and `text.footer`, with the variable `Username` in the subject and the
messages. It has no link: the one which cancels the change is in the first mail.

An application with its own storages implements, in `ProcessesStorage`:

- `CreateNewApplyEmailAddressProcess`, which starts at the link of the new address;
- `AcceptUpdateEmailAddressProcess`, which starts this link once the current address accepts the change, and keeps the
  accepted process, with the type `authentication.ProcessCancelEmailAddress`, to cancel it;
- `DeleteUpdateEmailAddressProcessesByUserID`, which deletes the three processes of a change;
- `VerifyProcess`, which returns an `authentication.Process`: its type, its value and, for a change of the email
  address, the address of the account at the request (`FormerValue`), given when the process is created.

It saves the address given to `CreateNewVerifyEmailAddressProcess` as the value of the process. In `AccountsStorage`, it
implements `GetEncryptedPasswordByUserID`, replaces the address in `UpdateUserEmailAddress`, as a valid one, only if the
account still has the former one, and marks it as valid in `UserEmailAddressIsVerified` only if it is still the one of
the account. `user.Storage.UpdateInformationsByAdmin` deletes the pending requests when the address is another one.
`UpdatePasswordByAdmin` only saves the password: the API deletes the requests, with
`DeleteForgotPasswordProcessByUserID` then `DeleteUpdateProcessesByUserID` of `ProcessesStorage`. The second one deletes
the request of the new password last, once the others are, and keeps it when it returns an error. For the link of the
forgot password, `DeleteForgotPasswordProcess` comes last: its error is the one of the answer, except a "not found"
error.

A handler of the application which sets a password calls `account.EndSessions`, then `account.DeletePendingProcesses`.
An application which adds the route of `user.AdminUpdatePassword` by itself sets `Account.Processes`: without it, the
handler answers an error and leaves the password as it is.

An application which adds the route of `account.UpdateEmailAddress` by itself puts `account.LimitPasswordTries(limit)`
before it, with the limit of its sign-in.

## Identifiers

The login, the forgot password and the resend of the confirmation email take an `identifier`, a username or an email
address, and look it up in the same order, so that it designates the same account in the three routes:

- with `@`: by email address first, then by username if no enabled account has this address;
- without `@`: by username first, then by email address.

An application with its own `AccountsStorage` keeps this order in
`GetUserDetailsAndEncryptedPasswordByIdentifierFromEnabledUser`, which the three routes call.

## Usernames

The registration and `POST /username/availability` check a username the same way, in this order:

1. **Missing**: a `400`, `error.username.not_found.*`. The spaces around a username are removed first, so a
   spaces-only one is missing; the email addresses of the registration, of the email update, of the admin update and of
   the contact form are trimmed the same way. The login, the forgot password and the resend trim the identifier before
   looking it up: an account stored with spaces around its username or email address, before the trim at the
   registration, is found only once the migration `-trim-identifiers` ran, see
   [Database plugins](database-plugins.md#trimmed-identifiers).
2. **Spam filters**: a username holding one of `account.invalid_strings_for_username` (any case), or of 8 bytes or more
   with a pattern of spam names (4 consonants in a row, or a mix of lower and upper case other than camel case words),
   gets a `412` (domain `registration`, code `0`, the error of an account that already exists), even when it also breaks
   a rule below: a spammer never learns why the username is refused.
3. **Format**: a `400` with `error.username.invalid.message` and the reason of the first broken rule: an email address
   (`error.username.email_address.*`), that is a name, `@` and a domain with a dot, without a space nor another `@`
   except in a name between double quotes, such as `"john doe"@example.com` (`@bob` and `bob@home` are accepted), fewer
   than 4 characters (`error.username.minimum_characters.*`), more than `account.maximum_username_length` characters if
   it is set (`error.username.maximum_characters.*`), one of `'‘{}/` (`error.username.invalid_characters.*`), or
   matching `account.reserved_username_pattern` as a whole if it is set (`error.username.reserved.*`). The lengths are
   counted in characters, not in bytes.

```yaml
account:
  invalid_strings_for_username: [http, tinyurl]
  maximum_username_length: 30                  # 0 by default: no maximum
  reserved_username_pattern: "Anonymous[0-9]+" # empty by default; "MyAnonymous1" is not reserved
```

An invalid `reserved_username_pattern` stops the start. The application provides the translations
`error.username.email_address.reason` and `.recovery` ("choose a name that is not an email address") in each of its
languages, and, when it sets these options, `error.username.maximum_characters.reason` and `.recovery` (with
`{{.Count}}`), and `error.username.reserved.reason` and `.recovery`.

The registration by password, by Google or by Facebook takes the username from the `username` of its JSON body: it is
never made from the email address. No route changes the username of an account: one that already has an email address as
its username keeps it, logs in and saves its profile.

## Texts of an account and of the contact form

The texts follow the same rules for the user and for a users manager. They are saved without the spaces and line breaks
around them, and a text without a visible character is an empty one (`texts.Clean` of `common/texts`, which an
application uses for its own texts). The lengths are counted in characters; the constants are in the package `common`.

| Text | Maximum length | Empty | Other rule |
| --- | --- | --- | --- |
| First name, last name | `NameMaxLength`, 100 | refused for the user; accepted for a manager, as an account has no name until its user types one | |
| Description | `UserMaxDescriptionLength` of the MongoDB plugin, 300 by default | accepted | |
| Facebook, Twitter, Instagram | `SocialNetworkMaxLength`, 255 | accepted | the prefix of the network (`FacebookPrefix`, ...), then something |
| Email address | `EmailAddressMaxLength`, 254 | refused | a name, `@` and a domain with a dot (`texts.IsEmailAddress`) |
| Subject, text of a contact | `ContactSubjectMaxLength`, 150; `ContactTextMaxLength`, 1000 | refused | |

An email address is checked at the registration by password, when the user or a manager changes it, and when a contact
message is sent. A login, a forgotten password and an address already saved are not concerned: a manager saves the names
of an account whose address breaks the rule and stays the same.

A refused text gets a `400` with its name in `error.field`. The application provides, in each of its languages, the
translations `error.request.parameter.text.too_long.reason` and `.recovery` (with `{{.Count}}`, the maximum length), and
`error.request.parameter.url.only_prefix.reason` and `.recovery` (with `{{.Prefix}}`, for a social network without
account after its prefix).

An application with its own `user.Storage` returns a `texts.TooLongError` from `UpdateDescriptionByAdmin`, to refuse a
description over its maximum length.

## Secrets

The configuration file should hold no secret (`jwt.secret`, `database.password`, `kafka.sasl.password`, `smtp.password`,
`facebook.app_secret`, `undeliverable_mail.secret`, API keys): it is committed and copied into the images. Any value can
be read from outside of the file with a tag:

```yaml
jwt:
  secret: !file /run/secrets/jwt_secret   # the content of the file, without its trailing line break
database:
  password: !env DB_PASSWORD              # the environment variable
```

An application which reads its own YAML file (the application configuration) gets the same tags with
`yaml.Unmarshal(source, &settings)` from `common/yaml`.

Prefer `!file` with the secrets of Docker or Kubernetes, mounted in memory: the environment variables show up in
`docker inspect` and in the dumps of the process. The start fails, naming the key and the file or the variable but never
the value, if the file is unreadable or the variable is not set. In production it also fails if `jwt.secret` or
`undeliverable_mail.secret` still starts with `change-me`, the placeholder of the examples.
