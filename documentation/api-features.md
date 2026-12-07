# API features

The default routes of the API are grouped by feature, chosen with `api_features`. Each feature owns its routes of
administration, and needs the storages of `api.Server` they call (`Contacts`, `Terms`, `Users`, `Audit` and the ones
of `Account`: `Accounts`, `Tokens`, `Processes`, `Notifications`; a plugin provides them): the start fails, naming the
undefined storages, if an enabled feature misses some. No route is loaded without feature.

```yaml
api_features: [status, locales, timezones, auth, account, contact]
```

| Feature | Routes |
| --- | --- |
| `status`, `locales`, `timezones` | `GET /status`, the supported locales, the timezones of the countries. They need nothing from the application. |
| `terms` | The terms of use, their version, their acceptance. |
| `notifications` | The notifications of the users: list, center, settings, unsubscription, and their administration. |
| `registration` | The registration with a password, the availability of the usernames, and the resend of the confirmation email (`POST /registration/resend`). |
| `forgot_password` | The reset of a forgotten password. |
| `auth` | The login with a password, the auth tokens of the users, and their administration. |
| `facebook`, `google` | The registration and the login with the provider. They need `facebook.app_id` and `facebook.app_secret`, or `google.client_id`. |
| `account` | The account of the users, and the administration of the users: list, update, disable, delete, abilities. |
| `contact` | The contact messages, and their administration. |
| `audit` | `GET /admin/audit`, the audit log, see below. It needs `Audit`. |

`api.Features()` returns the names. A route can still be enabled or moved in `RouterConfigureDefaultRoutes`.

The features other than `status`, `locales` and `timezones` sign and verify the auth tokens, so they need `jwt.secret`:
the start fails without it. Without a secret, the middlewares which authenticate (`MustBeAuthenticated`, `rights`,
etc.) of the custom routes answer an error: set `jwt.secret` as soon as a route authenticates.

## Audit log

The audit log records who changed what and when. When `api.Server.Audit` is set (the MongoDB plugin sets it, in the
collection `audit`), whatever `api_features`, the API writes a line for each change it handles:

- made by a manager: the update of a user (password, informations, description, social networks, settings,
  notifications), its abilities (set, add, remove), the deletion of one of its auth tokens, its deletion, its disabling
  and its enabling, the update of a contact;
- made with the key of an e-mail: the validation or the cancellation of a registration, of a forgotten password, of a
  change of the email address or of the password, of the deletion or of the disabling of an account, the verification
  of an email address, the deletion of an auth token, the unsubscription from a notification.

A line holds the manager (the ID of its account), or `by_key`, the action (such as `user.disable` or
`account.registration.validate`), the object (such as `user/<id>`), the values set, and the date. No password, key or
token value is ever written: the update of a password records no value.

When an account is deleted (by a manager, with the key of the e-mail, or by the worker when it is never used or
inactive), the worker, with the MongoDB plugin, removes the values of every line whose object is that account
(`user/<id>`), whatever the action: the names and the email address of the informations and of the change of the email
address, the description, the social networks, the settings, the notifications and the abilities. The line keeps the
manager or `by_key`, the action, the object and the date. The lines of the other objects are unchanged: those of
another user, even when the deleted account was their manager (its ID stays), and those of a contact, whose values
(`done`) hold no personal data. A disabled account keeps its lines.

The application writes its own changes with `audit.Write(c, audit.Line{...})`, or `audit.ByManager(c, action, object,
values)` for the authenticated account, from its handlers.

`GET /admin/audit`, for an account with the admin flag (`401` otherwise), returns the lines latest first, in `lines`:
`manager` and `object` filter them, `offset` and `limit` page them, 25 lines by default and 100 at most.
