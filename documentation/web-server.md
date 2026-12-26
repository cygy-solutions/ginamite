# Web server

The pages are described by the routes file (`-web-routes`), rendered with the Go templates of `templates_path`, and
translated with the files of `localization_path`. See the example [helloworld-web](../examples/helloworld-web).

```yaml
default:                      # the properties of every page, overridden by each route
  template:
    decorator: decorator.html # the layout, which includes the main template with {{.IncludeMainTemplate}}
    main: main.html
routes:
  index:                      # the key of the route, used by getRelativePath and PageByKey
    title: hello.title        # a key of the translations
    paths:
      en-us: "/{{.Locale}}/hello"
    sitemap: { included: true, priority: 0.5, update_frequency: weekly }
```

- The templates are the files of the sub-directories of `templates_path` (for instance `templates/pages/`), named by
  their file name. A page also has `meta`, `scripts`, `access` and `partial`, see `web/html.Page`.
- `Content.Title` and the texts of `Meta` may hold variables of the page (`{{.Vars.name}}`, set with `Page.SetVar`).
  Their values are plain text, escaped by the template which prints them: never print these texts with `HTMLSafe`.
- `Page.SetHrefLangParam` inserts the parameters of an alternate URL (`:id`) as literal text: call it after the
  `Page.SetVar` of the variables that URL holds. As in `Page.URL`, `Page.AsyncURL` and the sitemaps, every occurrence
  of a parameter is replaced, and a value that looks like a parameter is kept as it is. Give all the parameters of an
  alternate URL in one call: a second call would also replace the parameters found in the values of the first one.
- A template reads the current time in the timezone of the page with `{{.Now}}` (`{{.Now.Year}}` for a footer); a
  test fixes it with the clock `web.Server.Now` (`web/html.Settings.Now` for pages loaded with `html.Load`).
- The translations are in `<localization_path>/<locale>.all.toml` (or `.all.json` when there is no TOML file), one file
  per locale of `locales`, which lists the locales served. In TOML, a key containing dots is quoted:
  `"error.not_found" = "Page not found"`.
- The web server serves `robots.txt` (`robots_file_path`) and the error pages, whose keys are `error.not_found`,
  `error.internal_server`, `error.unauthorized`, `error.authentication.not_confirmed` (a `403`, for the account not
  confirmed whose cookie is deleted), etc.
- `GET /` is redirected (`308`) to the index page of the default locale, with the query of the request.
- `GET /favicon.ico` is redirected (`301`) to `<hosts.static>/icons/favicon.ico`: the static host must serve that file.
  Without `hosts.static`, or with the route disabled in `RouterConfigureDefaultRoutes`
  (`routes.Favicon.Enabled = false`, for an app serving its own favicon), it answers `404`.
- A page behind `MustBeAuthenticated` requested with an expired token in the cookie renders the page
  `error.authentication.expired` (a `401`; a bare `401` when the site has no such page), whose title and content are
  the site's; a partial page answers the JSON error `ExpiredAuthorizationToken`, with the translations
  `error.unauthorized.expired_token.reason` and `.recovery`. The expired token grants no access: a public page answers
  as to a visitor.
- The section `async` of the routes file forwards calls of the browser to the API (`api.host`, `api.port`).
