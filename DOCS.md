# Delphee documentation

Use this page as the index for the maintained project documentation.

- [README](README.md): project overview and local quickstart
- [README in Italian](README.it.md): Italian version of the overview and quickstart
- [API reference](docs/api.md): routes, parameters, authentication, and errors
- [Architecture](docs/architecture.md): sessions, caching, upstream access, and known limits
- [Operations and deployment](docs/operations.md): configuration, verification, logging, and deployment notes
- [UI design notes](DESIGN.md): current browser interface structure and styling

The Go handlers in [`api.go`](api.go), [`live.go`](live.go), [`documents.go`](documents.go), [`derived.go`](derived.go), and [`plan.go`](plan.go), together with the parsers in [`internal/parse`](internal/parse) and [`internal/insights`](internal/insights), define the JSON response fields. The HTTP routes are registered in [`main.go`](main.go) and [`web.go`](web.go).
