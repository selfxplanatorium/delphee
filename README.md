<p align="center">
  <img src="delphee-banner.svg" alt="Delphee" width="280">
</p>

# Delphee

[Italiano](README.it.md)

Delphee is an unofficial HTTP service for the Delphi student portal at the University of Rome Tor Vergata. It signs in with a student's credentials, reads the portal pages, and returns the available data as JSON.

The project also includes a small browser interface and an offline demo account. It is a personal project and is not affiliated with the university.

[![Go](https://img.shields.io/badge/Go-%E2%89%A51.26-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License](https://img.shields.io/badge/license-MIT-green)](LICENSE)

## Screenshots

The interface below is running with the offline demo account, so every name,
grade, and identifier shown is sample data.

![Delphee dashboard in dark mode](docs/screenshots/dashboard-dark.png)

| Login | Exam record |
| --- | --- |
| ![Delphee login screen in dark mode](docs/screenshots/login-dark.png) | ![Delphee exam record in dark mode](docs/screenshots/exams-dark.png) |

## What it provides

- Student profile and academic record
- Exam records, pending exams, open records, and exam sessions
- Exam bookings with details, receipts, a per-exam dossier, and calendar export
- Course syllabi and the courses open for enrolment
- Study plans, with the exams of the current plan read from its PDF, and the GOMP plan composer in the browser
- Fees, payment details, receipt PDFs, and ISEE-U authorization status
- Enrolment application reprint and printable certificate PDFs
- Statistics: weighted average, graduation forecast, target grade, attempt history, career timeline, and graduation checklist
- Session planner: one proposed sitting per missing exam, with calendar export
- Student services and activation codes
- A browser interface for the same data
- An offline demo that does not contact Delphi

The JSON API only reads from Delphi. The GOMP mirror forwards the browser's requests to GOMP, so changes made in the plan composer are real.

Delphee depends on Delphi's HTML pages. A portal change can break one or more features.

## Requirements

- Go 1.26 or newer
- `pdftohtml` from poppler-utils for reading study-plan PDFs
- Tor Vergata student credentials for live data

You do not need real credentials to use the demo account.

## Run locally

Clone the repository and start the server:

```sh
git clone https://github.com/selfxplanatorium/delphee.git
cd delphee
go run .
```

Go downloads the module dependencies on first run. The browser interface and static assets are embedded in the binary from `web/*.html` and `src/server/static`, so no separate frontend build is required.

Open `http://localhost:7822` and sign in with the demo account:

| Field | Value |
| --- | --- |
| Student ID | `0000000` |
| Password | `demo` |

The demo uses sample data and blocks outbound requests. It is suitable for UI work and manual testing, but it does not reproduce every response from a live Delphi account.

## Make an API request

Sign in to obtain a bearer token:

```sh
curl -s -X POST http://localhost:7822/session/login \
  -H 'content-type: application/json' \
  -d '{"matricola":"0000000","password":"demo"}'
```

The response has this shape:

```json
{
  "token": "TOKEN",
  "state": "logged_in",
  "matricola": "0000000",
  "since": 0,
  "lastError": null
}
```

Use the returned token on a data endpoint:

```sh
curl -s http://localhost:7822/anagrafica \
  -H 'Authorization: Bearer TOKEN'
```

See the [API reference](docs/api.md) for all routes, parameters, and common errors.

## Configuration

Delphee reads these optional environment variables at startup:

| Variable | Default | Purpose |
| --- | --- | --- |
| `DELPHI_BASE_URL` | `https://delphi.uniroma2.it` | Delphi base URL |
| `PORT` | `7822` | HTTP server port |
| `LOG_LEVEL` | `info` | Log level |
| `NODE_ENV` | `development` | Runtime mode and log formatting; kept for compatibility with the previous Node runtime |

The server also loads a local `.env` file when present. Student credentials are not configuration values. Clients submit them to `POST /session/login`.

## Develop and test

Use the Go toolchain for normal development:

```sh
go run .
go vet ./...
go test -race ./...
go build -o delphee .
./delphee
```

The tests use anonymized HTML fixtures from Delphi under `tests/fixtures`. They do not need a live student account.

Node.js is not required to run, build, or test the service. The optional Playwright screenshot scripts under `scripts/*.mjs` use Node.js and the optional `playwright-core` dev dependency.

## Docker status

The repository contains a multi-stage `Dockerfile` and a Compose configuration for a service bound to `127.0.0.1:7821`. The build stage uses Go 1.26 and builds a static binary with the embedded web assets. The runtime stage runs as a non-root user on Alpine, includes CA certificates and poppler-utils (`pdftohtml`), defines a healthcheck, and contains no Node.js runtime.

See [operations and deployment](docs/operations.md) before using the service outside local development.

## Documentation

- [API reference](docs/api.md)
- [Architecture](docs/architecture.md)
- [Operations and deployment](docs/operations.md)
- [UI design notes](DESIGN.md)
- [Documentation index](DOCS.md)

## Security and privacy

Sessions, credentials, and cached student data are held in process memory. The cache is scoped to each session. An idle session becomes eligible for removal after 30 minutes, and the cleanup task runs every 5 minutes. Logout and process shutdown also remove session state.

A bearer token grants access to that student's Delphee session. Do not log it or send it over an unencrypted connection. The server does not provide TLS, shared storage, or a hardened public edge.

The application avoids logging credentials, cookies, tokens, and authorization headers. Upstream error messages can still contain unexpected content, so treat logs as potentially sensitive and configure their storage and retention accordingly.

Read the [architecture](docs/architecture.md) and [operations guide](docs/operations.md) for the complete behavior and deployment limits.

## Project status

Delphee is a personal, unofficial project. It relies on a university system that the maintainer does not control. Use it at your own risk, review the code before providing credentials, and expect maintenance when Delphi changes.

## License

Delphee is available under the [MIT License](LICENSE).
