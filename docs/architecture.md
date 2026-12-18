# Architecture

Delphee sits between a client and the Delphi student portal. It keeps one upstream session for each logged-in student and converts selected HTML pages into typed JSON responses.

## Request flow

1. A client sends a student ID and password to `POST /session/login`.
2. Delphee creates a dedicated HTTP client, cookie jar, and session-scoped cache for that student.
3. A successful login creates a random 32-byte bearer token.
4. The client sends that token with later requests.
5. Delphee loads a valid cached value from the session cache or fetches the required Delphi page.
6. A parser in `internal/parse` converts the HTML into the JSON response shape.
7. Delphee returns JSON and stores eligible data in the session cache.

The browser interface is served from embedded `web/*.html` pages and `src/server/static` assets. It uses the same API. For full portal pages, it uses the authenticated `/totem/*` pass-through route.

## Main components

| Component | Responsibility |
| --- | --- |
| `main.go` | Loads configuration, creates shared services, registers routes, starts the Go HTTP server, and handles graceful shutdown |
| `sessions.go` | Creates, finds, expires, and closes sessions; owns the session-scoped cache and per-token serialized workflow lock |
| `api.go` | Connects data routes, cache policy, upstream pages, and parsers |
| `live.go` | Live Delphi page fetchers and individual portal data handlers |
| `documents.go` | PDF and document responses for study plans, enrolment applications, receipts, and certificates |
| `derived.go` | Responses assembled from several cached sources, such as insights, the booking dossier, and the session planner |
| `mirror.go` | Same-origin `/totem/*` proxy and GOMP mirror |
| `plan.go` | GOMP study-plan listing, SSO opening, plan PDF download, and `pdftohtml` integration |
| `ics.go` | Writes iCalendar files for bookings and planned sittings |
| `demo.go` | Offline demo account backed by embedded `demo.json` |
| `web.go` | Embeds and serves `web/*.html`, `src/server/static/*`, and the application shell |
| `web/*.html` | HTML templates for the interface, privacy page, and project page |
| `internal/parse` | HTML parsers for Delphi pages and the study-plan PDF text parser |
| `internal/portal` | Delphi HTTP client, cookie jar, login and re-login, retries, throttle, and GOMP client |
| `internal/insights` | Pure career statistics and exam-session planning functions |
| `src/server/static/*` | Browser interface CSS, JavaScript, SVG marks, and textures, embedded into the binary |

## Sessions

Each session has its own `portal.Client`, cookie jar, and cache. Users do not share Delphi cookies.

The session keeps the submitted credentials in memory so it can sign in again when Delphi returns an expired session. It never writes them through a project storage layer. The session registry removes an idle session after it has passed the 30-minute idle threshold. Its cleanup task runs every 5 minutes, so actual removal can happen later than the threshold.

Logout removes the registry entry, closes its HTTP client and GOMP session, clears its cookies, and drops its cache. A process restart removes all sessions and cache entries.

A per-token workflow lock serializes upstream work for one session. Concurrent requests for the same token do not interleave Delphi requests, cookie updates, re-login, or GOMP session use. Different tokens proceed independently.

The token is generated from 32 random bytes and encoded with base64url. Delphee does not provide token refresh, account roles, or a second authentication layer.

The mirror opens a GOMP session on first use. Plan listings and PDF downloads use separate short-lived GOMP sessions. It is closed on logout and idle eviction, like the Delphi session.

## Cache behavior

The cache belongs to the session, so an account can only read cached data created by its own session. Login, logout, idle eviction, and process shutdown remove the session's cached entries.

| Data | Lifetime |
| --- | --- |
| Academic record | No time expiry |
| Student profile | 24 hours |
| Study plan, including the exams read from its PDF | 24 hours |
| Student services | 24 hours |
| Certificates | 1 hour |
| ISEE authorization | 1 hour |
| Courses open for enrolment | 1 hour |
| Course syllabus | 24 hours |
| Fees | 1 hour |
| Exam sessions | 5 minutes |
| Open records | 5 minutes |
| Pending exams | 5 minutes |
| Exam bookings | 5 minutes |

"No time expiry" applies only while the session and process remain alive.

Each session caches up to 128 entries. Expired entries remain available until replacement, eviction or session removal. If a live refresh fails, Delphee can return the expired value with `X-Cache-Stale: true`. It does not use stale data when Delphi reports invalid credentials.

## Upstream access

Normal Delphi requests have a minimum 1.2-second dispatch gap for each user session. Retryable network failures receive up to three attempts, with delays of 1 second and 4 seconds between attempts.

The login handshake also receives up to three attempts. Its retry delays are 500 milliseconds and 2 seconds. An explicit invalid-credentials response stops retries.

The client follows up to five redirects and carries the session cookies through each hop. It decodes Delphi HTML according to the response charset, including pages served as Latin-1, because the portal does not consistently serve UTF-8.

If an authenticated data request returns the login page, the session signs in again and repeats that operation once.

Some Delphi pages redirect to a dashboard that breaks the session once it is followed. `/anagrafica` therefore reads that redirect without following it, and parses the dashboard only when Delphi serves it directly. Following the redirect made every later page answer `500` until the next login.

The `/totem/*` browser proxy behaves differently. It sends one request without the normal delay or retry path, keeps redirects visible to the browser, and does not rewrite HTML.

## GOMP study plans

The study-plan route follows Delphi's single sign-on redirect to GOMP and reads the plan list. The browser can also use GOMP itself through the GOMP mirror described in the [API reference](api.md#gomp-mirror). The mirror keeps one GOMP session on the user's `Session` and closes it on logout. `/piano/pdf` opens a new GOMP session and downloads one plan, which GOMP serves only as a PDF. Delphee does not automate the GOMP plan editor. GOMP refuses graduated students, so their plan list is empty. If this bridge fails, `/piano` returns an empty result with a URL that the browser can open.

## Study-plan PDF

GOMP serves a study plan only as a PDF, so `plan.go` passes the PDF bytes to `pdftohtml` from poppler-utils on standard input and reads its XML/text output from standard output. Parsing happens in `internal/parse`: the parser extracts the positioned text items of each page and turns those items into exams. No temporary PDF file is written.

The parser uses the layout of the plans seen so far. Titles and body text are 9–10 point, the header and footer are larger or smaller, and the columns sit at fixed horizontal positions. A change to GOMP's PDF layout can make the parser return fewer exams, or none. In that case `/piano` still returns the plan list and an empty `esami`.

The test fixture `tests/fixtures/pianoPdf.items.json` holds the text items of a real plan with the student's name and identifiers removed from the header and footer.

## Analysis modules

`internal/insights` holds pure functions with no I/O. The API collects the inputs from the session cache, and the modules compute the results:

- Career statistics compute the weighted average the way Delphi does (passed exams graded in thirtieths, partial results excluded, "30 e lode" counted as 30), and check it against both test accounts. The academic year starts on 1 November. Exams are joined across sources by their code. Bookings are linked to outcomes through the record number.
- The graduation forecast uses the plan's highest year as the normal course length. Without a plan, it uses the course type: 3 years for a bachelor's degree, 2 for a master's, 5 for a single-cycle degree. The pace is the CFU earned in the last 365 days, or the average since enrolment when there is none. Projections are estimates from that pace, not Delphi's own figures.
- The session planner is greedy. Booked exams are fixed first, then exams with the fewest sittings, then the heaviest. A sitting is kept at least 5 days from every other chosen sitting for exams of 12 CFU or more, 4 days for 9 CFU, and 3 days otherwise. The larger of the two exams' values applies. If no sitting fits, the planner takes the one farthest from the others and marks it `ravvicinato`.
- `ics.go` writes RFC 5545 calendars. Times are in Europe/Rome, with an explicit `VTIMEZONE`, and lines are folded at 75 octets.

## Data and logs

The application does not use a database or write sessions and cache entries to project files. This reduces stored data but does not remove the need to protect the process, memory, network, and logs.

The application avoids logging credentials, cookies, tokens, and authorization headers. The portal client reports failures without including response bodies or query strings.

Container and service managers can persist standard output even when the application itself does not open a log file. The supplied Compose configuration uses Docker's `json-file` logging driver.

## Known limits

- Parsers depend on Delphi's current HTML structure.
- Delphi and GOMP behavior differs by account type and academic state.
- Some best-effort routes return an empty result when the upstream flow fails.
- Sessions and cache entries are local to one process. Multiple replicas do not share them.
- The login limiter allows five attempts per student ID per minute in each process.
- The server does not terminate TLS.
- The demo blocks upstream requests and is not a complete substitute for live verification.
- The course list reads only the first results page of Delphi.
- Study-plan PDF parsing requires `pdftohtml` from poppler-utils in `PATH`. The Docker image includes it.
- Booking, enrolment, and degree-application actions are not implemented. The reads around them are.
- The planner depends on the calendars Delphi has published. Before a session opens it proposes nothing.
- The graduation forecast and the target-grade figures are estimates. They do not replace the rules of the degree programme.

Use the [API reference](api.md) for the public interface and [operations and deployment](operations.md) for runtime guidance.
