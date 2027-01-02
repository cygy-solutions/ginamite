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
| `registration` | The registration with a password, the availability of the usernames, and the resend of the confirmation email (`POST /registration/resend`). It needs `Account.Tokens`, to end the [sessions of an account](security.md#sessions-of-an-account) whose registration is cancelled. |
| `forgot_password` | The reset of a forgotten password. It needs `Account.Tokens`, to end the sessions of the account once the new password is set. |
| `auth` | The login with a password, the auth tokens of the users, and their administration. |
| `facebook`, `google` | The registration and the login with the provider. They need `facebook.app_id` and `facebook.app_secret`, or `google.client_id`. |
| `account` | The account of the users, and the administration of the users: list, update, disable, delete, abilities. It needs `Account.Tokens`, to end the [sessions of an account](security.md#sessions-of-an-account), and `Account.Processes`, for its [requests confirmed by an email](security.md#requests-confirmed-by-an-email). |
| `contact` | The contact messages, and their administration. |
| `audit` | `GET /admin/audit`, the audit log, see below. It needs `Audit`. |

`api.Features()` returns the names. A route can still be enabled or moved in `RouterConfigureDefaultRoutes`.

The features other than `status`, `locales` and `timezones` sign and verify the auth tokens, so they need `jwt.secret`:
the start fails without it. Without a secret, the middlewares which authenticate (`MustBeAuthenticated`, `rights`,
etc.) of the custom routes answer an error: set `jwt.secret` as soon as a route authenticates.

## Undeliverable email addresses

`POST /mail/undeliverable` is called by a machine, the mail check, which reads the refusals of the mail server: it marks
an email address whose mailbox does not exist as not valid. It is not a feature of `api_features`: its secret turns it
on, and without secret the endpoint does not exist (`404`).

```yaml
undeliverable_mail:
  secret: !file /run/secrets/undeliverable_mail   # at least 32 characters; it allows this endpoint only
```

```text
POST /v1/mail/undeliverable
Authorization: Bearer <the secret>

{"email_address": "john@example.com"}
```

| Answer | When |
| --- | --- |
| `204`, no body | The call is done. The answer is the same whether an account changed, no account has the address, or the address was already marked. |
| `400` | The body is not JSON, or `email_address` is missing or has no `@`. |
| `401`, no body | The secret is missing or wrong. |
| `429` | Too many calls: 60 a minute per IP by default, see [Rate limiting](rate-limiting.md). |
| `500`, no body | The storage failed: the call can be sent again later. With the MongoDB plugin, when two enabled accounts share the address, valid for one of them only, the `500` comes back at each call: the error is in the logs, without the address, and a manager must change the address of one of the two accounts. |

The address is matched as the login matches it (with the MongoDB plugin, whatever the case; the spaces around are
removed), on the enabled and on the disabled accounts. The account stays confirmed and its user still signs in; the
mails sent to a valid address only, such as the notifications, stop. An account never confirmed stays not confirmed, and
the emails of the forgot password sent to its address stop. The email which validates the address is still
sent when the user asks for it (`POST /account/confirmEmailAddress`), and its link makes the address valid again. The
user can also replace the address, with its password and a link sent to the new address only, see
[Security](security.md#requests-confirmed-by-an-email). The endpoint never makes an address valid.

Each account changed has a line in the audit log: the action `user.email_address.undeliverable`, the object
`user/<id>`, and the values `origin` (`mail_check`) and `valid_email_address` (`false`), never the address. An address
which changes nothing leaves no line and is not logged.

The worker sends the mails to an accented domain in its ASCII form (`ada@xn--exmple-cua.com` for `ada@exämple.com`),
and the mail server reports this form: the endpoint marks the accounts which have the address in either form. An address
which differs by an accent, such as `ada@example.com`, is another one and is left as it is. With the MongoDB plugin, the
case of an accented letter counts: `ada@EXÄMPLE.com` is not marked.

It needs the storage `api.Server.Mail`, which the MongoDB plugin sets: the start fails if the secret is set without it.

## Audit log

The audit log records who changed what and when. When `api.Server.Audit` is set (the MongoDB plugin sets it, in the
collection `audit`), whatever `api_features`, the API writes a line for each change it handles:

- made by a manager: the update of a user (password, informations, description, social networks, settings,
  notifications), its abilities (set, add, remove), the deletion of one of its auth tokens, its deletion, its disabling
  and its enabling, the update of a contact;
- made with the key of an e-mail: the validation or the cancellation of a registration, of a forgotten password, of a
  change of the email address or of the password, of the deletion or of the disabling of an account, the verification
  of an email address, the deletion of an auth token, the unsubscription from a notification. A change of the email
  address has the line `account.update_email.accept` when the link of the current address accepts it, and
  `account.update_email.validate` when the link of the new address applies it, both with the new address;
- made by the mail check: an email address marked as not valid, see
  [Undeliverable email addresses](#undeliverable-email-addresses).

A line holds the manager (the ID of its account), or `by_key`, or neither for the mail check, the action (such as
`user.disable` or `account.registration.validate`), the object (such as `user/<id>`), the values set, and the date. No
password, key or token value is ever written: the update of a password records no value.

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
