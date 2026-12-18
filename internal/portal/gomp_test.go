package portal

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPortalGompOpenGetProxyClose(t *testing.T) {
	var followed atomic.Int32
	var ssoCalls atomic.Int32
	var getCalls atomic.Int32
	release := make(chan struct{})
	defer close(release)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Logon.aspx":
			ssoCalls.Add(1)
			if r.URL.Query().Get("SSO") != "token" {
				t.Errorf("SSO query = %q", r.URL.RawQuery)
			}
			http.SetCookie(w, &http.Cookie{Name: "Gomp2011Logon", Value: "abc", Path: "/"})
			http.Redirect(w, r, "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx", http.StatusFound)
		case "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx":
			if !strings.Contains(r.Header.Get("Cookie"), "Gomp2011Logon=abc") {
				t.Errorf("GET cookie = %q", r.Header.Get("Cookie"))
			}
			if r.Header.Get("Accept") != fetchAccept {
				t.Errorf("GET accept = %q", r.Header.Get("Accept"))
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html>piani</html>")
		case "/redirect":
			getCalls.Add(1)
			http.Redirect(w, r, "/WorkFlow2011/final?x=1", http.StatusFound)
		case "/WorkFlow2011/final":
			if !strings.Contains(r.Header.Get("Cookie"), "Gomp2011Logon=abc") {
				t.Errorf("final cookie = %q", r.Header.Get("Cookie"))
			}
			_, _ = io.WriteString(w, "final body")
		case "/proxy":
			if r.Method != http.MethodPost {
				t.Errorf("proxy method = %s", r.Method)
			}
			if r.Header.Get("X-Requested-With") != "XMLHttpRequest" {
				t.Errorf("x-requested-with = %q", r.Header.Get("X-Requested-With"))
			}
			if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
				t.Errorf("content-type = %q", r.Header.Get("Content-Type"))
			}
			if r.Header.Get("Accept") != "*/*" {
				t.Errorf("proxy accept = %q", r.Header.Get("Accept"))
			}
			if !strings.Contains(r.Header.Get("Cookie"), "Gomp2011Logon=abc") {
				t.Errorf("proxy cookie = %q", r.Header.Get("Cookie"))
			}
			body, _ := io.ReadAll(r.Body)
			if string(body) != "x=1" {
				t.Errorf("proxy body = %q", body)
			}
			w.Header().Set("Location", "/proxy-target")
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusFound)
			_, _ = io.WriteString(w, "pbody")
		case "/proxy-target":
			followed.Add(1)
			_, _ = io.WriteString(w, "no")
		case "/evil":
			http.Redirect(w, r, "http://evil.invalid/x", http.StatusFound)
		case "/missing":
			http.NotFound(w, r)
		case "/nocookie":
			_, _ = io.WriteString(w, "no cookie")
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-release:
			}
		case "/relogin":
			ssoCalls.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "Gomp2011Logon", Value: "second", Path: "/"})
			_, _ = io.WriteString(w, "relogin")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	g := NewGomp()
	defer g.Close()
	if _, err := g.Get(context.Background(), "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx"); err == nil {
		t.Fatal("Get before Open expected error")
	}
	if _, err := g.Proxy(context.Background(), http.MethodGet, "/x", nil, nil); err == nil {
		t.Fatal("Proxy before Open expected error")
	}

	if err := g.Open(context.Background(), srv.URL+"/Logon.aspx?SSO=token"); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if ssoCalls.Load() != 1 {
		t.Fatalf("sso calls = %d", ssoCalls.Load())
	}
	res, err := g.Get(context.Background(), "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if res.Status != 200 || res.Text != "<html>piani</html>" || res.ContentType != "text/html" {
		t.Fatalf("Get response = %+v", res)
	}

	res, err = g.Get(context.Background(), "/redirect")
	if err != nil {
		t.Fatalf("Get redirect: %v", err)
	}
	if res.Text != "final body" || res.Location != "/WorkFlow2011/final?x=1" || getCalls.Load() != 1 {
		t.Fatalf("Get redirect response = %+v", res)
	}

	h := make(http.Header)
	h.Set("X-Requested-With", "XMLHttpRequest")
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err = g.Proxy(context.Background(), http.MethodPost, "/proxy", h, []byte("x=1"))
	if err != nil {
		t.Fatalf("Proxy: %v", err)
	}
	if res.Status != http.StatusFound || res.Location != "/proxy-target" || string(res.Body) != "pbody" {
		t.Fatalf("Proxy response = %+v", res)
	}
	if followed.Load() != 0 {
		t.Fatalf("Proxy followed redirect (%d)", followed.Load())
	}

	res, err = g.Proxy(context.Background(), http.MethodGet, "/missing", nil, nil)
	if err != nil {
		t.Fatalf("Proxy 404 should pass through: %v", err)
	}
	if res.Status != 404 {
		t.Fatalf("Proxy 404 status = %d", res.Status)
	}
	if _, err := g.Get(context.Background(), "/missing"); err == nil {
		t.Fatal("Get 404 expected error")
	}

	if _, err := g.Get(context.Background(), "/evil"); err == nil {
		t.Fatal("Get cross-origin redirect expected error")
	}
	for _, bad := range []string{"http://evil.invalid/x", "//evil.invalid/x", "ftp://evil.invalid/x"} {
		if _, err := g.Get(context.Background(), bad); err == nil {
			t.Fatalf("Get %q expected destination error", bad)
		}
		if _, err := g.Proxy(context.Background(), http.MethodGet, bad, nil, nil); err == nil {
			t.Fatalf("Proxy %q expected destination error", bad)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := g.Get(ctx, "/slow"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Get slow error = %v, want deadline exceeded", err)
	}

	// Close clears the session but allows a later Open.
	g.Close()
	g.Close()
	if _, err := g.Get(context.Background(), "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx"); err == nil {
		t.Fatal("Get after Close expected error")
	}
	if err := g.Open(context.Background(), srv.URL+"/relogin"); err != nil {
		t.Fatalf("Open after Close: %v", err)
	}

	// Reopening replaces the previous session and its cookies.
	if err := g.Open(context.Background(), srv.URL+"/Logon.aspx?SSO=token"); err != nil {
		t.Fatalf("second Open: %v", err)
	}
	res, err = g.Get(context.Background(), "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx")
	if err != nil || res.Text != "<html>piani</html>" {
		t.Fatalf("Get after second Open = %+v, err=%v", res, err)
	}
}

func TestPortalGompOpenValidationAndSSORefusal(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/nocookie":
			requests.Add(1)
			_, _ = io.WriteString(w, "refused")
		case "/bounce":
			requests.Add(1)
			http.Redirect(w, r, "http://evil.invalid/x", http.StatusFound)
		default:
			requests.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	g := NewGomp()
	defer g.Close()
	for _, bad := range []string{
		"",
		"not a url",
		"ftp://example.com/Logon.aspx",
		"http://user:pass@example.com/Logon.aspx",
		"/relative/Logon.aspx",
	} {
		if err := g.Open(context.Background(), bad); err == nil {
			t.Fatalf("Open(%q) expected error", bad)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("invalid Open issued %d requests", requests.Load())
	}

	if err := g.Open(context.Background(), srv.URL+"/nocookie"); err == nil || !strings.Contains(err.Error(), "SSO refused") {
		t.Fatalf("Open no cookie error = %v", err)
	}
	if _, err := g.Get(context.Background(), "/x"); err == nil {
		t.Fatal("failed Open left session open")
	}
	if err := g.Open(context.Background(), srv.URL+"/bounce"); err == nil {
		t.Fatal("Open cross-origin redirect expected error")
	}
}
