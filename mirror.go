package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strings"

	"github.com/selfxplanatorium/delphee/internal/portal"
)

const (
	mirrorMaxBody   = 8 << 20
	mirrorGOMPBase  = "https://uniroma2studenti.gomp.it"
	mirrorTotemPath = "/totem/"
)

var mirrorGOMPPrefixes = []string{
	"/WorkFlow2011",
	"/Questionari",
	"/Scripts",
	"/CSS",
	"/images",
	"/ig_res",
	"/ScriptResource.axd",
	"/WebResource.axd",
}

var (
	mirrorGOMPHeaders = []string{
		"content-type",
		"x-microsoftajax",
		"x-requested-with",
		"accept",
	}
)

// isMirror reports whether p belongs to one of the two same-origin mirrors.
// Traversal and malformed paths are rejected so the route cannot escape the
// allowed destinations.
func isMirror(p string) bool {
	if p == "" || !strings.HasPrefix(p, "/") {
		return false
	}
	if strings.ContainsAny(p, "\x00\r\n\\") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	clean := path.Clean(p)
	if clean != p && clean+"/" != p {
		return false
	}
	if strings.HasPrefix(p, mirrorTotemPath) {
		return true
	}
	for _, prefix := range mirrorGOMPPrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

func mirrorAllowedHeaders(in http.Header, allowed ...string) http.Header {
	ok := make(map[string]bool, len(allowed))
	for _, name := range allowed {
		ok[strings.ToLower(name)] = true
	}
	out := make(http.Header)
	for name, values := range in {
		if !ok[strings.ToLower(name)] {
			continue
		}
		key := textproto.CanonicalMIMEHeaderKey(name)
		for _, value := range values {
			out.Add(key, value)
		}
	}
	return out
}

func mirrorSameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		mirrorPort(a) == mirrorPort(b)
}

func mirrorPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

func mirrorPathQuery(u *url.URL) string {
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if u.ForceQuery || u.RawQuery != "" {
		return p + "?" + u.RawQuery
	}
	return p
}

func mirrorValidateRef(location string) (*url.URL, error) {
	if strings.ContainsAny(location, "\r\n\x00\\") {
		return nil, errors.New("mirror: invalid redirect")
	}
	ref, err := url.Parse(location)
	if err != nil {
		return nil, errors.New("mirror: invalid redirect")
	}
	if ref.User != nil {
		return nil, errors.New("mirror: invalid redirect")
	}
	return ref, nil
}

// mirrorDelphiLocation rewrites a same-origin Delphi redirect to a local path,
// preserving cross-origin redirects as absolute URLs.
func mirrorDelphiLocation(location, base, reqPath string) (string, error) {
	if location == "" {
		return "", nil
	}
	ref, err := mirrorValidateRef(location)
	if err != nil {
		return "", err
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return "", errors.New("mirror: invalid base URL")
	}
	if reqPath == "" {
		reqPath = "/"
	}
	current := &url.URL{Scheme: baseURL.Scheme, Host: baseURL.Host, Path: reqPath}
	resolved := current.ResolveReference(ref)
	if !strings.EqualFold(resolved.Scheme, "http") && !strings.EqualFold(resolved.Scheme, "https") {
		return "", errors.New("mirror: invalid redirect")
	}
	if mirrorSameOrigin(resolved, baseURL) {
		return mirrorPathQuery(resolved), nil
	}
	return resolved.String(), nil
}

func mirrorIsGOMPHost(host string) bool {
	host = strings.ToLower(host)
	return host == "gomp.it" || strings.HasSuffix(host, ".gomp.it")
}

// mirrorGOMPLocation rewrites redirects to GOMP or Delphi into local mirror
// paths, matching Api.mirrorLocation.
func mirrorGOMPLocation(location, delphiBase, reqPath string) (string, error) {
	if location == "" {
		return "", nil
	}
	ref, err := mirrorValidateRef(location)
	if err != nil {
		return "", err
	}
	base, err := url.Parse(mirrorGOMPBase)
	if err != nil {
		return "", errors.New("mirror: invalid base URL")
	}
	base.Path = reqPath
	resolved := base.ResolveReference(ref)
	if !strings.EqualFold(resolved.Scheme, "http") && !strings.EqualFold(resolved.Scheme, "https") {
		return "", errors.New("mirror: invalid redirect")
	}
	delphi, _ := url.Parse(delphiBase)
	if mirrorIsGOMPHost(resolved.Hostname()) || (delphi != nil && mirrorSameOrigin(resolved, delphi)) {
		return mirrorPathQuery(resolved), nil
	}
	return resolved.String(), nil
}

func mirrorReadBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, mirrorMaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > mirrorMaxBody {
		return nil, errors.New("mirror: request body too large")
	}
	if len(data) == 0 {
		return nil, nil
	}
	return data, nil
}

func mirrorWrite(w http.ResponseWriter, r *http.Request, res portal.Response) error {
	status := res.Status
	if status < 100 || status > 999 {
		status = http.StatusOK
	}
	if res.Location != "" && status >= 300 && status < 400 {
		w.Header().Set("Location", res.Location)
		w.WriteHeader(status)
		return nil
	}
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	if res.ContentType != "" {
		w.Header().Set("Content-Type", res.ContentType)
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead || len(res.Body) == 0 {
		return nil
	}
	_, err := w.Write(res.Body)
	return err
}

func mirrorRespondDemo(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return nil
	}
	_, err := io.WriteString(w, demoMirror)
	return err
}

// The session lock covers opening and replacing its GOMP connection.
func (a *api) mirrorEnsureGOMP(force bool) error {
	if a.s.gomp != nil && !force {
		return nil
	}
	hop, err := a.planSSOHop()
	if err != nil {
		return err
	}
	if !planIsGOMPURL(hop.Location) {
		return errors.New("mirror: piano is not on gomp")
	}
	g := portal.NewGomp()
	if err := g.Open(a.ctx, hop.Location); err != nil {
		g.Close()
		return err
	}
	if a.s.gomp != nil {
		a.s.gomp.Close()
	}
	a.s.gomp = g
	return nil
}

func mirrorIsGOMPLoginBounce(res portal.Response) bool {
	if res.Status < 300 || res.Status >= 400 || res.Location == "" {
		return false
	}
	loc := strings.ToLower(res.Location)
	return strings.Contains(loc, "logon.aspx") || strings.Contains(loc, "sstudentilogin")
}

func (a *api) mirrorProxyGOMP(method, target string, headers http.Header, body []byte) (portal.Response, error) {
	if err := a.mirrorEnsureGOMP(false); err != nil {
		return portal.Response{}, err
	}
	res, err := a.s.gomp.Proxy(a.ctx, method, target, headers, body)
	if err != nil {
		return res, err
	}
	if method == http.MethodGet && mirrorIsGOMPLoginBounce(res) {
		if err := a.mirrorEnsureGOMP(true); err != nil {
			return portal.Response{}, err
		}
		res, err = a.s.gomp.Proxy(a.ctx, method, target, headers, body)
	}
	return res, err
}

// mirror handles both the /totem/* Delphi pass-through and the GOMP mirror
// under the wrapper's origin. It forwards one upstream request without
// following redirects, keeps upstream cookies server-side, and rewrites
// redirects so browser navigation stays inside the mirror.
func (a *api) mirror(w http.ResponseWriter, r *http.Request) error {
	if r == nil || r.URL == nil {
		return errors.New("mirror: invalid request")
	}
	if r.URL.Opaque != "" || !isMirror(r.URL.Path) {
		return fmt.Errorf("mirror: destination not allowed: %s", r.URL.Path)
	}
	if strings.ContainsAny(r.URL.RawQuery, "\r\n\x00") {
		return errors.New("mirror: invalid destination")
	}
	target := r.URL.RequestURI()
	if !strings.HasPrefix(target, "/") {
		return errors.New("mirror: invalid destination")
	}
	body, err := mirrorReadBody(r)
	if err != nil {
		return err
	}
	if a.s.demo {
		return mirrorRespondDemo(w, r)
	}

	var res portal.Response
	if strings.HasPrefix(r.URL.Path, mirrorTotemPath) {
		if a.s.client == nil {
			return errors.New("mirror: portal client unavailable")
		}
		headers := mirrorAllowedHeaders(r.Header, "content-type")
		res, err = a.s.client.Proxy(a.ctx, r.Method, target, headers, body)
		if err != nil {
			return err
		}
		if res.Location != "" {
			location, err := mirrorDelphiLocation(res.Location, a.s.base, r.URL.Path)
			if err != nil {
				return err
			}
			res.Location = location
		}
	} else {
		headers := mirrorAllowedHeaders(r.Header, mirrorGOMPHeaders...)
		res, err = a.mirrorProxyGOMP(r.Method, target, headers, body)
		if err != nil {
			return err
		}
		if res.Location != "" {
			location, err := mirrorGOMPLocation(res.Location, a.s.base, r.URL.Path)
			if err != nil {
				return err
			}
			res.Location = location
		}
	}
	return mirrorWrite(w, r, res)
}
