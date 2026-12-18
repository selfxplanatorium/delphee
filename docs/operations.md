# Operations and deployment

This guide describes the current runtime behavior. It does not claim that Delphee is ready for an unrestricted public deployment.

## Configure the process

All configuration is optional. Invalid values stop the process during startup.

| Variable | Default | Accepted value |
| --- | --- | --- |
| `DELPHI_BASE_URL` | `https://delphi.uniroma2.it` | Valid URL |
| `PORT` | `7822` | Positive integer |
| `LOG_LEVEL` | `info` | `trace`, `debug`, `info`, `warn`, `error`, or `fatal` |
| `NODE_ENV` | `development` | String; `production` selects production log formatting. Kept for compatibility with the previous Node runtime |

When started from the repository, the process loads `.env` if the file exists. Ambient environment variables remain the normal production configuration path.

Do not put student credentials in `.env`. Clients provide them to the login endpoint.

## Run a local process

Install Go 1.26 or newer and `pdftohtml` from poppler-utils, then start the service:

```sh
go run .
```

For the compiled path, build and start the application:

```sh
go build -o delphee .
./delphee
```

The browser interface and static assets are embedded in the binary from `web/*.html` and `src/server/static`, so there is no separate frontend build.

Verify the server:

```sh
curl -fsS http://localhost:7822/health
```

The expected response contains `"ok":true` and the current application version.

## Check a change

Run the static and automated checks:

```sh
go vet ./...
go test -race ./...
go build -o delphee .
```

The test suite uses anonymized Delphi captures under `tests/fixtures`. It checks the parsers, login recovery, session expiry, session-scoped cache behavior, per-token serialization, iCalendar output, insights, and request throttling.

Use the demo account for a browser smoke test:

| Field | Value |
| --- | --- |
| Student ID | `0000000` |
| Password | `demo` |

The demo does not validate the live Delphi login or current portal markup.

## Optional portal captures

For authorized parser debugging, `go run ./cmd/capture` reads `CAPTURE_ACCOUNTS` from the process environment as a JSON array with `tag`, `matricola` and `password` fields. Unlike the server, this command saves raw student pages to `captures/<tag>/` and a request summary to `captures/summary.json`. Keep that directory private and delete captures when finished. Run `go run ./cmd/verify` to print parser counts for local captures tagged `graduated` and `active`.

## Optional browser screenshot scripts

The Playwright scripts under `scripts/*.mjs` are retained for manual visual QA. They require Node.js and the optional `playwright-core` dev dependency. They are not needed to run, build, or test the service, and the Go runtime does not contain Node.js.

Set live credentials only in the environment for a screenshot run, for example `DELPHI_MATRICOLA`, `DELPHI_PASSWORD`, and `CHROMIUM_PATH` if Chromium is not at `/usr/bin/chromium`. Screenshots are written under `shots/`, which is ignored by Git. Do not commit screenshots or raw portal captures that contain personal data.

## Docker status

The supplied image uses a Go 1.26 Alpine build stage and produces a static binary. The runtime stage uses Alpine, runs as an unprivileged user, installs CA certificates and poppler-utils for `pdftohtml`, and defines a health check. It contains no Node.js runtime. The Compose file binds port `7821` to `127.0.0.1`, reads `.env`, defines a health check, and uses Docker's rotating `json-file` logs.

The Go build uses the tracked `go.mod` and `go.sum` files, and the binary embeds `web/*.html`, `src/server/static/*`, and `demo.json`. No npm build step or lockfile is required.

To build and run the Compose service from a clean clone:

```sh
cp .env.example .env
docker compose up -d --build
curl -fsS http://127.0.0.1:7821/health
```

Compose requires a local `.env` file with the runtime configuration shown in `.env.example`.

## Run behind a trusted edge

Delphee listens with plain HTTP on every network interface, not only on `localhost`. Anyone who can reach the host on the port can reach the login endpoint. The Compose file avoids this by binding to `127.0.0.1`. For `go run .` and `./delphee`, restrict the port with a firewall or put the process behind an edge as described below.

For access beyond the local machine, place it behind a service that provides TLS and access controls.

At minimum:

- Terminate HTTPS before traffic reaches Delphee.
- Restrict direct access to the Delphee port.
- Protect bearer tokens from browser history, analytics, and logs.
- Apply a login policy appropriate for the expected number of users.
- Set log access and retention as if upstream excerpts could contain personal data.
- Monitor `401`, `429`, and `5xx` responses without recording credentials or tokens.

Each process allows five login attempts per student ID in a rolling minute. It is not a replacement for an edge rate limiter.

## Plan process topology

Sessions and cached responses exist only in process memory. Each session owns its cache, and a per-token workflow lock serializes upstream work for that session. A request sent to another replica cannot use the first replica's token.

Use one process for the current implementation. If you add replicas, provide sticky routing or a shared session design first. Restarting the process signs out every user and clears all cached data.

The server handles `SIGINT` and `SIGTERM`. It stops accepting connections, closes user HTTP clients, clears the cache, and exits. A forced exit follows after 5 seconds if graceful shutdown does not complete.

## Manage logs

Development mode writes human-readable logs. Production mode writes structured JSON to standard output. `NODE_ENV=production` selects the structured production format and is kept for compatibility with earlier deployments.

Credentials, cookies, tokens, and authorization headers are not logged. The failure logger also records the route, status, and a short upstream error description. Since upstream text can be unpredictable, avoid broad log access and use a short retention period.

The Compose file rotates logs after 10 MB and keeps three files. Those files live in Docker-managed storage, so the deployment is not literally free of data at rest.

## Monitor health

Use `GET /health` for a process-level liveness check. It confirms that the Go HTTP server is serving requests, but it does not contact Delphi or GOMP.

A successful health response does not prove that login, parsing, PDFs, or study-plan access currently work. Verify those paths with an authorized live account when a release depends on them.
