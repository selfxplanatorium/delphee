# ---- build ----
FROM golang:1.26-alpine AS build

WORKDIR /src

# Module metadata first so dependency downloads are cached across source edits.
COPY go.mod go.sum ./
RUN go mod download

# The Go binary embeds web/*.html, src/server/static/*, and demo.json.
COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/delphee .

# ---- runtime ----
FROM alpine:3.22

# ca-certificates is required for HTTPS to Delphi and GOMP. poppler-utils
# supplies pdftohtml, which reads GOMP study-plan PDFs from stdin.
RUN apk add --no-cache ca-certificates poppler-utils \
 && addgroup -S app && adduser -S app -G app

WORKDIR /app

COPY --from=build --chown=app:app /out/delphee /app/delphee

USER app

# No volume, no data dir: all cache + session state is RAM-only (no PII at rest).
ENV NODE_ENV=production \
    PORT=3000

EXPOSE 3000

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- "http://127.0.0.1:${PORT}/health" >/dev/null || exit 1

CMD ["/app/delphee"]
