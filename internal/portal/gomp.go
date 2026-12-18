package portal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Gomp is one GOMP session. Open establishes or replaces it through Delphi's
// SSO redirect; the caller decides when to open or reopen it. It is not safe
// for concurrent use.
type Gomp struct {
	scheme string
	host   string
	origin *origin

	cookies   *cookieJar
	transport *http.Transport
	http      *http.Client

	closed bool
}

// NewGomp creates a closed/unopened GOMP client.
func NewGomp() *Gomp {
	g := &Gomp{cookies: newCookieJar()}
	g.transport = newTransport()
	g.http = newHTTPClient(g.transport)
	return g
}

func (g *Gomp) clearSession() {
	g.origin = nil
	g.scheme = ""
	g.host = ""
	if g.cookies != nil {
		g.cookies.clear()
	}
	if g.transport != nil {
		g.transport.CloseIdleConnections()
	}
}

func (g *Gomp) ensureOpen() error {
	if g == nil || g.closed || g.origin == nil {
		return errors.New("gomp not open")
	}
	return nil
}

// Open performs the GOMP SSO handshake. ssoURL is the absolute Location
// Delphi redirected to (Logon.aspx?SSO=<token>). It fails if GOMP refuses the
// token without setting a session cookie.
func (g *Gomp) Open(ctx context.Context, ssoURL string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if g == nil {
		return errors.New("gomp not open")
	}
	if strings.ContainsAny(ssoURL, "\r\n\x00") {
		return errors.New("invalid gomp sso url")
	}
	u, err := url.Parse(ssoURL)
	if err != nil || !u.IsAbs() {
		return errors.New("invalid gomp sso url")
	}
	o, err := newOrigin(u)
	if err != nil {
		return fmt.Errorf("invalid gomp sso url: %w", err)
	}
	target := *u
	target.Fragment = ""
	target.RawFragment = ""
	if target.Path == "" {
		target.Path = "/"
	}

	g.closed = false
	g.clearSession()
	g.origin = &o
	g.scheme = strings.ToLower(u.Scheme)
	g.host = u.Host

	if _, err := g.getFollow(ctx, &target); err != nil {
		g.clearSession()
		g.closed = true
		return err
	}
	if !g.cookies.hasAny() {
		g.clearSession()
		g.closed = true
		return errors.New("gomp SSO refused: no session cookie")
	}
	return nil
}

func gompGetHeaders() http.Header {
	h := make(http.Header)
	h.Set("User-Agent", userAgent)
	h.Set("Accept", fetchAccept)
	return h
}

func gompProxyHeaders() http.Header {
	h := make(http.Header)
	h.Set("User-Agent", userAgent)
	h.Set("Accept", proxyAccept)
	return h
}

func (g *Gomp) getFollow(ctx context.Context, start *url.URL) (Response, error) {
	current := start
	for hop := 0; hop <= gompMaxRedirects; hop++ {
		res, err := doHTTP(ctx, g.http, g.cookies, http.MethodGet, current, gompGetHeaders(), nil, gompGetTimeout)
		if err != nil {
			return Response{}, err
		}
		if res.Status >= 300 && res.Status < 400 && res.Location != "" {
			next, err := resolveTarget(*g.origin, current, res.Location)
			if err != nil {
				return Response{}, err
			}
			if hop >= gompMaxRedirects {
				return Response{}, fmt.Errorf("gomp: too many redirects from %s", safePath(start))
			}
			current = next
			continue
		}
		if res.Status >= 400 {
			return Response{}, fmt.Errorf("gomp %d at %s", res.Status, safePath(current))
		}
		return responseFrom(res, current.RequestURI()), nil
	}
	return Response{}, fmt.Errorf("gomp: too many redirects from %s", safePath(start))
}

// Get performs an authenticated GET on the GOMP origin, following same-origin
// redirects.
func (g *Gomp) Get(ctx context.Context, path string) (Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := g.ensureOpen(); err != nil {
		return Response{}, err
	}
	base := &url.URL{Scheme: g.scheme, Host: g.host, Path: "/"}
	target, err := resolveTarget(*g.origin, base, path)
	if err != nil {
		return Response{}, err
	}
	return g.getFollow(ctx, target)
}

// Proxy forwards one request to GOMP without following redirects.
func (g *Gomp) Proxy(ctx context.Context, method, path string, headers http.Header, body []byte) (Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := g.ensureOpen(); err != nil {
		return Response{}, err
	}
	base := &url.URL{Scheme: g.scheme, Host: g.host, Path: "/"}
	target, err := resolveTarget(*g.origin, base, path)
	if err != nil {
		return Response{}, err
	}
	if method == "" {
		method = http.MethodGet
	}
	h := buildHeaders(gompProxyHeaders(), headers)
	res, err := doHTTP(ctx, g.http, g.cookies, method, target, h, body, gompProxyTimeout)
	if err != nil {
		return Response{}, err
	}
	return responseFrom(res, res.Location), nil
}

// Close tears down the GOMP session. A later Open can establish a new one.
func (g *Gomp) Close() {
	if g == nil {
		return
	}
	g.closed = true
	g.clearSession()
}
