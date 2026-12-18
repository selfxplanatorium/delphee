package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"github.com/selfxplanatorium/delphee/internal/portal"
)

const VERSION = "0.1.0"

const maxJSONBody = 32 << 10

type appConfig struct {
	BaseURL    string
	Port       int
	LogLevel   string
	NodeEnv    string
	Production bool
}

func envDefault(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func loadConfig() (appConfig, error) {
	var issues []string

	rawBase := envDefault("DELPHI_BASE_URL", "https://delphi.uniroma2.it")
	baseURL := strings.TrimRight(rawBase, "/")
	u, err := url.Parse(baseURL)
	if err != nil || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "http" && u.Scheme != "https") {
		issues = append(issues, "  - DELPHI_BASE_URL: must be a valid http(s) URL")
	}

	rawPort := envDefault("PORT", "7822")
	port, err := strconv.Atoi(strings.TrimSpace(rawPort))
	if err != nil || port <= 0 || port > 65535 {
		issues = append(issues, "  - PORT: must be a positive integer")
	}

	logLevel := envDefault("LOG_LEVEL", "info")
	switch logLevel {
	case "trace", "debug", "info", "warn", "error", "fatal":
	default:
		issues = append(issues, "  - LOG_LEVEL: must be trace, debug, info, warn, error, or fatal")
	}

	nodeEnv := envDefault("NODE_ENV", "development")

	if len(issues) > 0 {
		return appConfig{}, errors.New(strings.Join(issues, "\n"))
	}
	return appConfig{
		BaseURL:    baseURL,
		Port:       port,
		LogLevel:   logLevel,
		NodeEnv:    nodeEnv,
		Production: nodeEnv == "production",
	}, nil
}

func isSensitiveLogKey(key string) bool {
	switch strings.ToLower(key) {
	case "password", "matricola", "token", "authorization", "cookie", "cookies",
		"dw_token", "credentials", "secret":
		return true
	default:
		return false
	}
}

func redactAttr(_ []string, a slog.Attr) slog.Attr {
	if isSensitiveLogKey(a.Key) {
		return slog.String(a.Key, "[redacted]")
	}
	return a
}

func newLogger(level string, production bool) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "trace", "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error", "fatal":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{
		Level:       lvl,
		ReplaceAttr: redactAttr,
	}
	if production {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

// statusWriter records the response status for request logging and prevents a
// second error body from being written after headers were sent.
type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.status = code
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func responseWritten(w http.ResponseWriter) bool {
	if sw, ok := w.(*statusWriter); ok {
		return sw.wrote
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func newNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(b)
}

func setSecurityHeaders(w http.ResponseWriter, nonce string, production bool) {
	h := w.Header()
	h.Set("Content-Security-Policy", strings.Join([]string{
		"default-src 'self'",
		"script-src 'self' 'nonce-" + nonce + "'",
		"style-src 'self' https://fonts.googleapis.com",
		"font-src https://fonts.gstatic.com",
		"img-src 'self' data:",
		"connect-src 'self'",
		"frame-ancestors 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"object-src 'none'",
	}, "; "))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	if production {
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
}

var (
	bearerRe    = regexp.MustCompile(`^Bearer (.+)$`)
	cookieTokRe = regexp.MustCompile(`(?:^|;\s*)dw_token=([^;]+)`)
)

func bearerToken(r *http.Request) string {
	if m := bearerRe.FindStringSubmatch(r.Header.Get("Authorization")); m != nil {
		return strings.TrimSpace(m[1])
	}
	if m := cookieTokRe.FindStringSubmatch(r.Header.Get("Cookie")); m != nil {
		v := strings.TrimSpace(m[1])
		if decoded, err := url.PathUnescape(v); err == nil {
			return decoded
		}
		return v
	}
	return ""
}

func loggedOut() M {
	return M{
		"state":     "logged_out",
		"matricola": nil,
		"since":     nil,
		"lastError": nil,
	}
}

func safeErrText(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

func (s *server) failUpstream(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusServiceUnavailable
	code := "delphi_unavailable"
	if errors.Is(err, portal.ErrCredentials) {
		status = http.StatusUnauthorized
		code = "invalid_credentials"
	}
	s.logger.Warn("delphi request failed",
		"route", r.URL.Path,
		"method", r.Method,
		"status", status,
		"error", safeErrText(err),
	)
	if responseWritten(w) {
		return
	}
	writeJSON(w, status, M{"error": code})
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	var body struct {
		Matricola string `json:"matricola"`
		Password  string `json:"password"`
	}
	raw, err := io.ReadAll(r.Body)
	if err == nil && len(raw) > 0 {
		err = json.Unmarshal(raw, &body)
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, M{"error": "payload_too_large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, M{"error": "invalid_json"})
		return
	}

	now := time.Now().UnixMilli()
	allowed, retryAfterMs := s.limiter.allow(body.Matricola, now)
	if !allowed {
		retryAfterSec := (retryAfterMs + 999) / 1000
		w.Header().Set("Retry-After", strconv.FormatInt(retryAfterSec, 10))
		writeJSON(w, http.StatusTooManyRequests, M{
			"error":        "rate_limited",
			"retryAfterMs": retryAfterMs,
		})
		return
	}
	if body.Matricola == "" || body.Password == "" {
		writeJSON(w, http.StatusBadRequest, M{"error": "missing_credentials"})
		return
	}

	token, sess, err := s.login(r.Context(), body.Matricola, body.Password)
	if err != nil {
		s.failUpstream(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "dw_token",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.production,
	})
	info := sess.info()
	info["token"] = token
	writeJSON(w, http.StatusOK, info)
}

func (s *server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	sess := s.get(bearerToken(r))
	if sess == nil {
		writeJSON(w, http.StatusOK, loggedOut())
		return
	}
	writeJSON(w, http.StatusOK, sess.info())
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	s.logout(bearerToken(r))
	http.SetCookie(w, &http.Cookie{
		Name:     "dw_token",
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.production,
	})
	writeJSON(w, http.StatusOK, loggedOut())
}

func (s *server) handleProtected(w http.ResponseWriter, r *http.Request) {
	sess := s.get(bearerToken(r))
	if sess == nil {
		writeJSON(w, http.StatusUnauthorized, M{"error": "no_session"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx, cancel := sess.requestContext(r.Context())
	defer cancel()
	if err := sess.acquire(ctx); err != nil {
		if sess.isClosed() {
			writeJSON(w, http.StatusUnauthorized, M{"error": "no_session"})
		}
		return
	}
	defer sess.release()
	if sess.isClosed() {
		writeJSON(w, http.StatusUnauthorized, M{"error": "no_session"})
		return
	}
	a := &api{ctx: ctx, s: sess, now: time.Now().UTC()}
	if err := a.serve(w, r.WithContext(ctx)); err != nil {
		if sess.isClosed() {
			if !responseWritten(w) {
				writeJSON(w, http.StatusUnauthorized, M{"error": "no_session"})
			}
			return
		}
		if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
			return
		}
		s.failUpstream(w, r, err)
	}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w}
	nonce := newNonce()
	setSecurityHeaders(sw, nonce, s.production)

	defer func() {
		if rec := recover(); rec != nil {
			s.logger.Error("unhandled panic", "route", r.URL.Path, "method", r.Method)
			if !sw.wrote {
				writeJSON(sw, http.StatusInternalServerError, M{"error": "internal_error"})
			}
		}
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		s.logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"ms", time.Since(start).Milliseconds(),
		)
	}()

	if strings.HasPrefix(r.URL.Path, "/session/") {
		sw.Header().Set("Cache-Control", "no-store")
	}
	switch r.URL.Path {
	case "/health":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(sw, r)
			return
		}
		writeJSON(sw, http.StatusOK, M{"ok": true, "version": VERSION})
		return
	case "/config":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(sw, r)
			return
		}
		writeJSON(sw, http.StatusOK, M{"version": VERSION})
		return
	case "/session/login":
		s.handleLogin(sw, r)
		return
	case "/session/status":
		s.handleStatus(sw, r)
		return
	case "/session/logout":
		s.handleLogout(sw, r)
		return
	}

	if serveWeb(sw, r, nonce) {
		return
	}
	if strings.HasPrefix(r.URL.Path, "/static/") {
		http.NotFound(sw, r)
		return
	}
	s.handleProtected(sw, r)
}

func main() {
	_ = godotenv.Load()

	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Invalid configuration:\n%v\n", err)
		os.Exit(1)
	}

	logger := newLogger(cfg.LogLevel, cfg.Production)
	slog.SetDefault(logger)

	app := newServer(cfg.BaseURL, cfg.Production)
	httpServer := &http.Server{
		Addr:              ":" + strconv.Itoa(cfg.Port),
		Handler:           app,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ln, err := net.Listen("tcp", httpServer.Addr)
	if err != nil {
		logger.Error("listen failed", "error", err)
		app.Close()
		os.Exit(1)
	}
	logger.Info("Delphee listening", "address", ln.Addr().String())

	serveErr := make(chan error, 1)
	go func() {
		err := httpServer.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveErr <- err
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case sig := <-sigCh:
		logger.Info("shutting down", "sig", sig.String())
	case err := <-serveErr:
		if err != nil {
			logger.Error("http server failed", "error", err)
			app.Close()
			os.Exit(1)
		}
		app.Close()
		return
	}

	done := make(chan struct{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(ctx); err != nil {
			_ = httpServer.Close()
		}
		app.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		logger.Warn("forced shutdown")
	}
}
