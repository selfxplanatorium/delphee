package main

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Black-box integration tests for the HTTP server built by newServer. The
// upstream base is a local httptest server that records any contact: every
// request below uses the offline demo account, so upstream hits must stay zero.

type bbEnv struct {
	srv  *server
	hits *atomic.Int64
}

func bbNewEnv(t *testing.T, production bool) *bbEnv {
	t.Helper()
	var hits atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "unexpected upstream request: "+r.Method+" "+r.URL.RequestURI(), http.StatusInternalServerError)
	}))
	srv := newServer(upstream.URL, production)
	t.Cleanup(func() {
		srv.Close()
		if n := hits.Load(); n != 0 {
			t.Errorf("demo server contacted upstream %d time(s)", n)
		}
		upstream.Close()
	})
	return &bbEnv{srv: srv, hits: &hits}
}

type bbReq struct {
	token       string
	cookieToken string
	rawCookie   string
	body        []byte
	contentType string
	headers     map[string]string
}

func bbDo(t *testing.T, srv http.Handler, method, target string, opts bbReq) (*http.Response, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(opts.body))
	if opts.contentType != "" {
		req.Header.Set("Content-Type", opts.contentType)
	}
	if opts.token != "" {
		req.Header.Set("Authorization", "Bearer "+opts.token)
	}
	if opts.rawCookie != "" {
		req.Header.Set("Cookie", opts.rawCookie)
	} else if opts.cookieToken != "" {
		req.Header.Set("Cookie", "theme=dark; dw_token="+opts.cookieToken+"; other=1")
	}
	for k, v := range opts.headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	res := rec.Result()
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		t.Fatalf("read response body for %s %s: %v", method, target, err)
	}
	return res, body
}

func bbDecode(t *testing.T, res *http.Response, body []byte, out any) {
	t.Helper()
	if ct := strings.ToLower(res.Header.Get("Content-Type")); !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want JSON; body=%s", ct, body)
	}
	if len(body) == 0 {
		t.Fatal("empty JSON body")
	}
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("decode JSON: %v; body=%s", err, body)
	}
}

func bbExpectStatus(t *testing.T, res *http.Response, body []byte, want int) {
	t.Helper()
	if res.StatusCode != want {
		t.Fatalf("status = %d, want %d; body=%s", res.StatusCode, want, body)
	}
}

func bbExpectJSONError(t *testing.T, res *http.Response, body []byte, status int, code string) {
	t.Helper()
	bbExpectStatus(t, res, body, status)
	var got struct {
		Error string `json:"error"`
	}
	bbDecode(t, res, body, &got)
	if got.Error != code {
		t.Fatalf("error = %q, want %q; body=%s", got.Error, code, body)
	}
}

func bbGetJSON(t *testing.T, srv http.Handler, target, token string, out any) *http.Response {
	t.Helper()
	res, body := bbDo(t, srv, http.MethodGet, target, bbReq{token: token})
	bbExpectStatus(t, res, body, http.StatusOK)
	bbDecode(t, res, body, out)
	return res
}

func bbURL(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

type bbSessionInfo struct {
	State     string  `json:"state"`
	Matricola *string `json:"matricola"`
	Since     *int64  `json:"since"`
	LastError *string `json:"lastError"`
}

func bbLoginDemo(t *testing.T, srv *server) (string, *http.Cookie) {
	t.Helper()
	body := []byte(`{"matricola":"0000000","password":"demo"}`)
	res, raw := bbDo(t, srv, http.MethodPost, "/session/login", bbReq{
		body:        body,
		contentType: "application/json",
	})
	bbExpectStatus(t, res, raw, http.StatusOK)
	var got struct {
		Token     string  `json:"token"`
		State     string  `json:"state"`
		Matricola *string `json:"matricola"`
		Since     *int64  `json:"since"`
		LastError *string `json:"lastError"`
	}
	bbDecode(t, res, raw, &got)
	if len(got.Token) < 20 {
		t.Fatalf("token = %q, want an opaque token of at least 20 chars", got.Token)
	}
	if got.State != "logged_in" {
		t.Fatalf("login state = %q, want logged_in", got.State)
	}
	if got.Matricola == nil || *got.Matricola != "0000000" {
		t.Fatalf("login matricola = %v, want 0000000", got.Matricola)
	}
	if got.Since == nil || *got.Since <= 0 {
		t.Fatalf("login since = %v, want positive timestamp", got.Since)
	}
	if got.LastError != nil {
		t.Fatalf("login lastError = %v, want null", *got.LastError)
	}
	var cookie *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "dw_token" {
			cookie = c
			break
		}
	}
	if cookie == nil {
		t.Fatal("login did not set dw_token cookie")
	}
	if cookie.Value != got.Token {
		t.Fatalf("dw_token cookie = %q, want token %q", cookie.Value, got.Token)
	}
	if !cookie.HttpOnly {
		t.Fatal("dw_token cookie is not HttpOnly")
	}
	if cookie.Path != "/" {
		t.Fatalf("dw_token cookie path = %q, want /", cookie.Path)
	}
	if cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("dw_token SameSite = %v, want Strict", cookie.SameSite)
	}
	return got.Token, cookie
}

func bbTodayUTC() string {
	return time.Now().UTC().Format("2006-01-02")
}

func bbParseDate(t *testing.T, name, value string) time.Time {
	t.Helper()
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(value) {
		t.Fatalf("%s = %q, want ISO date", name, value)
	}
	d, err := time.Parse("2006-01-02", value)
	if err != nil {
		t.Fatalf("%s = %q: %v", name, value, err)
	}
	return d
}

func bbExpectDateInDays(t *testing.T, name, value string, days int) {
	t.Helper()
	got := bbParseDate(t, name, value)
	now := time.Now().UTC()
	want := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, days)
	if diff := got.Sub(want); diff < -25*time.Hour || diff > 25*time.Hour {
		t.Fatalf("%s = %q, want within 1 day of %s (%+d days)", name, value, want.Format("2006-01-02"), days)
	}
}

func bbCheckHTMLNonce(t *testing.T, res *http.Response, body []byte) string {
	t.Helper()
	csp := res.Header.Get("Content-Security-Policy")
	if csp == "" {
		t.Fatal("missing Content-Security-Policy header")
	}
	m := regexp.MustCompile(`script-src[^;]*'nonce-([^']+)'`).FindStringSubmatch(csp)
	if m == nil {
		t.Fatalf("CSP has no script-src nonce: %q", csp)
	}
	nonce := m[1]
	if len(nonce) < 16 {
		t.Fatalf("CSP nonce %q is too short", nonce)
	}
	if !strings.Contains(csp, "default-src 'self'") ||
		!strings.Contains(csp, "frame-ancestors 'none'") ||
		!strings.Contains(csp, "object-src 'none'") ||
		!strings.Contains(csp, "base-uri 'none'") {
		t.Fatalf("CSP missing expected directives: %q", csp)
	}
	if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := res.Header.Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("Referrer-Policy = %q, want same-origin", got)
	}
	bodyText := string(body)
	if strings.Contains(bodyText, "{{NONCE}}") || strings.Contains(bodyText, "{{VERSION}}") {
		t.Fatal("HTML contains unresolved template placeholder")
	}
	matches := regexp.MustCompile(`<script[^>]*\bnonce="([^"]+)"`).FindAllStringSubmatch(bodyText, -1)
	if len(matches) == 0 {
		t.Fatal("HTML has no nonce-bearing script tag")
	}
	for _, sm := range matches {
		if sm[1] != nonce {
			t.Fatalf("script nonce %q != CSP nonce %q", sm[1], nonce)
		}
	}
	return nonce
}

func bbHasTag(t *testing.T, body []byte, tag string) {
	t.Helper()
	if !bytes.Contains(body, []byte(tag)) {
		t.Fatalf("response body missing %q", tag)
	}
}

func bbHasNoTag(t *testing.T, body []byte, tag string) {
	t.Helper()
	if bytes.Contains(body, []byte(tag)) {
		t.Fatalf("response body unexpectedly contains %q", tag)
	}
}

func TestPublicRoutesAndEmbeddedAssets(t *testing.T) {
	env := bbNewEnv(t, false)
	srv := env.srv

	var health struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	res, body := bbDo(t, srv, http.MethodGet, "/health", bbReq{})
	bbExpectStatus(t, res, body, http.StatusOK)
	bbDecode(t, res, body, &health)
	if !health.OK || health.Version == "" {
		t.Fatalf("health = %+v", health)
	}
	if got := res.Header.Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("development server advertised HSTS: %q", got)
	}

	var cfg struct {
		Version string `json:"version"`
	}
	res, body = bbDo(t, srv, http.MethodGet, "/config", bbReq{})
	bbExpectStatus(t, res, body, http.StatusOK)
	bbDecode(t, res, body, &cfg)
	if cfg.Version != health.Version {
		t.Fatalf("config version %q != health version %q", cfg.Version, health.Version)
	}

	htmlRoutes := []struct {
		path     string
		markers  []string
		scripts  int
		minNonce string
	}{
		{"/", []string{"data-login-form", "data-login-submit", "data-app", "/static/app.js", "/static/styles.css"}, 1, ""},
		{"/privacy", []string{"Informativa sulla privacy", "Privacy"}, 2, ""},
		{"/progetto", []string{"Sul progetto", `href="/privacy"`}, 2, ""},
	}
	for _, tc := range htmlRoutes {
		t.Run("html "+tc.path, func(t *testing.T) {
			res, body := bbDo(t, srv, http.MethodGet, tc.path, bbReq{})
			bbExpectStatus(t, res, body, http.StatusOK)
			if ct := res.Header.Get("Content-Type"); !strings.Contains(strings.ToLower(ct), "text/html") {
				t.Fatalf("Content-Type = %q, want HTML", ct)
			}
			bbCheckHTMLNonce(t, res, body)
			for _, marker := range tc.markers {
				bbHasTag(t, body, marker)
			}
			_ = tc.scripts
		})
	}

	assets := []struct {
		path string
		ct   string
		tags []string
	}{
		{"/static/styles.css", "text/css", []string{":root", ".login-page"}},
		{"/static/app.js", "text/javascript", []string{"/session/login", "data-login-form"}},
		{"/static/delphee-mark.svg", "image/svg+xml", []string{"<svg"}},
		{"/static/unilogo.svg", "image/svg+xml", []string{"<svg"}},
	}
	for _, tc := range assets {
		t.Run("asset "+tc.path, func(t *testing.T) {
			res, body := bbDo(t, srv, http.MethodGet, tc.path, bbReq{})
			bbExpectStatus(t, res, body, http.StatusOK)
			if ct := strings.ToLower(res.Header.Get("Content-Type")); !strings.Contains(ct, tc.ct) {
				t.Fatalf("Content-Type = %q, want %q", ct, tc.ct)
			}
			if len(body) < 100 {
				t.Fatalf("asset %s is suspiciously small (%d bytes)", tc.path, len(body))
			}
			for _, tag := range tc.tags {
				bbHasTag(t, body, tag)
			}
		})
	}
	t.Run("asset /static/film-grain.png", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodGet, "/static/film-grain.png", bbReq{})
		bbExpectStatus(t, res, body, http.StatusOK)
		if ct := strings.ToLower(res.Header.Get("Content-Type")); !strings.Contains(ct, "image/png") {
			t.Fatalf("Content-Type = %q, want image/png", ct)
		}
		if !bytes.HasPrefix(body, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
			t.Fatal("film-grain.png does not have a PNG signature")
		}
	})
}

func TestProductionHeadersNonceAndCookies(t *testing.T) {
	env := bbNewEnv(t, true)
	srv := env.srv

	nonceSet := map[string]bool{}
	for _, path := range []string{"/", "/privacy", "/progetto"} {
		res, body := bbDo(t, srv, http.MethodGet, path, bbReq{})
		bbExpectStatus(t, res, body, http.StatusOK)
		nonce := bbCheckHTMLNonce(t, res, body)
		if nonceSet[nonce] {
			t.Fatalf("nonce reused across responses: %q", nonce)
		}
		nonceSet[nonce] = true
		hsts := res.Header.Get("Strict-Transport-Security")
		if !strings.Contains(hsts, "max-age=31536000") || !strings.Contains(hsts, "includeSubDomains") {
			t.Fatalf("production HSTS = %q", hsts)
		}
	}

	// JSON and static responses still carry the global security headers.
	for _, path := range []string{"/health", "/static/app.js"} {
		res, body := bbDo(t, srv, http.MethodGet, path, bbReq{})
		bbExpectStatus(t, res, body, http.StatusOK)
		if res.Header.Get("Content-Security-Policy") == "" {
			t.Fatalf("%s missing CSP", path)
		}
		if res.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s missing nosniff header", path)
		}
		if res.Header.Get("Strict-Transport-Security") == "" {
			t.Fatalf("%s missing HSTS", path)
		}
	}

	_, cookie := bbLoginDemo(t, srv)
	if !cookie.Secure {
		t.Fatal("production login cookie must be Secure")
	}
}

func TestLoginStatusLogoutAndTokenPrecedence(t *testing.T) {
	env := bbNewEnv(t, false)
	srv := env.srv

	// Logged-out status is 200 with the null fields, not 401.
	var status bbSessionInfo
	res, body := bbDo(t, srv, http.MethodGet, "/session/status", bbReq{})
	bbExpectStatus(t, res, body, http.StatusOK)
	bbDecode(t, res, body, &status)
	if status.State != "logged_out" || status.Matricola != nil || status.Since != nil || status.LastError != nil {
		t.Fatalf("logged-out status = %+v", status)
	}

	token1, cookie1 := bbLoginDemo(t, srv)
	if cookie1.Secure {
		t.Fatal("development login cookie must not be Secure")
	}
	token2, _ := bbLoginDemo(t, srv)
	if token1 == token2 {
		t.Fatal("two logins returned the same token")
	}

	// Bearer header status.
	status = bbSessionInfo{}
	bbGetJSON(t, srv, "/session/status", token1, &status)
	if status.State != "logged_in" || status.Matricola == nil || *status.Matricola != "0000000" || status.Since == nil || status.LastError != nil {
		t.Fatalf("bearer status = %+v", status)
	}

	// Cookie status (no Authorization header).
	status = bbSessionInfo{}
	res, body = bbDo(t, srv, http.MethodGet, "/session/status", bbReq{cookieToken: token1})
	bbExpectStatus(t, res, body, http.StatusOK)
	bbDecode(t, res, body, &status)
	if status.State != "logged_in" || status.Matricola == nil || *status.Matricola != "0000000" {
		t.Fatalf("cookie status = %+v", status)
	}

	// Unknown bearer token is logged out, still 200.
	status = bbSessionInfo{}
	bbGetJSON(t, srv, "/session/status", "unknown-token", &status)
	if status.State != "logged_out" || status.Matricola != nil {
		t.Fatalf("unknown-token status = %+v", status)
	}

	// Cookie-authenticated data route (no Authorization header).
	var anagrafica struct {
		Matricola string `json:"matricola"`
		Cognome   string `json:"cognome"`
	}
	res, body = bbDo(t, srv, http.MethodGet, "/anagrafica", bbReq{cookieToken: token1})
	bbExpectStatus(t, res, body, http.StatusOK)
	bbDecode(t, res, body, &anagrafica)
	if anagrafica.Matricola != "0000000" || anagrafica.Cognome != "Rossi" {
		t.Fatalf("cookie /anagrafica = %+v", anagrafica)
	}

	// Bearer takes precedence over the cookie: logout with bearer token1 and
	// cookie token2 must invalidate token1 while leaving token2 alive.
	res, body = bbDo(t, srv, http.MethodPost, "/session/logout", bbReq{
		token:       token1,
		cookieToken: token2,
	})
	bbExpectStatus(t, res, body, http.StatusOK)
	var loggedOut bbSessionInfo
	bbDecode(t, res, body, &loggedOut)
	if loggedOut.State != "logged_out" || loggedOut.Matricola != nil || loggedOut.Since != nil || loggedOut.LastError != nil {
		t.Fatalf("logout body = %+v", loggedOut)
	}
	var cleared *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "dw_token" {
			cleared = c
		}
	}
	if cleared == nil {
		t.Fatal("logout did not clear dw_token cookie")
	}
	if cleared.Value != "" {
		t.Fatalf("cleared cookie value = %q, want empty", cleared.Value)
	}
	if !(cleared.MaxAge < 0 || (!cleared.Expires.IsZero() && cleared.Expires.Before(time.Now()))) {
		t.Fatalf("logout cookie is not expired: MaxAge=%d Expires=%v", cleared.MaxAge, cleared.Expires)
	}
	if cleared.Path != "/" {
		t.Fatalf("cleared cookie path = %q, want /", cleared.Path)
	}

	// Token1 is dead; token2 is still alive.
	status = bbSessionInfo{}
	bbGetJSON(t, srv, "/session/status", token1, &status)
	if status.State != "logged_out" {
		t.Fatalf("bearer token1 survived logout: %+v", status)
	}
	status = bbSessionInfo{}
	res, body = bbDo(t, srv, http.MethodGet, "/session/status", bbReq{cookieToken: token2})
	bbExpectStatus(t, res, body, http.StatusOK)
	bbDecode(t, res, body, &status)
	if status.State != "logged_in" {
		t.Fatalf("cookie token2 was invalidated by bearer logout: %+v", status)
	}

	// Cookie-only logout invalidates token2 (the old bug read only Authorization).
	res, body = bbDo(t, srv, http.MethodPost, "/session/logout", bbReq{cookieToken: token2})
	bbExpectStatus(t, res, body, http.StatusOK)
	status = bbSessionInfo{}
	bbGetJSON(t, srv, "/session/status", token2, &status)
	if status.State != "logged_out" {
		t.Fatalf("cookie token2 survived cookie logout: %+v", status)
	}

	// Idempotent logout with no token.
	res, body = bbDo(t, srv, http.MethodPost, "/session/logout", bbReq{})
	bbExpectStatus(t, res, body, http.StatusOK)
	bbDecode(t, res, body, &status)
	if status.State != "logged_out" {
		t.Fatalf("no-token logout body = %+v", status)
	}
}

func TestLoginValidationAndRateLimitPerAccount(t *testing.T) {
	t.Run("missing credentials", func(t *testing.T) {
		env := bbNewEnv(t, false)
		for _, raw := range []string{`{}`, `{"matricola":"1111111"}`, `{"password":"demo"}`} {
			res, body := bbDo(t, env.srv, http.MethodPost, "/session/login", bbReq{
				body:        []byte(raw),
				contentType: "application/json",
			})
			bbExpectJSONError(t, res, body, http.StatusBadRequest, "missing_credentials")
			for _, c := range res.Cookies() {
				if c.Name == "dw_token" && c.Value != "" {
					t.Fatal("failed login set a token cookie")
				}
			}
		}
	})

	t.Run("five logins per matricola", func(t *testing.T) {
		env := bbNewEnv(t, false)
		for i := 0; i < 5; i++ {
			bbLoginDemo(t, env.srv)
		}
		res, body := bbDo(t, env.srv, http.MethodPost, "/session/login", bbReq{
			body:        []byte(`{"matricola":"0000000","password":"demo"}`),
			contentType: "application/json",
		})
		bbExpectStatus(t, res, body, http.StatusTooManyRequests)
		var limited struct {
			Error        string   `json:"error"`
			RetryAfterMs *float64 `json:"retryAfterMs"`
		}
		bbDecode(t, res, body, &limited)
		if limited.Error != "rate_limited" {
			t.Fatalf("rate-limit error = %q", limited.Error)
		}
		retryAfter := res.Header.Get("Retry-After")
		n, err := strconv.Atoi(retryAfter)
		if err != nil || n < 1 || n > 61 {
			t.Fatalf("Retry-After = %q, want 1..61 seconds", retryAfter)
		}
		if limited.RetryAfterMs == nil || *limited.RetryAfterMs <= 0 || *limited.RetryAfterMs > 60_000 {
			t.Fatalf("retryAfterMs = %v, want (0, 60000]", limited.RetryAfterMs)
		}

		// A different matricola has its own bucket: it reaches the handler and
		// fails validation rather than inheriting 0000000's 429.
		res, body = bbDo(t, env.srv, http.MethodPost, "/session/login", bbReq{
			body:        []byte(`{"matricola":"0000001"}`),
			contentType: "application/json",
		})
		bbExpectJSONError(t, res, body, http.StatusBadRequest, "missing_credentials")
	})
}

func TestProtectedRoutesRequireSession(t *testing.T) {
	env := bbNewEnv(t, false)
	srv := env.srv

	protected := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/carriera"},
		{http.MethodGet, "/carriera/insights"},
		{http.MethodGet, "/carriera/sessione"},
		{http.MethodGet, "/carriera/sessione.ics"},
		{http.MethodGet, "/carriera/esami"},
		{http.MethodGet, "/appelli"},
		{http.MethodGet, "/appelli/info"},
		{http.MethodGet, "/piano"},
		{http.MethodGet, "/piano/pdf"},
		{http.MethodGet, "/anagrafica"},
		{http.MethodGet, "/tasse"},
		{http.MethodGet, "/servizi"},
		{http.MethodGet, "/servizi/dettaglio"},
		{http.MethodPost, "/servizi/genera"},
		{http.MethodGet, "/certificati"},
		{http.MethodGet, "/verbali"},
		{http.MethodGet, "/esami-pendenti"},
		{http.MethodGet, "/tasse/isee"},
		{http.MethodGet, "/corsi"},
		{http.MethodGet, "/iscrizione/domanda"},
		{http.MethodGet, "/prenotazioni"},
		{http.MethodGet, "/prenotazioni/calendario.ics"},
		{http.MethodGet, "/prenotazioni/dossier"},
		{http.MethodGet, "/prenotazioni/dettaglio"},
		{http.MethodGet, "/prenotazioni/ricevuta"},
		{http.MethodGet, "/tasse/ricevuta"},
		{http.MethodGet, "/certificati/stampa"},
		{http.MethodGet, "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp"},
		{http.MethodGet, "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx"},
	}
	for _, tc := range protected {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			res, body := bbDo(t, srv, tc.method, tc.path, bbReq{})
			bbExpectJSONError(t, res, body, http.StatusUnauthorized, "no_session")
		})
	}
	t.Run("unknown bearer token", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodGet, "/anagrafica", bbReq{token: "not-a-real-token"})
		bbExpectJSONError(t, res, body, http.StatusUnauthorized, "no_session")
	})
	t.Run("unknown cookie token", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodGet, "/anagrafica", bbReq{cookieToken: "not-a-real-token"})
		bbExpectJSONError(t, res, body, http.StatusUnauthorized, "no_session")
	})
}

type bbHeader struct {
	Studente  *string `json:"studente"`
	Matricola *string `json:"matricola"`
	CDL       *string `json:"cdl"`
}

type bbVoto struct {
	Tipo   string          `json:"tipo"`
	Valore json.RawMessage `json:"valore"`
	Lode   bool            `json:"lode"`
}

type bbEsame struct {
	Numero         *int     `json:"numero"`
	Codice         *string  `json:"codice"`
	Nome           string   `json:"nome"`
	SSD            *string  `json:"ssd"`
	AnnoAccademico *string  `json:"annoAccademico"`
	Data           *string  `json:"data"`
	CFU            *float64 `json:"cfu"`
	Voto           *bbVoto  `json:"voto"`
	VotoLabel      *string  `json:"votoLabel"`
	Verbale        *string  `json:"verbale"`
	Stato          string   `json:"stato"`
	IsPartial      bool     `json:"isPartial"`
}

type bbCarriera struct {
	Header     bbHeader  `json:"header"`
	Esami      []bbEsame `json:"esami"`
	Rendimento struct {
		EsamiValidi     *int     `json:"esamiValidi"`
		CFUEsamiValidi  *float64 `json:"cfuEsamiValidi"`
		Idoneita        *int     `json:"idoneita"`
		CFUIdoneita     *float64 `json:"cfuIdoneita"`
		MediaAritmetica *float64 `json:"mediaAritmetica"`
		MediaPonderata  *float64 `json:"mediaPonderata"`
	} `json:"rendimento"`
}

type bbEsamiSummary struct {
	Totale         int      `json:"totale"`
	Superati       int      `json:"superati"`
	InCorso        int      `json:"inCorso"`
	NonSuperati    int      `json:"nonSuperati"`
	Idonei         int      `json:"idonei"`
	CFUTotali      float64  `json:"cfuTotali"`
	CFUSuperati    float64  `json:"cfuSuperati"`
	CFUMedia       *float64 `json:"cfuMedia"`
	AnniAccademici []string `json:"anniAccademici"`
}

type bbEsamiResponse struct {
	Esami   []bbEsame      `json:"esami"`
	Summary bbEsamiSummary `json:"summary"`
}

type bbAppelloCalendario struct {
	Insegnamento       string   `json:"insegnamento"`
	IDCorIns           *string  `json:"idCorIns"`
	CFU                *float64 `json:"cfu"`
	Codice             *string  `json:"codice"`
	Canale             *string  `json:"canale"`
	Docente            *string  `json:"docente"`
	Sessione           *string  `json:"sessione"`
	Appello            *string  `json:"appello"`
	DataEsame          *string  `json:"dataEsame"`
	Ora                *string  `json:"ora"`
	Aula               *string  `json:"aula"`
	InizioPrenotazione *string  `json:"inizioPrenotazione"`
	FinePrenotazione   *string  `json:"finePrenotazione"`
	Stato              string   `json:"stato"`
}

func TestDemoDataRoutes(t *testing.T) {
	env := bbNewEnv(t, false)
	srv := env.srv
	token, _ := bbLoginDemo(t, srv)

	t.Run("/anagrafica", func(t *testing.T) {
		var a struct {
			Cognome        string  `json:"cognome"`
			Nome           string  `json:"nome"`
			CodiceFiscale  string  `json:"codiceFiscale"`
			DataNascita    string  `json:"dataNascita"`
			Email          string  `json:"email"`
			Skype          *string `json:"skype"`
			Matricola      string  `json:"matricola"`
			Facolta        string  `json:"facolta"`
			Corso          string  `json:"corso"`
			TipologiaCorso string  `json:"tipologiaCorso"`
			AnnoCorso      int     `json:"annoCorso"`
			AAImmat        string  `json:"aaImmatricolazione"`
			StatoCarriera  string  `json:"statoCarriera"`
			Laurea         any     `json:"laurea"`
			FotoURL        *string `json:"fotoUrl"`
			Residenza      struct {
				Indirizzo string `json:"indirizzo"`
				Comune    string `json:"comune"`
				CAP       string `json:"cap"`
			} `json:"residenza"`
			Domicilio struct {
				Indirizzo string `json:"indirizzo"`
				CAP       string `json:"cap"`
			} `json:"domicilio"`
		}
		bbGetJSON(t, srv, "/anagrafica", token, &a)
		if a.Cognome != "Rossi" || a.Nome != "Mario" || a.CodiceFiscale != "RSSMRA02A01H501Z" ||
			a.DataNascita != "2002-01-01" || a.Email != "mario.rossi@students.uniroma2.eu" ||
			a.Skype != nil || a.Matricola != "0000000" || a.Facolta != "Ingegneria" ||
			a.Corso != "Ingegneria Informatica" || a.TipologiaCorso != "Laurea Triennale" ||
			a.AnnoCorso != 3 || a.AAImmat != "2021/2022" || a.StatoCarriera != "Attiva" ||
			a.Laurea != nil || a.FotoURL != nil {
			t.Fatalf("unexpected anagrafica: %+v", a)
		}
		if a.Residenza.Indirizzo != "Via Roma 1" || a.Residenza.Comune != "Roma" || a.Residenza.CAP != "00100" ||
			a.Domicilio.Indirizzo != "Via del Politecnico 1" || a.Domicilio.CAP != "00133" {
			t.Fatalf("unexpected addresses: %+v / %+v", a.Residenza, a.Domicilio)
		}
	})

	t.Run("/carriera", func(t *testing.T) {
		var c bbCarriera
		bbGetJSON(t, srv, "/carriera", token, &c)
		if c.Header.Studente == nil || *c.Header.Studente != "Mario Rossi" ||
			c.Header.Matricola == nil || *c.Header.Matricola != "0000000" ||
			c.Header.CDL == nil || *c.Header.CDL != "Ingegneria Informatica" {
			t.Fatalf("header = %+v", c.Header)
		}
		if len(c.Esami) != 7 {
			t.Fatalf("esami len = %d, want 7", len(c.Esami))
		}
		first := c.Esami[0]
		if first.Codice == nil || *first.Codice != "8039245" || first.Nome != "Analisi Matematica I" ||
			first.SSD == nil || *first.SSD != "MAT/05" || first.AnnoAccademico == nil || *first.AnnoAccademico != "2021/2022" ||
			first.Data == nil || *first.Data != "2022-02-10" || first.CFU == nil || *first.CFU != 9 ||
			first.Voto == nil || first.Voto.Tipo != "trentesimi" || string(first.Voto.Valore) != "28" ||
			first.VotoLabel == nil || *first.VotoLabel != "28" || first.Stato != "superato" || first.IsPartial {
			t.Fatalf("first exam = %+v", first)
		}
		lode := c.Esami[1]
		if lode.Voto == nil || !lode.Voto.Lode || lode.VotoLabel == nil || *lode.VotoLabel != "30 e lode" {
			t.Fatalf("lode exam = %+v", lode)
		}
		idoneo := c.Esami[3]
		if idoneo.Stato != "idoneo" || idoneo.Voto == nil || idoneo.Voto.Tipo != "qualifica" || string(idoneo.Voto.Valore) != `"IDONEO"` ||
			idoneo.SSD != nil {
			t.Fatalf("idoneo exam = %+v", idoneo)
		}
		last := c.Esami[6]
		if last.Stato != "in_corso" || last.Voto != nil || last.VotoLabel != nil || last.Data != nil {
			t.Fatalf("in_corso exam = %+v", last)
		}
		r := c.Rendimento
		if r.EsamiValidi == nil || *r.EsamiValidi != 5 || r.CFUEsamiValidi == nil || *r.CFUEsamiValidi != 45 ||
			r.Idoneita == nil || *r.Idoneita != 1 || r.CFUIdoneita == nil || *r.CFUIdoneita != 3 ||
			r.MediaAritmetica == nil || *r.MediaAritmetica != 28 || r.MediaPonderata == nil || *r.MediaPonderata != 28 {
			t.Fatalf("rendimento = %+v", r)
		}
	})

	t.Run("/carriera/esami filters", func(t *testing.T) {
		var all bbEsamiResponse
		bbGetJSON(t, srv, "/carriera/esami", token, &all)
		if len(all.Esami) != 7 || all.Summary.Totale != 7 || all.Summary.Superati != 5 ||
			all.Summary.InCorso != 1 || all.Summary.NonSuperati != 0 || all.Summary.Idonei != 1 ||
			all.Summary.CFUTotali != 57 || all.Summary.CFUSuperati != 48 ||
			all.Summary.CFUMedia == nil || *all.Summary.CFUMedia != 28 {
			t.Fatalf("unfiltered summary = %+v (esami=%d)", all.Summary, len(all.Esami))
		}
		if strings.Join(all.Summary.AnniAccademici, ",") != "2021/2022,2022/2023,2023/2024" {
			t.Fatalf("anniAccademici = %v", all.Summary.AnniAccademici)
		}

		var byName bbEsamiResponse
		bbGetJSON(t, srv, "/carriera/esami?nome=RETI", token, &byName)
		if len(byName.Esami) != 1 || byName.Esami[0].Codice == nil || *byName.Esami[0].Codice != "8039299" ||
			byName.Summary.Totale != 1 || byName.Summary.InCorso != 1 || byName.Summary.CFUTotali != 9 {
			t.Fatalf("nome=RETI result = %+v", byName)
		}

		var bySSD bbEsamiResponse
		bbGetJSON(t, srv, "/carriera/esami?ssd=ing-inf/05", token, &bySSD)
		if len(bySSD.Esami) != 3 {
			t.Fatalf("ssd filter len = %d, want 3", len(bySSD.Esami))
		}
		for _, e := range bySSD.Esami {
			if e.SSD == nil || !strings.EqualFold(*e.SSD, "ING-INF/05") {
				t.Fatalf("ssd filter returned %+v", e)
			}
		}

		var byAA bbEsamiResponse
		bbGetJSON(t, srv, "/carriera/esami?aa=2021/2022", token, &byAA)
		if len(byAA.Esami) != 4 || byAA.Summary.Superati != 3 || byAA.Summary.Idonei != 1 {
			t.Fatalf("aa filter = %+v", byAA)
		}

		var byStato bbEsamiResponse
		bbGetJSON(t, srv, "/carriera/esami?stato=superato,idoneo", token, &byStato)
		if len(byStato.Esami) != 6 || byStato.Summary.Superati != 5 || byStato.Summary.Idonei != 1 ||
			byStato.Summary.InCorso != 0 || byStato.Summary.CFUTotali != 48 || byStato.Summary.CFUSuperati != 48 {
			t.Fatalf("stato set filter = %+v", byStato)
		}

		var inCorso bbEsamiResponse
		bbGetJSON(t, srv, "/carriera/esami?stato=in_corso", token, &inCorso)
		if len(inCorso.Esami) != 1 || inCorso.Summary.CFUMedia != nil || inCorso.Summary.CFUTotali != 9 || inCorso.Summary.CFUSuperati != 0 {
			t.Fatalf("stato=in_corso = %+v", inCorso)
		}

		var partial bbEsamiResponse
		bbGetJSON(t, srv, "/carriera/esami?partial=true", token, &partial)
		if len(partial.Esami) != 0 || partial.Summary.Totale != 0 || partial.Summary.CFUMedia != nil {
			t.Fatalf("partial=true = %+v", partial)
		}
		bbGetJSON(t, srv, "/carriera/esami?partial=false", token, &partial)
		if len(partial.Esami) != 7 {
			t.Fatalf("partial=false len = %d, want 7", len(partial.Esami))
		}

		var cfu bbEsamiResponse
		bbGetJSON(t, srv, "/carriera/esami?cfuMin=10&cfuMax=12", token, &cfu)
		if len(cfu.Esami) != 1 || cfu.Esami[0].Nome != "Fondamenti di Informatica" || cfu.Summary.CFUTotali != 12 {
			t.Fatalf("cfu range = %+v", cfu)
		}

		// Invalid filter values are ignored, leaving the full result.
		var ignored bbEsamiResponse
		bbGetJSON(t, srv, "/carriera/esami?cfuMin=abc&cfuMax=nope&stato=bogus&partial=maybe", token, &ignored)
		if len(ignored.Esami) != 7 || ignored.Summary.Totale != 7 {
			t.Fatalf("invalid filters were not ignored: %+v", ignored)
		}
	})

	t.Run("/carriera/insights", func(t *testing.T) {
		var ins struct {
			Oggi      string `json:"oggi"`
			Progresso struct {
				CFUAcquisiti  float64           `json:"cfuAcquisiti"`
				CFUTotali     float64           `json:"cfuTotali"`
				TotaliDaPiano bool              `json:"totaliDaPiano"`
				CFUMancanti   float64           `json:"cfuMancanti"`
				EsamiMancanti []json.RawMessage `json:"esamiMancanti"`
			} `json:"progresso"`
			Media struct {
				Ponderata  *float64 `json:"ponderata"`
				Aritmetica *float64 `json:"aritmetica"`
				BaseLaurea *float64 `json:"baseLaurea"`
			} `json:"media"`
			PerAnno []struct {
				AA    string  `json:"aa"`
				CFU   float64 `json:"cfu"`
				Esami int     `json:"esami"`
			} `json:"perAnno"`
			Previsione struct {
				AAImmatricolazione *string `json:"aaImmatricolazione"`
				DurataAnni         int     `json:"durataAnni"`
				UltimoAAInCorso    *string `json:"ultimoAaInCorso"`
				ScadenzaInCorso    *string `json:"scadenzaInCorso"`
			} `json:"previsione"`
			Obiettivo struct {
				CFUDaValutare float64           `json:"cfuDaValutare"`
				Esami         []json.RawMessage `json:"esami"`
			} `json:"obiettivo"`
			Tentativi []struct {
				Codice     string           `json:"codice"`
				Nome       string           `json:"nome"`
				Tentativi  []map[string]any `json:"tentativi"`
				SuperatoAl *int             `json:"superatoAl"`
			} `json:"tentativi"`
			Timeline     []map[string]any `json:"timeline"`
			Checklist    []map[string]any `json:"checklist"`
			GruppiScelta []map[string]any `json:"gruppiScelta"`
		}
		bbGetJSON(t, srv, "/carriera/insights", token, &ins)
		bbExpectDateInDays(t, "oggi", ins.Oggi, 0)
		p := ins.Progresso
		if p.CFUAcquisiti != 48 || p.CFUTotali != 180 || !p.TotaliDaPiano || p.CFUMancanti != 132 || len(p.EsamiMancanti) != 16 {
			t.Fatalf("progresso = %+v", p)
		}
		if ins.Media.Ponderata == nil || *ins.Media.Ponderata != 28 ||
			ins.Media.Aritmetica == nil || *ins.Media.Aritmetica != 28 ||
			ins.Media.BaseLaurea == nil || math.Abs(*ins.Media.BaseLaurea-102.67) > 0.01 {
			t.Fatalf("media = %+v", ins.Media)
		}
		if len(ins.PerAnno) != 2 ||
			ins.PerAnno[0].AA != "2021/2022" || ins.PerAnno[0].CFU != 30 || ins.PerAnno[0].Esami != 3 ||
			ins.PerAnno[1].AA != "2022/2023" || ins.PerAnno[1].CFU != 18 || ins.PerAnno[1].Esami != 3 {
			t.Fatalf("perAnno = %+v", ins.PerAnno)
		}
		pr := ins.Previsione
		if pr.AAImmatricolazione == nil || *pr.AAImmatricolazione != "2021/2022" || pr.DurataAnni != 3 ||
			pr.UltimoAAInCorso == nil || *pr.UltimoAAInCorso != "2023/2024" ||
			pr.ScadenzaInCorso == nil || *pr.ScadenzaInCorso != "2025-03-31" {
			t.Fatalf("previsione = %+v", pr)
		}
		if ins.Obiettivo.CFUDaValutare != 123 || len(ins.Obiettivo.Esami) != 14 {
			t.Fatalf("obiettivo = %+v", ins.Obiettivo)
		}
		var foundReti bool
		for _, s := range ins.Tentativi {
			if s.Codice == "8039299" {
				foundReti = true
				if s.Nome != "Reti di Calcolatori" || len(s.Tentativi) != 2 || s.SuperatoAl != nil {
					t.Fatalf("Reti storia = %+v", s)
				}
			}
			if s.Codice == "8039245" && (s.SuperatoAl == nil || *s.SuperatoAl != 1) {
				t.Fatalf("Analisi storia = %+v", s)
			}
		}
		if !foundReti {
			t.Fatal("insights missing Reti di Calcolatori attempts")
		}
		if len(ins.Timeline) == 0 || len(ins.Checklist) == 0 || len(ins.GruppiScelta) != 2 {
			t.Fatalf("insights sections: timeline=%d checklist=%d gruppi=%d", len(ins.Timeline), len(ins.Checklist), len(ins.GruppiScelta))
		}

		var refreshed struct {
			Progresso struct {
				CFUAcquisiti float64 `json:"cfuAcquisiti"`
			} `json:"progresso"`
		}
		bbGetJSON(t, srv, "/carriera/insights?refresh=1", token, &refreshed)
		if refreshed.Progresso.CFUAcquisiti != 48 {
			t.Fatalf("refresh insights progresso = %+v", refreshed.Progresso)
		}
	})

	t.Run("/carriera/sessione", func(t *testing.T) {
		var ps struct {
			Da          string `json:"da"`
			A           string `json:"a"`
			Pianificati []struct {
				Codice       string                `json:"codice"`
				Nome         string                `json:"nome"`
				CFU          *float64              `json:"cfu"`
				Appello      bbAppelloCalendario   `json:"appello"`
				Alternative  []bbAppelloCalendario `json:"alternative"`
				Prenotato    bool                  `json:"prenotato"`
				Prenotazione string                `json:"prenotazione"`
				Ravvicinato  bool                  `json:"ravvicinato"`
			} `json:"pianificati"`
			SenzaAppello []struct {
				Codice string `json:"codice"`
				Nome   string `json:"nome"`
			} `json:"senzaAppello"`
		}
		bbGetJSON(t, srv, "/carriera/sessione", token, &ps)
		bbExpectDateInDays(t, "da", ps.Da, 0)
		bbExpectDateInDays(t, "a", ps.A, 150)
		if len(ps.Pianificati) != 2 {
			t.Fatalf("pianificati len = %d, want 2: %+v", len(ps.Pianificati), ps.Pianificati)
		}
		reti, sw := ps.Pianificati[0], ps.Pianificati[1]
		if reti.Codice != "8039299" || reti.Nome != "Reti di Calcolatori" || !reti.Prenotato ||
			reti.Prenotazione != "aperta" || reti.Ravvicinato || len(reti.Alternative) != 1 ||
			reti.Appello.DataEsame == nil || reti.Appello.Ora == nil || *reti.Appello.Ora != "09:30" {
			t.Fatalf("Reti plan = %+v", reti)
		}
		if sw.Codice != "8039300" || sw.Nome != "Ingegneria del Software" || sw.Prenotato ||
			sw.Prenotazione != "da_aprire" || sw.Ravvicinato || len(sw.Alternative) != 1 ||
			sw.Appello.DataEsame == nil || sw.Appello.Ora == nil || *sw.Appello.Ora != "14:00" {
			t.Fatalf("Software plan = %+v", sw)
		}
		bbExpectDateInDays(t, "Reti planned date", *reti.Appello.DataEsame, 21)
		bbExpectDateInDays(t, "Software planned date", *sw.Appello.DataEsame, 52)
		if len(ps.SenzaAppello) != 14 {
			t.Fatalf("senzaAppello len = %d, want 14", len(ps.SenzaAppello))
		}
		senzaCodes := map[string]bool{}
		for _, s := range ps.SenzaAppello {
			senzaCodes[s.Codice] = true
		}
		if !senzaCodes["8039302"] || senzaCodes["8039299"] || senzaCodes["8039300"] {
			t.Fatalf("unexpected senzaAppello codes: %+v", ps.SenzaAppello)
		}

		var excluded struct {
			Pianificati  []json.RawMessage `json:"pianificati"`
			SenzaAppello []struct {
				Codice string `json:"codice"`
			} `json:"senzaAppello"`
		}
		bbGetJSON(t, srv, "/carriera/sessione?escludi=8039299,8039300,invalid", token, &excluded)
		if len(excluded.Pianificati) != 0 || len(excluded.SenzaAppello) != 14 {
			t.Fatalf("excluded session = %+v", excluded)
		}
	})

	t.Run("/appelli calendar", func(t *testing.T) {
		var cal []bbAppelloCalendario
		bbGetJSON(t, srv, "/appelli", token, &cal)
		if len(cal) != 4 {
			t.Fatalf("calendar len = %d, want 4", len(cal))
		}
		first := cal[0]
		if first.Insegnamento != "RETI DI CALCOLATORI" || first.IDCorIns == nil || *first.IDCorIns != "5001" ||
			first.Codice == nil || *first.Codice != "8039299" || first.CFU == nil || *first.CFU != 9 ||
			first.Sessione == nil || *first.Sessione != "INVERNALE" || first.Appello == nil || *first.Appello != "I" ||
			first.Ora == nil || *first.Ora != "09:30" || first.Aula == nil || *first.Aula != "Aula 7" ||
			first.Stato != "aperto" || first.DataEsame == nil {
			t.Fatalf("first calendar entry = %+v", first)
		}
		bbExpectDateInDays(t, "calendar[0].dataEsame", *first.DataEsame, 21)
		if cal[3].Stato != "chiuso" || cal[3].Appello == nil || *cal[3].Appello != "II" {
			t.Fatalf("last calendar entry = %+v", cal[3])
		}

		// Query parameters are accepted in calendar mode; demo data stays constant.
		var filtered []bbAppelloCalendario
		q := url.Values{
			"anno":       {"2023/2024"},
			"sessione":   {"ESTIVA"},
			"iniziale":   {"A"},
			"datainizio": {"01/01/2024"},
			"datafine":   {"31/12/2024"},
		}
		bbGetJSON(t, srv, bbURL("/appelli", q), token, &filtered)
		if len(filtered) != 4 {
			t.Fatalf("calendar query result len = %d, want 4", len(filtered))
		}
	})

	t.Run("/appelli legacy insegnamento", func(t *testing.T) {
		var appelli []struct {
			Codice           *string `json:"codice"`
			Insegnamento     *string `json:"insegnamento"`
			Data             *string `json:"data"`
			PostiDisponibili *int    `json:"postiDisponibili"`
			PostiTotali      *int    `json:"postiTotali"`
			Iscritti         *int    `json:"iscritti"`
			Stato            string  `json:"stato"`
		}
		q := url.Values{"insegnamento": {"8039299"}}
		bbGetJSON(t, srv, bbURL("/appelli", q), token, &appelli)
		if len(appelli) != 1 {
			t.Fatalf("legacy appelli len = %d, want 1", len(appelli))
		}
		a := appelli[0]
		if a.Codice == nil || *a.Codice != "8039299" || a.Insegnamento == nil || *a.Insegnamento != "Reti di Calcolatori" ||
			a.Data == nil || *a.Data != "2024-07-15" || a.PostiDisponibili == nil || *a.PostiDisponibili != 48 ||
			a.PostiTotali == nil || *a.PostiTotali != 60 || a.Iscritti == nil || *a.Iscritti != 12 || a.Stato != "aperto" {
			t.Fatalf("legacy appello = %+v", a)
		}
	})

	t.Run("/appelli/info", func(t *testing.T) {
		var info struct {
			Obiettivi          *string           `json:"obiettivi"`
			Prerequisiti       *string           `json:"prerequisiti"`
			MetodiInsegnamento *string           `json:"metodiInsegnamento"`
			MetodiValutazione  *string           `json:"metodiValutazione"`
			Programma          *string           `json:"programma"`
			Moduli             []json.RawMessage `json:"moduli"`
		}
		bbGetJSON(t, srv, "/appelli/info?idCorIns=5001", token, &info)
		if info.Obiettivi == nil || !strings.Contains(*info.Obiettivi, "Conoscere i protocolli di rete") ||
			info.Prerequisiti == nil || *info.Prerequisiti != "Fondamenti di Informatica." ||
			info.MetodiInsegnamento == nil || *info.MetodiInsegnamento != "FRONTALE" ||
			info.MetodiValutazione == nil || *info.MetodiValutazione != "SCRITTO E ORALE" ||
			info.Programma == nil || !strings.Contains(*info.Programma, "Modello ISO/OSI") ||
			info.Moduli == nil || len(info.Moduli) != 0 {
			t.Fatalf("info insegnamento = %+v", info)
		}
	})

	t.Run("/piano", func(t *testing.T) {
		var p struct {
			CDL         *string `json:"cdl"`
			AnnoCorso   *string `json:"annoCorso"`
			ComposerURL *string `json:"composerUrl"`
			Esami       []struct {
				Codice    *string `json:"codice"`
				Nome      string  `json:"nome"`
				CFU       float64 `json:"cfu"`
				AnnoCorso *string `json:"annoCorso"`
				Stato     string  `json:"stato"`
				SSD       *string `json:"ssd"`
				TAF       *string `json:"taf"`
				Gruppo    *string `json:"gruppo"`
			} `json:"esami"`
			Piani []struct {
				PS             *string `json:"ps"`
				AA             *string `json:"aa"`
				UltimaModifica *string `json:"ultimaModifica"`
				Denominazione  *string `json:"denominazione"`
				Status         *string `json:"status"`
				ComposerURL    *string `json:"composerUrl"`
			} `json:"piani"`
			EsamiDa *struct {
				AA     *string `json:"aa"`
				Status *string `json:"status"`
			} `json:"esamiDa"`
		}
		bbGetJSON(t, srv, "/piano", token, &p)
		if p.CDL == nil || *p.CDL != "Ingegneria Informatica" || p.AnnoCorso == nil || *p.AnnoCorso != "3" ||
			p.ComposerURL == nil || *p.ComposerURL != "https://delphi.uniroma2.it" ||
			len(p.Esami) != 22 || len(p.Piani) != 1 {
			t.Fatalf("piano summary: cdl=%v anno=%v composer=%v esami=%d piani=%d", p.CDL, p.AnnoCorso, p.ComposerURL, len(p.Esami), len(p.Piani))
		}
		first := p.Esami[0]
		if first.Codice == nil || *first.Codice != "8039245" || first.Nome != "Analisi Matematica I" || first.CFU != 9 ||
			first.AnnoCorso == nil || *first.AnnoCorso != "1" || first.Stato != "superato" ||
			first.SSD == nil || *first.SSD != "MAT/05" || first.TAF == nil || *first.TAF != "A" ||
			first.Gruppo == nil || *first.Gruppo != "Insegnamenti obbligatori" {
			t.Fatalf("first piano exam = %+v", first)
		}
		var totalCFU float64
		for _, e := range p.Esami {
			totalCFU += e.CFU
		}
		if totalCFU != 180 {
			t.Fatalf("piano CFU total = %v, want 180", totalCFU)
		}
		pi := p.Piani[0]
		if pi.PS == nil || *pi.PS != "00000000-0000-0000-0000-000000000000" ||
			pi.AA == nil || *pi.AA != "2024/2025" || pi.UltimaModifica == nil || *pi.UltimaModifica != "04/10/2024 09:47:21" ||
			pi.Denominazione == nil || *pi.Denominazione != "Curriculum unico" || pi.Status == nil || *pi.Status != "Approvato" ||
			pi.ComposerURL == nil || *pi.ComposerURL != "https://uniroma2studenti.gomp.it" {
			t.Fatalf("piano entry = %+v", pi)
		}
		if p.EsamiDa == nil || p.EsamiDa.AA == nil || *p.EsamiDa.AA != "2024/2025" ||
			p.EsamiDa.Status == nil || *p.EsamiDa.Status != "Approvato" {
			t.Fatalf("esamiDa = %+v", p.EsamiDa)
		}
	})

	t.Run("/tasse", func(t *testing.T) {
		var tasse struct {
			Studente struct {
				Matricola string `json:"matricola"`
				Nome      string `json:"nome"`
				Cognome   string `json:"cognome"`
			} `json:"studente"`
			Iscrizione struct {
				Anno      *string `json:"anno"`
				Tipo      *string `json:"tipo"`
				Messaggio *string `json:"messaggio"`
			} `json:"iscrizione"`
			Anni []struct {
				Anno string  `json:"anno"`
				ISEE *string `json:"isee"`
				Rate []struct {
					Numero     *string  `json:"numero"`
					Importo    *float64 `json:"importo"`
					Scadenza   *string  `json:"scadenza"`
					Saldato    bool     `json:"saldato"`
					Bollettini []struct {
						Numero            *string  `json:"numero"`
						Importo           *float64 `json:"importo"`
						Causale           *string  `json:"causale"`
						DataPagamento     *string  `json:"dataPagamento"`
						IUV               *string  `json:"iuv"`
						ConvalidatoPagoPA bool     `json:"convalidatoPagoPa"`
						Ricevuta          *struct {
							BollettinoID *string `json:"bollettinoId"`
							RataID       *string `json:"rataId"`
							AA           *string `json:"aa"`
						} `json:"ricevuta"`
					} `json:"bollettini"`
				} `json:"rate"`
			} `json:"anni"`
			Altri []struct {
				Causale        *string  `json:"causale"`
				Importo        *float64 `json:"importo"`
				Pagato         bool     `json:"pagato"`
				AnnoAccademico *string  `json:"annoAccademico"`
				Ricevuta       *struct {
					BollettinoID *string `json:"bollettinoId"`
					RataID       *string `json:"rataId"`
				} `json:"ricevuta"`
			} `json:"altriBollettini"`
		}
		bbGetJSON(t, srv, "/tasse", token, &tasse)
		if tasse.Studente.Matricola != "0000000" || tasse.Studente.Nome != "Mario" || tasse.Studente.Cognome != "Rossi" {
			t.Fatalf("tasse studente = %+v", tasse.Studente)
		}
		if tasse.Iscrizione.Anno == nil || *tasse.Iscrizione.Anno != "2023/2024" ||
			tasse.Iscrizione.Tipo == nil || *tasse.Iscrizione.Tipo != "In corso" ||
			tasse.Iscrizione.Messaggio == nil || !strings.Contains(*tasse.Iscrizione.Messaggio, "Iscrizione regolare") {
			t.Fatalf("iscrizione = %+v", tasse.Iscrizione)
		}
		if len(tasse.Anni) != 1 || tasse.Anni[0].Anno != "2023/2024" || tasse.Anni[0].ISEE == nil || *tasse.Anni[0].ISEE != "18.500" ||
			len(tasse.Anni[0].Rate) != 2 {
			t.Fatalf("anni = %+v", tasse.Anni)
		}
		r1 := tasse.Anni[0].Rate[0]
		if r1.Numero == nil || *r1.Numero != "1" || r1.Importo == nil || *r1.Importo != 156 || !r1.Saldato ||
			r1.Scadenza == nil || *r1.Scadenza != "2023-10-31" || len(r1.Bollettini) != 1 {
			t.Fatalf("rata 1 = %+v", r1)
		}
		b := r1.Bollettini[0]
		if b.Numero == nil || *b.Numero != "B-2023-001" || !b.ConvalidatoPagoPA ||
			b.Ricevuta == nil || b.Ricevuta.BollettinoID == nil || *b.Ricevuta.BollettinoID != "1001" ||
			b.Ricevuta.RataID == nil || *b.Ricevuta.RataID != "1" || b.Ricevuta.AA == nil || *b.Ricevuta.AA != "2023/2024" {
			t.Fatalf("bollettino = %+v", b)
		}
		if r1.Bollettini == nil || tasse.Anni[0].Rate[1].Saldato || tasse.Anni[0].Rate[1].Bollettini == nil ||
			len(tasse.Anni[0].Rate[1].Bollettini) != 0 {
			t.Fatalf("rata 2 = %+v", tasse.Anni[0].Rate[1])
		}
		if len(tasse.Altri) != 1 || tasse.Altri[0].Causale == nil || *tasse.Altri[0].Causale != "Imposta di bollo" ||
			!tasse.Altri[0].Pagato || tasse.Altri[0].Ricevuta == nil || tasse.Altri[0].Ricevuta.BollettinoID == nil ||
			*tasse.Altri[0].Ricevuta.BollettinoID != "1002" {
			t.Fatalf("altriBollettini = %+v", tasse.Altri)
		}
	})

	t.Run("/servizi", func(t *testing.T) {
		var out struct {
			Servizi []struct {
				Nome        string  `json:"nome"`
				Descrizione *string `json:"descrizione"`
				Path        *string `json:"path"`
				Codes       []struct {
					Label *string `json:"label"`
					Value string  `json:"value"`
				} `json:"codes"`
				Azione *struct {
					Label string `json:"label"`
					Path  string `json:"path"`
				} `json:"azione"`
				InfoLink *string `json:"infoLink"`
			} `json:"servizi"`
		}
		bbGetJSON(t, srv, "/servizi", token, &out)
		if len(out.Servizi) != 3 {
			t.Fatalf("servizi len = %d, want 3", len(out.Servizi))
		}
		office, matlab, mycampus := out.Servizi[0], out.Servizi[1], out.Servizi[2]
		if office.Nome != "Office 365 Education" || office.Path == nil ||
			*office.Path != "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp?Entra=demoOffice" ||
			office.Codes == nil || len(office.Codes) != 0 || office.Azione != nil {
			t.Fatalf("office = %+v", office)
		}
		if matlab.Nome != "MATLAB" || len(matlab.Codes) != 1 ||
			matlab.Codes[0].Label != nil || matlab.Codes[0].Value != "DEMO-MATLAB-1234" ||
			matlab.InfoLink == nil || *matlab.InfoLink != "https://www.mathworks.com" {
			t.Fatalf("matlab = %+v", matlab)
		}
		if mycampus.Nome != "MyCampusXApp" || mycampus.Azione == nil ||
			mycampus.Azione.Label != "Genera codice" ||
			mycampus.Azione.Path != "/totem/jsp/Iscrizioni/richiestaAttivazione.jsp?Genera=si" {
			t.Fatalf("mycampus = %+v", mycampus)
		}
	})

	t.Run("/servizi/dettaglio", func(t *testing.T) {
		q := url.Values{"path": {"/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp?Entra=demoOffice"}}
		var detail struct {
			Codes  []map[string]any `json:"codes"`
			Azione any              `json:"azione"`
		}
		bbGetJSON(t, srv, bbURL("/servizi/dettaglio", q), token, &detail)
		if detail.Codes == nil || len(detail.Codes) != 0 || detail.Azione != nil {
			t.Fatalf("servizi dettaglio = %+v", detail)
		}
	})

	t.Run("/servizi/genera", func(t *testing.T) {
		q := url.Values{
			"path": {"/totem/jsp/Iscrizioni/richiestaAttivazione.jsp?Genera=si"},
			"ctx":  {"/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp?Entra=demoMyCampus"},
		}
		res, body := bbDo(t, srv, http.MethodPost, bbURL("/servizi/genera", q), bbReq{token: token})
		bbExpectStatus(t, res, body, http.StatusOK)
		var out struct {
			Code *string `json:"code"`
		}
		bbDecode(t, res, body, &out)
		if out.Code == nil || *out.Code != "DEMO-A1B2C3" {
			t.Fatalf("servizi genera = %+v", out)
		}
	})

	t.Run("/certificati", func(t *testing.T) {
		var out struct {
			Studente struct {
				Cognome        string `json:"cognome"`
				Nome           string `json:"nome"`
				Matricola      string `json:"matricola"`
				Corso          string `json:"corso"`
				TipologiaCorso string `json:"tipologiaCorso"`
				CodiceCorso    string `json:"codiceCorso"`
			} `json:"studente"`
			Certificati []struct {
				Nome      string            `json:"nome"`
				Path      *string           `json:"path"`
				Parametri map[string]string `json:"parametri"`
			} `json:"certificati"`
			LimiteNote *string `json:"limiteNote"`
		}
		bbGetJSON(t, srv, "/certificati", token, &out)
		if out.Studente.Cognome != "Rossi" || out.Studente.Nome != "Mario" || out.Studente.Matricola != "0000000" ||
			out.Studente.Corso != "Ingegneria Informatica" || out.Studente.TipologiaCorso != "Laurea Triennale" ||
			out.Studente.CodiceCorso != "H45" || len(out.Certificati) != 2 ||
			out.LimiteNote == nil || *out.LimiteNote != "Certificati fittizi (utente demo)." {
			t.Fatalf("certificati = %+v", out)
		}
		if out.Certificati[0].Nome != "Certificato di iscrizione" ||
			out.Certificati[0].Path == nil || *out.Certificati[0].Path != "certificatoIscrizione.jsp" ||
			out.Certificati[0].Parametri["tipo"] != "N" {
			t.Fatalf("first certificate = %+v", out.Certificati[0])
		}
	})

	t.Run("/verbali", func(t *testing.T) {
		var out struct {
			Header  bbHeader `json:"header"`
			Verbali []struct {
				Numero         *int     `json:"numero"`
				Nome           *string  `json:"nome"`
				Docente        *string  `json:"docente"`
				AnnoAccademico *string  `json:"annoAccademico"`
				Data           *string  `json:"data"`
				CFU            *float64 `json:"cfu"`
				Verbale        *string  `json:"verbale"`
			} `json:"verbali"`
		}
		bbGetJSON(t, srv, "/verbali", token, &out)
		if out.Header.Studente == nil || *out.Header.Studente != "Mario Rossi" ||
			out.Header.Matricola == nil || *out.Header.Matricola != "0000000" ||
			len(out.Verbali) != 1 {
			t.Fatalf("verbali = %+v", out)
		}
		v := out.Verbali[0]
		if v.Numero == nil || *v.Numero != 42 || v.Nome == nil || *v.Nome != "Reti di Calcolatori" ||
			v.Docente == nil || *v.Docente != "Prof. Bianchi" || v.AnnoAccademico == nil || *v.AnnoAccademico != "2023/2024" ||
			v.Data == nil || *v.Data != "2024-06-10" || v.CFU == nil || *v.CFU != 9 ||
			v.Verbale == nil || *v.Verbale != "V-2024-042" {
			t.Fatalf("verbale = %+v", v)
		}
	})

	t.Run("/esami-pendenti", func(t *testing.T) {
		var out struct {
			Header bbHeader `json:"header"`
			Esami  []struct {
				Numero         *int     `json:"numero"`
				Codice         *string  `json:"codice"`
				Nome           *string  `json:"nome"`
				SSD            *string  `json:"ssd"`
				AnnoAccademico *string  `json:"annoAccademico"`
				Data           *string  `json:"data"`
				CFU            *float64 `json:"cfu"`
				Esito          *string  `json:"esito"`
				Voto           *string  `json:"voto"`
				Verbale        *string  `json:"verbale"`
			} `json:"esami"`
		}
		bbGetJSON(t, srv, "/esami-pendenti", token, &out)
		if out.Header.Studente == nil || *out.Header.Studente != "Mario Rossi" || len(out.Esami) != 1 {
			t.Fatalf("pendenti = %+v", out)
		}
		e := out.Esami[0]
		if e.Numero == nil || *e.Numero != 1 || e.Codice == nil || *e.Codice != "8039299" ||
			e.Nome == nil || *e.Nome != "Reti di Calcolatori" || e.SSD == nil || *e.SSD != "ING-INF/03" ||
			e.AnnoAccademico == nil || *e.AnnoAccademico != "2023/2024" || e.Data == nil || *e.Data != "2024-06-10" ||
			e.CFU == nil || *e.CFU != 9 || e.Esito == nil || *e.Esito != "Superato" ||
			e.Voto == nil || *e.Voto != "29" || e.Verbale != nil {
			t.Fatalf("pendente = %+v", e)
		}
	})

	t.Run("/tasse/isee", func(t *testing.T) {
		var out struct {
			Autorizzazioni []struct {
				AnnoAccademico     *string `json:"annoAccademico"`
				Autorizzazione     *string `json:"autorizzazione"`
				DataAutorizzazione *string `json:"dataAutorizzazione"`
				Stato              *string `json:"stato"`
				UltimoAccessoINPS  *string `json:"ultimoAccessoInps"`
				ErroreINPS         *string `json:"erroreInps"`
				DataElaborazione   *string `json:"dataElaborazione"`
				Protocollo         *string `json:"protocollo"`
			} `json:"autorizzazioni"`
		}
		bbGetJSON(t, srv, "/tasse/isee", token, &out)
		if len(out.Autorizzazioni) != 1 {
			t.Fatalf("isee len = %d, want 1", len(out.Autorizzazioni))
		}
		a := out.Autorizzazioni[0]
		if a.AnnoAccademico == nil || *a.AnnoAccademico != "2023/2024" ||
			a.Autorizzazione == nil || *a.Autorizzazione != "Autorizzo l'Ateneo" ||
			a.DataAutorizzazione == nil || *a.DataAutorizzazione != "15/09/2023 10:00:00" ||
			a.Stato == nil || !strings.Contains(*a.Stato, "Autorizzazione concessa") ||
			a.UltimoAccessoINPS == nil || *a.UltimoAccessoINPS != "16/09/2023 08:00:00" || a.ErroreINPS != nil ||
			a.DataElaborazione == nil || *a.DataElaborazione != "17/09/2023 09:00:00" ||
			a.Protocollo == nil || *a.Protocollo != "INPS-ISEE-2023-00000000X-00" {
			t.Fatalf("isee authorization = %+v", a)
		}
	})

	t.Run("/corsi", func(t *testing.T) {
		var out struct {
			Corsi []struct {
				Codice         *string  `json:"codice"`
				Nome           *string  `json:"nome"`
				AnnoAccademico *string  `json:"annoAccademico"`
				CFU            *float64 `json:"cfu"`
				Docente        *string  `json:"docente"`
				Sessione       *string  `json:"sessione"`
				ClasseVirtuale *string  `json:"classeVirtuale"`
				ID             *string  `json:"id"`
			} `json:"corsi"`
		}
		bbGetJSON(t, srv, "/corsi", token, &out)
		if len(out.Corsi) != 2 {
			t.Fatalf("corsi len = %d, want 2", len(out.Corsi))
		}
		c := out.Corsi[0]
		if c.Codice == nil || *c.Codice != "8039300" || c.Nome == nil || *c.Nome != "Ingegneria del Software" ||
			c.AnnoAccademico == nil || *c.AnnoAccademico != "2023/2024" || c.CFU == nil || *c.CFU != 9 ||
			c.Docente == nil || *c.Docente != "VERDI ANNA" || c.Sessione == nil || *c.Sessione != "PRIMO SEMESTRE" ||
			c.ClasseVirtuale == nil || *c.ClasseVirtuale != "Attivata" || c.ID == nil || *c.ID != "1001" {
			t.Fatalf("corso = %+v", c)
		}
		if out.Corsi[1].Codice == nil || *out.Corsi[1].Codice != "8039301" {
			t.Fatalf("second corso = %+v", out.Corsi[1])
		}
	})
}

func bbAssertPDF(t *testing.T, res *http.Response, body []byte, filenamePart string, textPart string) {
	t.Helper()
	if ct := strings.ToLower(res.Header.Get("Content-Type")); !strings.Contains(ct, "application/pdf") {
		t.Fatalf("Content-Type = %q, want application/pdf", ct)
	}
	disp := res.Header.Get("Content-Disposition")
	if !strings.Contains(disp, "inline") || !strings.Contains(disp, ".pdf") {
		t.Fatalf("Content-Disposition = %q, want inline PDF", disp)
	}
	if filenamePart != "" && !strings.Contains(disp, filenamePart) {
		t.Fatalf("Content-Disposition = %q, want filename containing %q", disp, filenamePart)
	}
	if !bytes.HasPrefix(body, []byte("%PDF-")) {
		t.Fatalf("body does not start with PDF header: %q", body[:min(len(body), 16)])
	}
	if !bytes.Contains(body, []byte("%%EOF")) {
		t.Fatal("PDF body missing end marker")
	}
	if textPart != "" && !bytes.Contains(body, []byte(textPart)) {
		t.Fatalf("PDF body missing %q", textPart)
	}
}

func bbAssertCalendar(t *testing.T, body []byte) []string {
	t.Helper()
	if !bytes.HasSuffix(body, []byte("END:VCALENDAR\r\n")) {
		t.Fatal("calendar does not end with END:VCALENDAR CRLF")
	}
	for i, b := range body {
		if b == '\n' && (i == 0 || body[i-1] != '\r') {
			t.Fatalf("bare LF at byte %d", i)
		}
	}
	rawLines := strings.Split(strings.TrimSuffix(string(body), "\r\n"), "\r\n")
	for _, l := range rawLines {
		if len(l) > 75 {
			t.Fatalf("calendar line exceeds 75 octets: %d bytes: %q", len(l), l)
		}
	}
	// Unfold continuation lines for content assertions.
	unfolded := strings.ReplaceAll(string(body), "\r\n ", "")
	lines := strings.Split(strings.TrimSuffix(unfolded, "\r\n"), "\r\n")
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "BEGIN:VCALENDAR") || !strings.Contains(joined, "END:VCALENDAR") ||
		!strings.Contains(joined, "VERSION:2.0") || !strings.Contains(joined, "BEGIN:VTIMEZONE") ||
		!strings.Contains(joined, "TZID:Europe/Rome") || !strings.Contains(joined, "PRODID:-//Delphee//Esami//IT") {
		t.Fatalf("calendar missing required headers:\n%s", joined)
	}
	return lines
}

func bbCountPrefix(lines []string, prefix string) int {
	n := 0
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

type bbPrenotazioneDettaglio struct {
	Insegnamento       *string `json:"insegnamento"`
	Docente            *string `json:"docente"`
	AnnoAccademico     *string `json:"annoAccademico"`
	DataEsame          *string `json:"dataEsame"`
	Orario             *string `json:"orario"`
	InizioPrenotazione *string `json:"inizioPrenotazione"`
	FinePrenotazione   *string `json:"finePrenotazione"`
	Modalita           *string `json:"modalita"`
	Tipologia          *string `json:"tipologia"`
	Appello            *string `json:"appello"`
	Sessione           *string `json:"sessione"`
	Edificio           *string `json:"edificio"`
	Aula               *string `json:"aula"`
	Comunicazioni      *string `json:"comunicazioni"`
	NumeroPrenotazione *string `json:"numeroPrenotazione"`
	Moduli             []struct {
		Nome    *string  `json:"nome"`
		Docente *string  `json:"docente"`
		SSD     *string  `json:"ssd"`
		CFU     *float64 `json:"cfu"`
	} `json:"moduli"`
}

func TestDemoPDFAndCalendarRoutes(t *testing.T) {
	env := bbNewEnv(t, false)
	srv := env.srv
	token, _ := bbLoginDemo(t, srv)

	t.Run("/piano/pdf", func(t *testing.T) {
		q := url.Values{"ps": {"00000000-0000-0000-0000-000000000000"}}
		res, body := bbDo(t, srv, http.MethodGet, bbURL("/piano/pdf", q), bbReq{token: token})
		bbExpectStatus(t, res, body, http.StatusOK)
		bbAssertPDF(t, res, body, "piano-00000000.pdf", "Delphee demo - piano di studi fittizio")
	})

	t.Run("/iscrizione/domanda", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodGet, "/iscrizione/domanda", bbReq{token: token})
		bbExpectStatus(t, res, body, http.StatusOK)
		bbAssertPDF(t, res, body, "domanda-iscrizione.pdf", "Delphee demo - domanda di iscrizione fittizia")
	})

	t.Run("/prenotazioni", func(t *testing.T) {
		var out struct {
			Prenotazioni []struct {
				Insegnamento     *string  `json:"insegnamento"`
				CFU              *float64 `json:"cfu"`
				Codice           *string  `json:"codice"`
				Docente          *string  `json:"docente"`
				AnnoAccademico   *string  `json:"annoAccademico"`
				Tipologia        *string  `json:"tipologia"`
				FinePrenotazione *string  `json:"finePrenotazione"`
				DataEsame        *string  `json:"dataEsame"`
				Appello          *string  `json:"appello"`
				Posizione        *int     `json:"posizione"`
				Prenotati        *int     `json:"prenotati"`
				Attiva           bool     `json:"attiva"`
				Verbale          *string  `json:"verbale"`
				Ref              *struct {
					ID     string `json:"id"`
					Index  string `json:"index"`
					Ordine string `json:"ordine"`
				} `json:"ref"`
			} `json:"prenotazioni"`
		}
		bbGetJSON(t, srv, "/prenotazioni", token, &out)
		if len(out.Prenotazioni) != 2 {
			t.Fatalf("prenotazioni len = %d, want 2", len(out.Prenotazioni))
		}
		p1 := out.Prenotazioni[0]
		if p1.Insegnamento == nil || *p1.Insegnamento != "Reti di Calcolatori" || p1.Codice == nil || *p1.Codice != "8039299" ||
			p1.CFU == nil || *p1.CFU != 9 || p1.Docente == nil || *p1.Docente != "BIANCHI" ||
			p1.AnnoAccademico == nil || *p1.AnnoAccademico != "2023/2024" || p1.Tipologia == nil || *p1.Tipologia != "ESAME FINALE" ||
			p1.Appello == nil || *p1.Appello != "II" || p1.Posizione == nil || *p1.Posizione != 12 ||
			p1.Prenotati == nil || *p1.Prenotati != 34 || !p1.Attiva || p1.Ref == nil ||
			p1.Ref.ID != "9001" || p1.Ref.Index != "0" || p1.Ref.Ordine != "12" ||
			p1.DataEsame == nil || p1.FinePrenotazione == nil {
			t.Fatalf("first prenotazione = %+v", p1)
		}
		bbExpectDateInDays(t, "prenotazione.dataEsame", *p1.DataEsame, 21)
		bbExpectDateInDays(t, "prenotazione.finePrenotazione", *p1.FinePrenotazione, 16)
		p2 := out.Prenotazioni[1]
		if p2.DataEsame == nil || *p2.DataEsame != "2024-06-10" || p2.Attiva ||
			p2.Ref == nil || p2.Ref.ID != "9000" || p2.Ref.Index != "1" || p2.Ref.Ordine != "3" {
			t.Fatalf("second prenotazione = %+v", p2)
		}
	})

	t.Run("/prenotazioni/dettaglio", func(t *testing.T) {
		q := url.Values{"id": {"9001"}, "index": {"0"}, "ordine": {"12"}}
		var d bbPrenotazioneDettaglio
		bbGetJSON(t, srv, bbURL("/prenotazioni/dettaglio", q), token, &d)
		if d.Insegnamento == nil || *d.Insegnamento != "Reti di Calcolatori" ||
			d.Docente == nil || *d.Docente != "BIANCHI LUCA" ||
			d.AnnoAccademico == nil || *d.AnnoAccademico != "2023/2024" ||
			d.Orario == nil || *d.Orario != "09:30" || d.Modalita == nil || *d.Modalita != "SCRITTO" ||
			d.Tipologia == nil || *d.Tipologia != "ESAME FINALE" || d.Appello == nil || *d.Appello != "II" ||
			d.Sessione == nil || *d.Sessione != "ESTIVA" || d.Edificio == nil || *d.Edificio != "Ingegneria Didattica" ||
			d.Aula == nil || *d.Aula != "Aula 7" || d.Comunicazioni != nil ||
			d.NumeroPrenotazione == nil || *d.NumeroPrenotazione != "9001" ||
			len(d.Moduli) != 1 {
			t.Fatalf("dettaglio = %+v", d)
		}
		bbExpectDateInDays(t, "dettaglio.dataEsame", *d.DataEsame, 21)
		bbExpectDateInDays(t, "dettaglio.inizioPrenotazione", *d.InizioPrenotazione, -10)
		bbExpectDateInDays(t, "dettaglio.finePrenotazione", *d.FinePrenotazione, 16)
		m := d.Moduli[0]
		if m.Nome == nil || *m.Nome != "Reti di Calcolatori" || m.Docente == nil || *m.Docente != "BIANCHI LUCA" ||
			m.SSD == nil || *m.SSD != "ING-INF/03" || m.CFU == nil || *m.CFU != 9 {
			t.Fatalf("dettaglio module = %+v", m)
		}
	})

	t.Run("/prenotazioni/dossier", func(t *testing.T) {
		q := url.Values{"id": {"9001"}, "index": {"0"}, "ordine": {"12"}}
		var out struct {
			Dettaglio bbPrenotazioneDettaglio `json:"dettaglio"`
			Tentativi *struct {
				Codice     string           `json:"codice"`
				Nome       string           `json:"nome"`
				Tentativi  []map[string]any `json:"tentativi"`
				SuperatoAl *int             `json:"superatoAl"`
			} `json:"tentativi"`
			Info *struct {
				Obiettivi *string           `json:"obiettivi"`
				Moduli    []json.RawMessage `json:"moduli"`
			} `json:"info"`
			Giorni *int `json:"giorni"`
		}
		bbGetJSON(t, srv, bbURL("/prenotazioni/dossier", q), token, &out)
		if out.Dettaglio.Insegnamento == nil || *out.Dettaglio.Insegnamento != "Reti di Calcolatori" ||
			out.Dettaglio.Aula == nil || *out.Dettaglio.Aula != "Aula 7" {
			t.Fatalf("dossier dettaglio = %+v", out.Dettaglio)
		}
		if out.Tentativi == nil || out.Tentativi.Codice != "8039299" || len(out.Tentativi.Tentativi) != 2 ||
			out.Tentativi.SuperatoAl != nil {
			t.Fatalf("dossier tentativi = %+v", out.Tentativi)
		}
		if out.Info == nil || out.Info.Obiettivi == nil || !strings.Contains(*out.Info.Obiettivi, "Conoscere i protocolli di rete") ||
			out.Info.Moduli == nil || len(out.Info.Moduli) != 0 {
			t.Fatalf("dossier info = %+v", out.Info)
		}
		if out.Giorni == nil || out.Dettaglio.DataEsame == nil {
			t.Fatalf("dossier giorni = %v", out.Giorni)
		}
		exam := bbParseDate(t, "dossier dataEsame", *out.Dettaglio.DataEsame)
		today := bbParseDate(t, "today", bbTodayUTC())
		wantDays := int(math.Round(exam.Sub(today).Hours() / 24))
		if *out.Giorni != wantDays {
			t.Fatalf("dossier giorni = %d, want %d", *out.Giorni, wantDays)
		}
	})

	t.Run("/prenotazioni/ricevuta", func(t *testing.T) {
		q := url.Values{"id": {"9001"}, "index": {"0"}, "ordine": {"12"}}
		res, body := bbDo(t, srv, http.MethodGet, bbURL("/prenotazioni/ricevuta", q), bbReq{token: token})
		bbExpectStatus(t, res, body, http.StatusOK)
		bbAssertPDF(t, res, body, "prenotazione-9001.pdf", "Delphee demo - prenotazione fittizia")
	})

	t.Run("/tasse/ricevuta", func(t *testing.T) {
		q := url.Values{"bollettinoId": {"1001"}, "rataId": {"1"}, "aa": {"2023/2024"}}
		res, body := bbDo(t, srv, http.MethodGet, bbURL("/tasse/ricevuta", q), bbReq{token: token})
		bbExpectStatus(t, res, body, http.StatusOK)
		bbAssertPDF(t, res, body, "ricevuta-1001.pdf", "Delphee demo - ricevuta fittizia")
	})

	t.Run("/certificati/stampa", func(t *testing.T) {
		q := url.Values{"path": {"certificatoIscrizione.jsp"}, "tipo": {"N"}}
		res, body := bbDo(t, srv, http.MethodGet, bbURL("/certificati/stampa", q), bbReq{token: token})
		bbExpectStatus(t, res, body, http.StatusOK)
		bbAssertPDF(t, res, body, "certificatoIscrizione", "Delphee demo - certificato fittizio")
	})

	t.Run("/prenotazioni/calendario.ics", func(t *testing.T) {
		var bookings struct {
			Prenotazioni []struct {
				DataEsame *string `json:"dataEsame"`
			} `json:"prenotazioni"`
		}
		bbGetJSON(t, srv, "/prenotazioni", token, &bookings)
		res, body := bbDo(t, srv, http.MethodGet, "/prenotazioni/calendario.ics", bbReq{token: token})
		bbExpectStatus(t, res, body, http.StatusOK)
		if ct := strings.ToLower(res.Header.Get("Content-Type")); !strings.Contains(ct, "text/calendar") {
			t.Fatalf("Content-Type = %q, want text/calendar", ct)
		}
		disp := res.Header.Get("Content-Disposition")
		if !strings.Contains(disp, "attachment") || !strings.Contains(disp, "esami-prenotati.ics") {
			t.Fatalf("Content-Disposition = %q", disp)
		}
		lines := bbAssertCalendar(t, body)
		calendarName := strings.Join(lines, "\n")
		if !strings.Contains(calendarName, "X-WR-CALNAME:Esami prenotati") {
			t.Fatalf("calendar missing name:\n%s", calendarName)
		}
		examDate := *bookings.Prenotazioni[0].DataEsame
		compact := strings.ReplaceAll(examDate, "-", "")
		for _, want := range []string{
			"SUMMARY:Esame: Reti di Calcolatori",
			"DTSTART;TZID=Europe/Rome:" + compact + "T093000",
			"DURATION:PT2H",
			"LOCATION:Ingegneria Didattica\\, Aula 7",
			"Prenotazione n. 9001",
			"Docente: BIANCHI LUCA",
			"SCRITTO",
		} {
			if !strings.Contains(calendarName, want) {
				t.Fatalf("ICS missing %q:\n%s", want, calendarName)
			}
		}
		wantEvents := 1
		if examDate := "2024-06-10"; bbTodayUTC() < examDate {
			wantEvents = 2
		}
		if got := bbCountPrefix(lines, "BEGIN:VEVENT"); got != wantEvents {
			t.Fatalf("VEVENT count = %d, want %d", got, wantEvents)
		}
		if wantEvents == 1 && strings.Contains(calendarName, "20240610") {
			t.Fatal("past booking was exported to ICS")
		}
	})

	t.Run("/carriera/sessione.ics", func(t *testing.T) {
		var ps struct {
			Pianificati []struct {
				Appello struct {
					DataEsame *string `json:"dataEsame"`
					Ora       *string `json:"ora"`
				} `json:"appello"`
			} `json:"pianificati"`
		}
		bbGetJSON(t, srv, "/carriera/sessione", token, &ps)
		res, body := bbDo(t, srv, http.MethodGet, "/carriera/sessione.ics", bbReq{token: token})
		bbExpectStatus(t, res, body, http.StatusOK)
		if ct := strings.ToLower(res.Header.Get("Content-Type")); !strings.Contains(ct, "text/calendar") {
			t.Fatalf("Content-Type = %q, want text/calendar", ct)
		}
		disp := res.Header.Get("Content-Disposition")
		if !strings.Contains(disp, "attachment") || !strings.Contains(disp, "sessione-pianificata.ics") {
			t.Fatalf("Content-Disposition = %q", disp)
		}
		lines := bbAssertCalendar(t, body)
		joined := strings.Join(lines, "\n")
		if !strings.Contains(joined, "X-WR-CALNAME:Sessione pianificata") {
			t.Fatalf("missing calendar name:\n%s", joined)
		}
		if got := bbCountPrefix(lines, "BEGIN:VEVENT"); got != 2 {
			t.Fatalf("VEVENT count = %d, want 2", got)
		}
		if !strings.Contains(joined, "SUMMARY:Esame: Reti di Calcolatori") ||
			!strings.Contains(joined, "SUMMARY:Esame (da prenotare): Ingegneria del Software") {
			t.Fatalf("missing planned event summaries:\n%s", joined)
		}
		for _, p := range ps.Pianificati {
			date := strings.ReplaceAll(*p.Appello.DataEsame, "-", "")
			tm := strings.ReplaceAll(*p.Appello.Ora, ":", "") + "00"
			start := "DTSTART;TZID=Europe/Rome:" + date + "T" + tm
			if !strings.Contains(joined, start) {
				t.Fatalf("ICS missing planned start %q:\n%s", start, joined)
			}
		}

		// escludi removes the planned events from the export too.
		res, body = bbDo(t, srv, http.MethodGet, "/carriera/sessione.ics?escludi=8039299,8039300", bbReq{token: token})
		bbExpectStatus(t, res, body, http.StatusOK)
		lines = bbAssertCalendar(t, body)
		if got := bbCountPrefix(lines, "BEGIN:VEVENT"); got != 0 {
			t.Fatalf("excluded session ICS VEVENT count = %d, want 0", got)
		}
	})
}

func TestInvalidParameters(t *testing.T) {
	env := bbNewEnv(t, false)
	srv := env.srv
	token, _ := bbLoginDemo(t, srv)

	cases := []struct {
		name   string
		method string
		target string
		status int
		code   string
	}{
		{"info missing id", http.MethodGet, "/appelli/info", 400, "invalid_insegnamento"},
		{"info non numeric", http.MethodGet, "/appelli/info?idCorIns=abc", 400, "invalid_insegnamento"},
		{"info too long", http.MethodGet, "/appelli/info?idCorIns=1234567890123", 400, "invalid_insegnamento"},
		{"piano pdf missing ps", http.MethodGet, "/piano/pdf", 400, "invalid_piano"},
		{"piano pdf bad uuid", http.MethodGet, "/piano/pdf?ps=not-a-uuid", 400, "invalid_piano"},
		{"servizio dettaglio missing path", http.MethodGet, "/servizi/dettaglio", 400, "invalid_path"},
		{"servizio dettaglio external path", http.MethodGet, "/servizi/dettaglio?path=%2Fetc%2Fpasswd", 400, "invalid_path"},
		{"servizio dettaglio traversal", http.MethodGet, "/servizi/dettaglio?path=%2Ftotem%2F..%2Fevil.jsp", 400, "invalid_path"},
		{"servizio dettaglio not jsp", http.MethodGet, "/servizi/dettaglio?path=%2Ftotem%2Ffoo.txt", 400, "invalid_path"},
		{"servizio genera missing", http.MethodPost, "/servizi/genera", 400, "invalid_path"},
		{"servizio genera bad ctx", http.MethodPost, "/servizi/genera?path=%2Ftotem%2Fx.jsp&ctx=%2Fevil%2Fy.jsp", 400, "invalid_path"},
		{"servizio genera bad action", http.MethodPost, "/servizi/genera?path=%2Ftotem%2Fx.txt&ctx=%2Ftotem%2Fy.jsp", 400, "invalid_path"},
		{"dettaglio missing ref", http.MethodGet, "/prenotazioni/dettaglio", 400, "invalid_prenotazione"},
		{"dettaglio non numeric", http.MethodGet, "/prenotazioni/dettaglio?id=abc&index=0&ordine=1", 400, "invalid_prenotazione"},
		{"dossier incomplete ref", http.MethodGet, "/prenotazioni/dossier?id=1&index=0", 400, "invalid_prenotazione"},
		{"ricevuta empty ordine", http.MethodGet, "/prenotazioni/ricevuta?id=1&index=0&ordine=", 400, "invalid_prenotazione"},
		{"tasse ricevuta missing bollettinoId", http.MethodGet, "/tasse/ricevuta", 400, "missing_bollettinoId"},
		{"tasse ricevuta empty bollettinoId", http.MethodGet, "/tasse/ricevuta?bollettinoId=", 400, "missing_bollettinoId"},
		{"cert stampa missing path", http.MethodGet, "/certificati/stampa", 400, "missing_path"},
		{"cert stampa traversal", http.MethodGet, "/certificati/stampa?path=..%2Fevil.jsp", 400, "invalid_path"},
		{"cert stampa subdir", http.MethodGet, "/certificati/stampa?path=sub%2Fcert.jsp", 400, "invalid_path"},
		{"cert stampa non jsp", http.MethodGet, "/certificati/stampa?path=cert.txt", 400, "invalid_path"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, body := bbDo(t, srv, tc.method, tc.target, bbReq{token: token})
			bbExpectJSONError(t, res, body, tc.status, tc.code)
		})
	}
}

func TestDemoMirrorRoutes(t *testing.T) {
	env := bbNewEnv(t, false)
	srv := env.srv
	token, cookie := bbLoginDemo(t, srv)

	checkDemoHTML := func(t *testing.T, res *http.Response, body []byte) {
		t.Helper()
		bbExpectStatus(t, res, body, http.StatusOK)
		if ct := strings.ToLower(res.Header.Get("Content-Type")); !strings.Contains(ct, "text/html") {
			t.Fatalf("Content-Type = %q, want text/html", ct)
		}
		if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Fatalf("mirror CSP = %q, want frame-ancestors 'none'", csp)
		}
		bodyText := string(body)
		if !strings.Contains(bodyText, "<h1>Demo</h1>") ||
			!strings.Contains(bodyText, "L'utente demo non apre pagine reali di Delphi o GOMP.") {
			t.Fatalf("unexpected demo mirror body: %q", bodyText)
		}
		if loc := res.Header.Get("Location"); loc != "" {
			t.Fatalf("demo mirror unexpectedly redirected to %q", loc)
		}
	}

	t.Run("totem GET bearer", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodGet, "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp?Entra=demo", bbReq{token: token})
		checkDemoHTML(t, res, body)
	})
	t.Run("totem GET cookie", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodGet, "/totem/jsp/prenotazioni/menuPrenotazioni.jsp", bbReq{cookieToken: cookie.Value})
		checkDemoHTML(t, res, body)
	})
	t.Run("totem POST form body", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodPost, "/totem/jsp/prenotazioni/calendarioEsami.jsp", bbReq{
			token:       token,
			body:        []byte("anno=2024%2F2025&sessione=TUTTE"),
			contentType: "application/x-www-form-urlencoded",
		})
		checkDemoHTML(t, res, body)
	})
	t.Run("totem unauthenticated", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodGet, "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp", bbReq{})
		bbExpectJSONError(t, res, body, http.StatusUnauthorized, "no_session")
	})

	// Every prefix registered by routes.ts, both the exact prefix and a child path.
	prefixes := []string{
		"/WorkFlow2011", "/Questionari", "/Scripts", "/CSS", "/images", "/ig_res",
		"/ScriptResource.axd", "/WebResource.axd",
	}
	for _, prefix := range prefixes {
		for _, target := range []string{prefix, prefix + "/demo-probe"} {
			t.Run("GOMP "+target, func(t *testing.T) {
				res, body := bbDo(t, srv, http.MethodGet, target, bbReq{token: token})
				checkDemoHTML(t, res, body)
			})
		}
	}
	t.Run("GOMP composer path POST", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodPost, "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx", bbReq{
			token:       token,
			body:        []byte("__VIEWSTATE=demo"),
			contentType: "application/x-www-form-urlencoded",
			headers: map[string]string{
				"X-MicrosoftAjax":  "Delta=true",
				"X-Requested-With": "XMLHttpRequest",
			},
		})
		checkDemoHTML(t, res, body)
	})
	t.Run("GOMP unauthenticated", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodGet, "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx", bbReq{})
		bbExpectJSONError(t, res, body, http.StatusUnauthorized, "no_session")
	})
	t.Run("GOMP cookie auth", func(t *testing.T) {
		res, body := bbDo(t, srv, http.MethodGet, "/CSS/site.css", bbReq{cookieToken: cookie.Value})
		checkDemoHTML(t, res, body)
	})
}
