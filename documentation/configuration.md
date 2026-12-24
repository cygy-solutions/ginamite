# Configuration

The server configuration is a YAML file, see `common/config.Configuration` for the complete list of settings and their
default values. The main sections are:

| Section | Content |
| --- | --- |
| `server` | Host, port, trusted proxies, maximum body size (`max_body_size`, 10 MiB by default), gzip, SSL and log format of the HTTP server. |
| `hosts` | Public hosts of the API, the web server and the static files. `hosts.web` is also the origin trusted by the web server for the cross-origin requests. |
| `database` | `service` (for instance `mongodb`), `host`, `port`, `database`, `username`, `password`, `time_out` in seconds. |
| `api_features` | The default routes of the API, by feature (see [API features](api-features.md)). |
| `jwt`, `cookie` | Settings of the authentication tokens and of the cookie (`same_site`: `lax` by default, `strict` or `none`, which requires `secure`). |
| `locales`, `default_locale`, `localization_path`, `templates_path` | Languages, translations and templates. |
| `account` | `max_password_hashes` (`2` by default, at least `1`): how many password hashes an instance computes at once, and `max_password_hash_wait` (`10s` by default, at most `30s`): how long a request waits for its turn, see [Security](security.md#password-hashes). `email_address_must_be_confirmed` (`true` by default): an account must have its email address confirmed to log in and to use the API, see [Security](security.md#confirmation-of-the-accounts). The usernames: `invalid_strings_for_username` (the spam filter), `maximum_username_length` (in characters, `0` by default: no maximum) and `reserved_username_pattern` (a regular expression of the whole username, refused; empty by default), see [Security](security.md#usernames). |
| `smtp`, `sender_*` | Sending of the emails. |
| `facebook`, `google` | Sign-in with a social network. |
| `geoip` | The location of the IP addresses of the auth tokens: `host` of the [geoip](https://github.com/cygy-solutions/geoip) API (for instance `http://geoip:8080`), `timeout` of a request (`5s` by default), and `cache_duration`, how long a location is kept and reused before the API is asked again (`24h` by default; the TTL index of the collection `IPLocation` follows it). Optional: with no host, the addresses are not located, and a worker consuming `task_location` or `task` logs a warning when it starts. |
| `recurring_tasks`, `run_start_up_tasks` | Tasks executed by the workers, see [Worker](worker.md). |
| `metrics` | Prometheus endpoint, see [Observability](observability.md). |
| `api_rate_limiter` | `limits` of the requests (`authentication`, `registration`, `forgot_password`, `forgot_password_emails`, `confirmation`, `contact`, `undeliverable_mail`, each with `requests` and `seconds`), and the subsections `mongodb` and `redis` read by the rate limiting plugins, see [Rate limiting](rate-limiting.md). `rate_limits` is removed. |
| `undeliverable_mail` | `secret` (at least 32 characters, read it with `!file` or `!env`): turns on `POST /mail/undeliverable`, called by the mail check, see [API features](api-features.md#undeliverable-email-addresses). Not set by default: the endpoint does not exist. |
| `broker` | The message broker: `service` (for instance `kafka`, the plugin which connects), `host` and `port`. |
| `mongodb` | Read by `plugins/mongodb`: `account_image` (`true` by default), the routes `PUT` and `DELETE /account/image` of the image of the account; `false` leaves them out, for a site with images of its own. See [Database plugins](database-plugins.md#routes-of-the-mongodb-plugin). |
| `kafka` | Read by `plugins/kafka`: connection to Kafka (version, TLS, SASL), prefix of the topics, retries, creation of the topics, statistics. |
| `stripe` | Read by `plugins/stripe`: the keys of Stripe, the currency, the payment methods, the routes of the webhook, of the intents and of the checkouts, see [Payments with Stripe](stripe.md). |
| `worker_consumers` | Kafka topics consumed by a worker, with their consumer group. |

The sections `broker`, `kafka` and `worker_consumers`, and the way the workers consume the messages, are described in
[Message broker and Kafka](kafka.md).

The sections the core does not know belong to the plugins: a plugin reads its own with
`Configuration.Section("name", &settings)`, which keeps the defaults of `settings` for the missing values and resolves
`!file` and `!env` like the other sections. A plugin which is a `ginamite.Commander` also adds its own arguments to the
command line with `RegisterFlags`.
