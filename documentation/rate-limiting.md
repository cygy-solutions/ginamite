# Rate limiting

The sign-in, registration, forgot-password and confirmation resend routes of the API are limited per client IP, and
`POST /contact` when the application sets its limit, and `POST /mail/undeliverable` when it is on: a refused request
gets a `429`, a `Retry-After` header and a JSON error. The limits are the same whatever stores the counters:

```yaml
api_rate_limiter:
  limits:
    authentication:  { requests: 10, seconds: 60 }   # the defaults
    registration:    { requests: 5,  seconds: 60 }
    forgot_password: { requests: 5,  seconds: 60 }
    forgot_password_emails: { requests: 5, seconds: 3600 } # per account, not per IP: 5 emails an hour
    confirmation:    { requests: 5,  seconds: 3600 } # POST /registration/resend: 5 an hour
    contact:         { requests: 3,  seconds: 3600 } # POST /contact: not limited by default
    undeliverable_mail: { requests: 60, seconds: 60 } # POST /mail/undeliverable: a run of the mail check sends 20 calls
```

The group `authentication` also counts the passwords checked by `POST /account/emailAddress`, asked when the current
email address of the account is not valid, see [Security](security.md#requests-confirmed-by-an-email). The other
requests of this route are not limited.

The groups `confirmation`, `contact` and `undeliverable_mail` have their own counters: registering or validating a
registration does not use up the tries of the resend of the confirmation email, and a contact message or a call of the
mail check does not use up the tries of the other groups.

A group whose `requests` or `seconds` is `0`, or absent for `contact`, is not limited. The IP is the one of the
connection, or the one given by a trusted proxy, see [Security](security.md).

## Forgot password emails

`forgot_password_emails` limits the emails sent by `POST /forgotPassword` to each account, whatever the IP, next to the
limit `forgot_password` of the route. Past the limit, no email is sent and the answer is the same `200`: there is no
`429`. The link of the last email still works, unless it has expired, it has been used or cancelled, or the email
address of the account has changed: the user then waits until the limit allows an email again. The username and the
email address of an account share its counter. In the `test` environment, the answer past the limit has no `id` nor
`key`: raise the limit, or set it to `0`, for the tests which ask for more links. Like the other limits, it follows the
storage of the counters: the memory allows 5 emails at once, then one more every 12 minutes, in each instance; Redis
and MongoDB allow 5 in each window of an hour.

An application which adds the route of `account.ForgotPassword` by itself puts
`account.LimitForgotPasswordEmails(limiter)` before it, with the limiter of
`request.RateLimiterFromConfiguration`; without it, the emails are not limited per account.

## Error of a refused request

The error of the `429` has the domain `request` and the code `3`; its message, reason and recovery are the translations
`error.request.too_many_requests.message`, `.reason` and `.recovery` of the locale of the request, which the application
provides, so that an async form can show the message:

```json
{"error": {"domain": "request", "code": 3, "message": "Too many attempts.", "reason": "…", "recovery": "…"}}
```

## Where the counters are

| Storage | How | Behavior |
| --- | --- | --- |
| `memory` | No rate limiting plugin (the default). | A token bucket in the memory of each instance: with several instances of the API a client can send the limit times the number of instances, and the counters are lost when the API restarts. |
| `redis` | `plugins/ratelimit/redis` | Counters shared by the instances, in fixed windows. |
| `mongodb` | `plugins/ratelimit/mongodb` | Counters shared by the instances, in fixed windows. |

The storage is **not** a database plugin: the rate limiting plugins are independent of `plugins/mongodb`, have their own
connection and settings, and the application can use any of them with any database plugin. Add the plugin to the server
before `Run`, and give the settings of its subsection in `api_rate_limiter`:

```go
server := ginamite.NewServer()
server.AddPlugin(redis.NewPlugin()) // github.com/cygy-solutions/ginamite/plugins/ratelimit/redis
```

```yaml
api_rate_limiter:
  limits: { … }
  redis:
    host: redis
    port: 6379          # the default
    database: 0
    username: ""
    password: !env REDIS_PASSWORD   # or !file /run/secrets/redis_password
    prefix: "ginamite:ratelimit:"   # the default
    timeout: 2          # seconds
```

```go
server.AddPlugin(mongodb.NewPlugin()) // github.com/cygy-solutions/ginamite/plugins/ratelimit/mongodb
```

```yaml
api_rate_limiter:
  mongodb:
    host: mongo
    port: 27017         # the default
    database: ratelimits
    username: ""
    password: !env RATE_LIMITER_MONGO_PASSWORD
    timeout: 10         # seconds
    collection: rateLimits   # the default
```

## Rules

- The plugins only work with the API (`ginamite.APIOnly`): the worker and the web server do not connect them.
- Only one rate limiting plugin can be loaded. With two, the API fails to start and the error names both.
- The plugins fail to start if the storage is not reachable (Redis is pinged, MongoDB too). Afterwards, if the storage
  fails, the request is let through and the error is returned to the limiter, never to the client.
- The API logs the active storage when it starts: `rate limiter store=memory|redis|mongodb`.
- Fixed windows allow a client to send up to twice the limit around the end of a window.
- The MongoDB plugin creates its collection and its index (`expireAt`, TTL 0: the counters are removed when their window
  ends) when the API starts; the operation is idempotent. The Redis plugin sets the expiration of a counter with its
  first request (Lua script, `INCR` then `PEXPIRE`, atomic).

## Another storage

Implement `request.RateLimiter` (`Allow(ctx, client) (ok, retryAfter, err)`) and register the limiters from `Configure` with
`ratelimit.Register(server, "name", newLimiter)` (`plugins/ratelimit`), which also refuses a second plugin. Implement
`ginamite.APIOnly` on a `Connector` to connect only for the API. Read the settings of your subsection with
`Configuration.RateLimiterStore("name", &settings)`.
