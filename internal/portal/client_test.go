package portal

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	portalTestLoginPage = `<form><input type="password" name="password"/></form>`
	portalTestDashboard = `<html><body>Benvenuto studente</body></html>`
)

func portalTestFastClient(base string) *Client {
	c := New(base)
	c.pace.minGap = 0
	c.sleep = func(ctx context.Context, _ time.Duration) error {
		return ctx.Err()
	}
	return c
}

// portalTestDelphiServer serves the warmup and login endpoints and delegates other
// paths to routes. Login succeeds after warmup by setting JSESSIONID.
func portalTestDelphiServer(t *testing.T, routes func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var loginPosts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/totem/jsp/Iscrizioni/autenticazione.jsp":
			http.SetCookie(w, &http.Cookie{Name: "warm", Value: "1", Path: "/"})
			w.Header().Set("Content-Type", "text/html; charset=windows-1252")
			_, _ = io.WriteString(w, "warmup")
		case "/totem/jsp/Iscrizioni/sStudentiLoginIntro.jsp":
			if r.Method != http.MethodPost {
				t.Errorf("login method = %s, want POST", r.Method)
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if r.Form.Get("login") != "0123456" || r.Form.Get("password") != "pw" || r.Form.Get("entra") != "Entra" {
				t.Errorf("unexpected login form: %v", r.Form)
			}
			n := loginPosts.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "s" + string(rune('0'+n)), Path: "/"})
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, portalTestDashboard)
		default:
			if routes == nil {
				http.NotFound(w, r)
				return
			}
			routes(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &loginPosts
}

func portalTestLoggedInClient(t *testing.T, routes func(w http.ResponseWriter, r *http.Request)) (*Client, *httptest.Server, *atomic.Int32) {
	t.Helper()
	srv, posts := portalTestDelphiServer(t, routes)
	c := portalTestFastClient(srv.URL)
	t.Cleanup(c.Close)
	if err := c.Login(context.Background(), "0123456", "pw"); err != nil {
		t.Fatalf("Login: %v", err)
	}
	return c, srv, posts
}

func TestPortalLooksLikeLoginPage(t *testing.T) {
	if !looksLikeLoginPage(portalTestLoginPage) {
		t.Fatal("login form not recognized")
	}
	if !looksLikeLoginPage(`<input name='PASSWORD'>`) {
		t.Fatal("single-quoted password input not recognized")
	}
	if looksLikeLoginPage(`<table><td>Matricola 0123456</td></table>`) {
		t.Fatal("data page misclassified as login page")
	}
	if looksLikeLoginPage(portalTestDashboard) {
		t.Fatal("dashboard misclassified as login page")
	}
}

func TestPortalLoginRetriesHalfLoginThenSucceeds(t *testing.T) {
	var posts atomic.Int32
	var warms atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/totem/jsp/Iscrizioni/autenticazione.jsp":
			warms.Add(1)
			if r.URL.RawQuery != "language=IT" {
				t.Errorf("warmup query = %q", r.URL.RawQuery)
			}
			http.SetCookie(w, &http.Cookie{Name: "warm", Value: "1", Path: "/"})
			_, _ = io.WriteString(w, "warmup")
		case "/totem/jsp/Iscrizioni/sStudentiLoginIntro.jsp":
			if r.Method != http.MethodPost {
				t.Errorf("login method = %s", r.Method)
			}
			if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
				t.Errorf("content-type = %q", r.Header.Get("Content-Type"))
			}
			if !strings.Contains(r.Header.Get("Cookie"), "warm=1") {
				t.Errorf("login POST missing warmup cookie: %q", r.Header.Get("Cookie"))
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if r.Form.Get("login") != "0123456" || r.Form.Get("password") != "pw" || r.Form.Get("entra") != "Entra" {
				t.Errorf("login form = %v", r.Form)
			}
			n := posts.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "x", Path: "/"})
			if n == 1 {
				// Cookie set but Delphi still serves the login form: retryable.
				_, _ = io.WriteString(w, portalTestLoginPage)
				return
			}
			_, _ = io.WriteString(w, portalTestDashboard)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := portalTestFastClient(srv.URL)
	defer c.Close()
	if err := c.Login(context.Background(), "0123456", "pw"); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if got := posts.Load(); got != 2 {
		t.Fatalf("login POST attempts = %d, want 2", got)
	}
	if got := warms.Load(); got != 2 {
		t.Fatalf("warmup GET attempts = %d, want 2", got)
	}
	if !c.loggedIn || c.creds == nil {
		t.Fatal("session not marked logged in with retained credentials")
	}
}

func TestPortalLoginRejectsBadCredentialsWithoutRetry(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/totem/jsp/Iscrizioni/autenticazione.jsp":
			http.SetCookie(w, &http.Cookie{Name: "warm", Value: "1", Path: "/"})
			_, _ = io.WriteString(w, "warmup")
		case "/totem/jsp/Iscrizioni/sStudentiLoginIntro.jsp":
			posts.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "bad", Path: "/"})
			_, _ = io.WriteString(w, "credenziali errate "+portalTestLoginPage)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := portalTestFastClient(srv.URL)
	defer c.Close()
	err := c.Login(context.Background(), "0123456", "wrong")
	if !errors.Is(err, ErrCredentials) || err != ErrCredentials {
		t.Fatalf("Login error = %v, want ErrCredentials", err)
	}
	if got := posts.Load(); got != 1 {
		t.Fatalf("login POST attempts = %d, want 1 (no retry)", got)
	}
	if c.loggedIn {
		t.Fatal("failed login marked logged in")
	}
}

func TestPortalLoginRejectsWhenNoCookieWasSet(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/totem/jsp/Iscrizioni/autenticazione.jsp":
			_, _ = io.WriteString(w, "warmup")
		case "/totem/jsp/Iscrizioni/sStudentiLoginIntro.jsp":
			posts.Add(1)
			_, _ = io.WriteString(w, portalTestDashboard)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := portalTestFastClient(srv.URL)
	defer c.Close()
	if err := c.Login(context.Background(), "0123456", "pw"); !errors.Is(err, ErrCredentials) {
		t.Fatalf("Login error = %v, want ErrCredentials", err)
	}
	if got := posts.Load(); got != 1 {
		t.Fatalf("login attempts = %d, want 1", got)
	}
}

func TestPortalFetchGETPOSTRedirectAndCookies(t *testing.T) {
	var doneCalls atomic.Int32
	c, srv, _ := portalTestLoggedInClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/get":
			if r.Method != http.MethodGet {
				t.Errorf("/get method = %s", r.Method)
			}
			if r.URL.RawQuery != "a=1&b=2" {
				t.Errorf("/get query = %q", r.URL.RawQuery)
			}
			if !strings.Contains(r.Header.Get("Cookie"), "JSESSIONID=s1") {
				t.Errorf("/get cookie = %q", r.Header.Get("Cookie"))
			}
			if !strings.HasPrefix(r.Header.Get("User-Agent"), "Mozilla/5.0") {
				t.Errorf("/get user-agent = %q", r.Header.Get("User-Agent"))
			}
			if r.Header.Get("Accept") != fetchAccept {
				t.Errorf("/get accept = %q", r.Header.Get("Accept"))
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html><body>ok get</body></html>")
		case "/post":
			if r.Method != http.MethodPost {
				t.Errorf("/post method = %s", r.Method)
			}
			if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
				t.Errorf("/post content-type = %q", r.Header.Get("Content-Type"))
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if r.Form.Get("x") != "1" || r.Form.Get("y") != "hello world" {
				t.Errorf("/post form = %v", r.Form)
			}
			http.Redirect(w, r, "/done?z=1", http.StatusFound)
		case "/done":
			doneCalls.Add(1)
			if r.Method != http.MethodGet {
				t.Errorf("redirected method = %s, want GET", r.Method)
			}
			if r.Header.Get("Content-Type") != "" {
				t.Errorf("redirected request kept content-type %q", r.Header.Get("Content-Type"))
			}
			if !strings.Contains(r.Header.Get("Cookie"), "JSESSIONID=s1") {
				t.Errorf("redirected cookie = %q", r.Header.Get("Cookie"))
			}
			body, _ := io.ReadAll(r.Body)
			if len(body) != 0 {
				t.Errorf("redirected GET body = %q", body)
			}
			_, _ = io.WriteString(w, "done")
		default:
			http.NotFound(w, r)
		}
	})

	res, err := c.Fetch(context.Background(), "/get?a=1&b=2", nil)
	if err != nil {
		t.Fatalf("GET Fetch: %v", err)
	}
	if res.Status != 200 || !strings.Contains(res.Text, "ok get") || res.Location != "/get?a=1&b=2" {
		t.Fatalf("GET response = %+v", res)
	}

	// Same server URL absolute same-origin path is accepted too.
	abs := srv.URL + "/post"
	res, err = c.Fetch(context.Background(), abs, url.Values{"x": {"1"}, "y": {"hello world"}})
	if err != nil {
		t.Fatalf("POST Fetch: %v", err)
	}
	if res.Status != 200 || res.Text != "done" || res.Location != "/done?z=1" {
		t.Fatalf("POST response = %+v", res)
	}
	if doneCalls.Load() != 1 {
		t.Fatalf("/done calls = %d", doneCalls.Load())
	}
}

func TestPortalFetchReloginsOnLoginPageAndAuthLoss(t *testing.T) {
	var pageCalls atomic.Int32
	var authCalls atomic.Int32
	var pdfCalls atomic.Int32
	c, _, posts := portalTestLoggedInClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			if pageCalls.Add(1) == 1 {
				w.Header().Set("Content-Type", "text/html")
				_, _ = io.WriteString(w, portalTestLoginPage)
				return
			}
			_, _ = io.WriteString(w, "fresh data")
		case "/auth":
			if authCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, "auth recovered")
		case "/pdf":
			w.Header().Set("Content-Type", "text/html")
			if pdfCalls.Add(1) == 1 {
				_, _ = io.WriteString(w, portalTestLoginPage)
				return
			}
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("%PDF-1.4 real"))
		case "/alwayslogin":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, portalTestLoginPage)
		default:
			http.NotFound(w, r)
		}
	})

	res, err := c.Fetch(context.Background(), "/page", nil)
	if err != nil {
		t.Fatalf("Fetch login page recovery: %v", err)
	}
	if res.Text != "fresh data" {
		t.Fatalf("page text = %q", res.Text)
	}
	if pageCalls.Load() != 2 || posts.Load() != 2 {
		t.Fatalf("page calls=%d login posts=%d, want 2/2", pageCalls.Load(), posts.Load())
	}

	res, err = c.Fetch(context.Background(), "/auth", nil)
	if err != nil {
		t.Fatalf("Fetch auth recovery: %v", err)
	}
	if res.Text != "auth recovered" || authCalls.Load() != 2 || posts.Load() != 3 {
		t.Fatalf("auth recovery response=%q calls=%d posts=%d", res.Text, authCalls.Load(), posts.Load())
	}

	res, err = c.Fetch(context.Background(), "/pdf", nil)
	if err != nil {
		t.Fatalf("Fetch PDF recovery: %v", err)
	}
	if res.ContentType != "application/pdf" || string(res.Body) != "%PDF-1.4 real" || pdfCalls.Load() != 2 || posts.Load() != 4 {
		t.Fatalf("pdf response=%+v calls=%d posts=%d", res, pdfCalls.Load(), posts.Load())
	}

	if _, err := c.Fetch(context.Background(), "/alwayslogin", nil); err == nil {
		t.Fatal("Fetch always-login expected error")
	}
}

func TestPortalFetchRejectsCrossOriginRedirect(t *testing.T) {
	c, _, _ := portalTestLoggedInClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross":
			http.Redirect(w, r, "http://evil.invalid/steal", http.StatusFound)
		case "/scheme":
			http.Redirect(w, r, "//evil.invalid/steal", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	})
	for _, path := range []string{"/cross", "/scheme"} {
		if _, err := c.Fetch(context.Background(), path, nil); err == nil {
			t.Fatalf("Fetch %s expected destination error", path)
		}
	}
}

func TestPortalProxyNoRedirectHeadersCookiesAndRelogin(t *testing.T) {
	var followed atomic.Int32
	var bounceCalls atomic.Int32
	var redirectBounceCalls atomic.Int32
	var srv *httptest.Server
	c, srv, posts := portalTestLoggedInClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/proxy":
			if r.Method != http.MethodPost {
				t.Errorf("proxy method = %s", r.Method)
			}
			if r.URL.RawQuery != "q=1" {
				t.Errorf("proxy query = %q", r.URL.RawQuery)
			}
			if r.Header.Get("X-Microsoftajax") != "Delta=true" {
				t.Errorf("x-microsoftajax = %q", r.Header.Get("X-Microsoftajax"))
			}
			if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
				t.Errorf("content-type = %q", r.Header.Get("Content-Type"))
			}
			if r.Header.Get("Accept") != "*/*" {
				t.Errorf("accept = %q", r.Header.Get("Accept"))
			}
			if r.Host != strings.TrimPrefix(srv.URL, "http://") {
				t.Errorf("host = %q", r.Host)
			}
			if !strings.Contains(r.Header.Get("Cookie"), "JSESSIONID=s1") {
				t.Errorf("cookie = %q", r.Header.Get("Cookie"))
			}
			body, _ := io.ReadAll(r.Body)
			if string(body) != "custom=body" {
				t.Errorf("body = %q", body)
			}
			http.SetCookie(w, &http.Cookie{Name: "proxied", Value: "yes", Path: "/"})
			w.Header().Set("Location", "/not-followed")
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusFound)
			_, _ = io.WriteString(w, "redirect-body")
		case "/not-followed", "/proxy-target":
			followed.Add(1)
			_, _ = io.WriteString(w, "should not happen")
		case "/after":
			if !strings.Contains(r.Header.Get("Cookie"), "proxied=yes") {
				t.Errorf("cookie from 302 not ingested: %q", r.Header.Get("Cookie"))
			}
			_, _ = io.WriteString(w, "after")
		case "/loginbounce":
			if bounceCalls.Add(1) == 1 {
				w.Header().Set("Content-Type", "text/html")
				_, _ = io.WriteString(w, portalTestLoginPage)
				return
			}
			_, _ = io.WriteString(w, "recovered")
		case "/redirectbounce":
			if redirectBounceCalls.Add(1) == 1 {
				w.Header().Set("Location", "/totem/jsp/Iscrizioni/sStudentiLoginIntro.jsp")
				w.WriteHeader(http.StatusFound)
				return
			}
			_, _ = io.WriteString(w, "redirect recovered")
		default:
			http.NotFound(w, r)
		}
	})

	h := make(http.Header)
	h.Set("X-Microsoftajax", "Delta=true")
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	h.Set("Host", "evil.invalid")
	res, err := c.Proxy(context.Background(), http.MethodPost, "/proxy?q=1", h, []byte("custom=body"))
	if err != nil {
		t.Fatalf("Proxy: %v", err)
	}
	if res.Status != http.StatusFound || res.Location != "/not-followed" || string(res.Body) != "redirect-body" {
		t.Fatalf("Proxy response = %+v", res)
	}
	if followed.Load() != 0 {
		t.Fatalf("Proxy followed redirect (%d calls)", followed.Load())
	}

	res, err = c.Proxy(context.Background(), http.MethodGet, "/after", nil, nil)
	if err != nil || res.Text != "after" {
		t.Fatalf("Proxy after = %+v, err=%v", res, err)
	}

	res, err = c.Proxy(context.Background(), http.MethodGet, "/loginbounce", nil, nil)
	if err != nil || res.Text != "recovered" {
		t.Fatalf("Proxy login bounce = %+v, err=%v", res, err)
	}
	if bounceCalls.Load() != 2 || posts.Load() != 2 {
		t.Fatalf("login bounce calls=%d posts=%d, want 2/2", bounceCalls.Load(), posts.Load())
	}

	res, err = c.Proxy(context.Background(), http.MethodGet, "/redirectbounce", nil, nil)
	if err != nil || res.Text != "redirect recovered" {
		t.Fatalf("Proxy redirect bounce = %+v, err=%v", res, err)
	}
	if redirectBounceCalls.Load() != 2 || posts.Load() != 3 {
		t.Fatalf("redirect bounce calls=%d posts=%d, want 2/3", redirectBounceCalls.Load(), posts.Load())
	}

	for _, bad := range []string{"http://evil.invalid/x", "//evil.invalid/x"} {
		if _, err := c.Proxy(context.Background(), http.MethodGet, bad, nil, nil); err == nil {
			t.Fatalf("Proxy %q expected destination error", bad)
		}
	}
}

func TestPortalResponseDecodingAndBodyBound(t *testing.T) {
	c, _, _ := portalTestLoggedInClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cp1252":
			w.Header().Set("Content-Type", "text/html; charset=windows-1252")
			_, _ = w.Write([]byte("caf\xe9 \x93quote\x94"))
		case "/meta":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><meta charset="windows-1252"></head><body>caf` + "\xe9" + `</body></html>`))
		case "/huge":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write(make([]byte, maxResponseBytes+1))
		default:
			http.NotFound(w, r)
		}
	})

	res, err := c.Fetch(context.Background(), "/cp1252", nil)
	if err != nil {
		t.Fatalf("Fetch cp1252: %v", err)
	}
	if res.Text != "café “quote”" {
		t.Fatalf("decoded text = %q", res.Text)
	}
	if string(res.Body) != "caf\xe9 \x93quote\x94" {
		t.Fatalf("raw body mutated: %q", res.Body)
	}

	res, err = c.Fetch(context.Background(), "/meta", nil)
	if err != nil {
		t.Fatalf("Fetch meta: %v", err)
	}
	if !strings.Contains(res.Text, "café") {
		t.Fatalf("meta decoded text = %q", res.Text)
	}

	if _, err := c.Fetch(context.Background(), "/huge", nil); !errors.Is(err, errBodyTooLarge) {
		t.Fatalf("huge body error = %v, want errBodyTooLarge", err)
	}
}

func TestPortalContextCancellation(t *testing.T) {
	release := make(chan struct{})
	var seen atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/totem/jsp/Iscrizioni/autenticazione.jsp":
			http.SetCookie(w, &http.Cookie{Name: "warm", Value: "1", Path: "/"})
			_, _ = io.WriteString(w, "warmup")
		case "/totem/jsp/Iscrizioni/sStudentiLoginIntro.jsp":
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "s", Path: "/"})
			_, _ = io.WriteString(w, portalTestDashboard)
		case "/slow":
			seen.Store(true)
			select {
			case <-r.Context().Done():
			case <-release:
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer close(release)

	c := portalTestFastClient(srv.URL)
	defer c.Close()
	if err := c.Login(context.Background(), "0123456", "pw"); err != nil {
		t.Fatalf("Login: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Fetch(ctx, "/slow", nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Fetch slow error = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Fetch slow took %v", elapsed)
	}
	if !seen.Load() {
		t.Fatal("server never received /slow")
	}

	// Already-cancelled context aborts Login before any network work.
	canceled, stop := context.WithCancel(context.Background())
	stop()
	fresh := portalTestFastClient(srv.URL)
	defer fresh.Close()
	if err := fresh.Login(canceled, "0123456", "pw"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Login canceled error = %v, want context.Canceled", err)
	}
}

func TestPortalInvalidBaseAndProxyBeforeLogin(t *testing.T) {
	for _, base := range []string{"://bad", "ftp://example.com", "http://user:pass@example.com"} {
		c := New(base)
		if err := c.Login(context.Background(), "0123456", "pw"); err == nil {
			t.Fatalf("New(%q) Login expected error", base)
		}
		c.Close()
	}
	c := New("http://127.0.0.1:1")
	defer c.Close()
	if _, err := c.Fetch(context.Background(), "/x", nil); !errors.Is(err, ErrCredentials) {
		t.Fatalf("Fetch before login error = %v, want ErrCredentials", err)
	}
}

func TestPlanSSOIsNotAnExpiredDelphiSession(t *testing.T) {
	if isDelphiLoginProxyResponse(Response{Status: 302, Location: "https://uniroma2studenti.gomp.it/Logon.aspx?SSO=sample"}) {
		t.Fatal("SSO hop incorrectly triggered Delphi login")
	}
}
