# ginamite

[![CI](https://github.com/cygy-solutions/ginamite/actions/workflows/ci.yml/badge.svg)](https://github.com/cygy-solutions/ginamite/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/cygy-solutions/ginamite.svg)](https://pkg.go.dev/github.com/cygy-solutions/ginamite)
[![Go Report Card](https://goreportcard.com/badge/github.com/cygy-solutions/ginamite)](https://goreportcard.com/report/github.com/cygy-solutions/ginamite)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A Go framework to build an application made of three servers, built on [Gin](https://github.com/gin-gonic/gin):

- an **API server**: a JSON REST API with the accounts, the authentication (JWT, Facebook and Google sign-in), the
  notifications, the contacts and the audit log;
- a **worker server**: asynchronous tasks consumed from Kafka, and recurring tasks (cleaning of the expired tokens, of
  the inactive accounts, sitemap generation, etc.);
- a **web server**: HTML pages rendered from templates, localized, which call the API.

The three servers share one binary: the command line arguments choose which one runs. The storage is provided by a
plugin, so the core does not depend on a database.

## Why ginamite

Most web applications need the same foundations before their first feature: accounts, sign-in, tokens, emails,
notifications, translations, background tasks. ginamite provides them, tested and secured, so that an application only
writes what is its own.

| ginamite provides | The application writes |
| --- | --- |
| The servers, their start-up, their shutdown, the logs and the metrics. | Its routes: `AddCustomRoutes` on the API and the web server. |
| The default routes of the API: accounts, authentication, notifications, contacts, terms, the audit log of the changes read with `GET /admin/audit`, and `POST /mail/undeliverable`, called by the mail check to mark an email address as not valid once `undeliverable_mail.secret` is set (see [API features](documentation/api-features.md)). | The configuration file: the features it enables, its hosts, its secrets. |
| The storage of these routes, through the plugin `plugins/mongodb`. | Its own storage, for its own data. |
| The messages between the servers, through the plugin `plugins/kafka`, and the worker handling them. | Its own tasks, if any, sent with `Queue.CreateTask`. |
| The web pages described by a routes file, localized, with their templates. | Its templates and translations. |

When the terms have a new version, the routes which change the account answer `412` until the user accepts it. These
ones do not need it: the deletion and the disabling of the account (`POST /account/delete`, `POST /account/disable` and
the links of their emails), so that a user who refuses the new terms can leave, the other links sent by email, the state
of the notifications and `POST /account/confirmEmailAddress`.

## Requirements

- Go 1.26 or later.
- Optional: a database, through a plugin, for the default routes which store data. The only database plugin for now is
  `plugins/mongodb`.
- Optional: a message broker, through a plugin, to send messages between the servers. The only broker plugin for now is
  `plugins/kafka`. Without a broker, the messages are not sent and an error is logged for each.
- Optional: `plugins/ratelimit/redis` or `plugins/ratelimit/mongodb` to share the rate limits between the API
  instances, and `plugins/stripe` to take payments.

## Installation

```bash
go get github.com/cygy-solutions/ginamite
```

## Quick start

The smallest API, an [example](examples/README.md) which needs neither database nor broker:

```go
func main() {
	server := ginamite.NewServer()

	server.API.AddCustomRoutes(func(group *gin.RouterGroup, _ route.Middlewares, _ bool, _ func(bool, []string) gin.HandlerFunc) {
		group.GET("/hello", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"hello": "world"}) })
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := server.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
```

```bash
go run ./examples/helloworld-api -api -name hello -conf-server examples/helloworld-api/conf/server.yaml
curl localhost:8080/v1/hello
```

## Usage

Create a server, register the plugins, add the functions and routes of the application, then run it:

```go
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/cygy-solutions/ginamite"
	"github.com/cygy-solutions/ginamite/plugins/kafka"
	"github.com/cygy-solutions/ginamite/plugins/mongodb"
)

func main() {
	server := ginamite.NewServer()
	server.AddPlugin(mongodb.NewPlugin())
	server.AddPlugin(kafka.NewPlugin())

	// Customize the servers before running: server.API, server.Worker and server.Web.

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := server.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
```

`Run` serves until its context is done, here on SIGINT or SIGTERM. It returns an error, without exiting the process, if
the arguments, the configuration or a plugin are invalid, or if the server stops before its context is done; the
connections already opened are closed first. It returns nil once the server stopped gracefully, or at once if `-help`
is given.

Run the same binary once per server:

```bash
go run . -api    -name api    -env production -conf-server conf/server.yaml
go run . -worker -name worker -env production -conf-server conf/server.yaml
go run . -web    -name web    -env production -conf-server conf/server.yaml -web-routes conf/routes.yaml
```

| Argument | Description |
| --- | --- |
| `-api`, `-worker`, `-web` | The server to run. If several are given, the API wins over the worker, which wins over the web server. |
| `-name` | Name of the server, added to the logs. |
| `-env` | Environment: `development` (default), `production` or `test`. |
| `-version` | Version: `final` (default), `beta` or `alpha`. |
| `-conf-server` | Path to the server configuration file (YAML). |
| `-conf-app` | Path to the application configuration file, see `ApplicationConfiguration`. |
| `-web-routes` | Path to the web routes file: required by the web server, optional for the API and the worker, whose URLs of the website are then empty. Loaded once, shared by the three servers and the plugins, see [Web routes](documentation/web-routes.md). |
| `-help` | Print the help, with the arguments added by the plugins. |

The arguments `-dlq*`, added by `plugins/kafka`, run a command on the dead letters of Kafka instead of a server, see
[Message broker and Kafka](documentation/kafka.md#dead-letters-command). The argument `-trim-identifiers`, added by
`plugins/mongodb`, trims the usernames and the email addresses stored with spaces around them, and
`-trim-skip-conflicts` leaves the ones in conflict instead of refusing them all, see
[Database plugins](documentation/database-plugins.md#trimmed-identifiers).

## Documentation

| Page | Content |
| --- | --- |
| [Architecture](documentation/architecture.md) | The three servers, the plugins, the injected services, the packages. |
| [Configuration](documentation/configuration.md) | The configuration file and its sections. |
| [API features](documentation/api-features.md) | The default routes of the API, by feature. |
| [Web routes](documentation/web-routes.md) | Build the URLs of the website from the API, the worker and the plugins. |
| [Custom routes](documentation/custom-routes.md) | Add the routes of the application to the API and to the web server, the middlewares a route needs, and how the JSON bodies are read. |
| [Web server](documentation/web-server.md) | The routes file, the templates, the translations, and the default routes: `robots.txt`, `/favicon.ico` redirected to `<hosts.static>/icons/favicon.ico`. |
| [Worker](documentation/worker.md) | The messages consumed, the recurring tasks and their first run (`start_at`, `start_in`), the storage and the hooks. |
| [Message broker and Kafka](documentation/kafka.md) | The broker, the Kafka plugin, the consumer groups and the dead letters. |
| [Payments with Stripe](documentation/stripe.md) | The Stripe plugin: checkout sessions, payment intents, the webhook, the refunds and its store. |
| [Database plugins](documentation/database-plugins.md) | The interfaces a database plugin implements, and the MongoDB plugin, with its routes of the image of the account (`mongodb.account_image` turns them off). |
| [Rate limiting](documentation/rate-limiting.md) | The limits of the requests, in memory or shared between the API instances with the Redis or MongoDB plugin. |
| [Security](documentation/security.md) | Passwords, how many of their hashes are computed at once, JWT, the changes of an account which end its sessions or delete its pending requests, rate limiting, confirmation of the accounts (by a link tied to the address it was sent to), requests confirmed by an email (2 hours, one address per account, a new address applied once its own link is opened), usernames (spam filters, no email address, length, reserved form), texts of an account and of the contact form (lengths, email addresses), trusted proxies and secrets. |
| [Observability](documentation/observability.md) | The Prometheus metrics and the logs. |
| [Tests](documentation/testing.md) | End-to-end tests of an API, and the logs in the tests. |
| [Examples](examples/README.md) | Small projects built with ginamite. |

## Development

The `Makefile` lists its targets with `make help`:

```bash
make check        # build, formatting, go vet, golangci-lint and the tests with the race detector
make cover        # tests and total coverage
make fmt          # gofumpt and goimports
make integration  # the tests needing a real MongoDB and Kafka (MONGO_HOST, KAFKA_HOST, ... override localhost)
make fuzz         # each fuzz test, FUZZTIME (30s) by default
```

The code is formatted with `gofumpt`, `golangci-lint` must report no issue, and the code is tested along with it. The
CI runs `make check` (its static checks and its tests in two parallel jobs), `make integration` (with MongoDB and
Kafka) and `govulncheck` on every pull request that changes more than the documentation, on each push to `main` and
before the version commit of a release, and `govulncheck` every Monday. See [CONTRIBUTING.md](CONTRIBUTING.md) to
contribute, and [SECURITY.md](SECURITY.md) to report a vulnerability.

### Release

Write the section `## [X.Y.Z] - YYYY-MM-DD` of the next version under `## [Unreleased]` in `CHANGELOG.md`, with its
comparison link at the end of the file, without committing it. The release
targets then check the code, bump the `VERSION` file, commit it with `CHANGELOG.md` (the only file that may be
modified), tag this commit and push:

```bash
make bump_patch   # or bump_minor, bump_major
```

## License

[MIT](LICENSE)
