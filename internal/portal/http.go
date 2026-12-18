package portal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/transform"
)

const (
	userAgent = "Mozilla/5.0 (X11; Linux x86_64) delphi-wrapper/0.1 (student-portal)"

	maxRedirects     = 5
	gompMaxRedirects = 3

	portalRequestTimeout = 30 * time.Second
	gompGetTimeout       = 10 * time.Second
	gompProxyTimeout     = 30 * time.Second

	maxResponseBytes = int64(8 << 20)
	maxRequestBytes  = int64(8 << 20)
)

var (
	// ErrCredentials is returned when Delphi rejects the supplied credentials.
	ErrCredentials = errors.New("invalid_credentials")

	errSessionLost     = errors.New("session_lost")
	errBodyTooLarge    = errors.New("response body too large")
	errRequestTooLarge = errors.New("request body too large")
)

var (
	passwordInputRe   = regexp.MustCompile(`(?i)name=["']?password["']?`)
	credErrorRe       = regexp.MustCompile(`(?i)credenziali errate|password errata|non.*corrett`)
	loginLocationRe   = regexp.MustCompile(`(?i)sStudentiLogin|autenticazione\.jsp`)
	skipForwardHeader = map[string]bool{
		"Host":                true,
		"Connection":          true,
		"Proxy-Connection":    true,
		"Keep-Alive":          true,
		"Proxy-Authenticate":  true,
		"Proxy-Authorization": true,
		"Te":                  true,
		"Trailer":             true,
		"Transfer-Encoding":   true,
		"Upgrade":             true,
		"Content-Length":      true,
	}
)

// Response is one upstream HTTP response. Body is always the raw bytes as
// received. Text is Body decoded according to the response charset.
type Response struct {
	Status      int
	Body        []byte
	Text        string
	ContentType string
	Location    string
}

type retryableError struct {
	err error
}

func (e *retryableError) Error() string { return e.err.Error() }
func (e *retryableError) Unwrap() error { return e.err }

type networkError struct {
	path  string
	cause error
}

func (e *networkError) Error() string { return "network error at " + e.path }
func (e *networkError) Unwrap() error { return e.cause }

type authError struct {
	status int
	path   string
}

func (e *authError) Error() string {
	return fmt.Sprintf("auth %d at %s", e.status, e.path)
}

func isRetryable(err error) bool {
	var r *retryableError
	return errors.As(err, &r)
}

func looksLikeLoginPage(html string) bool {
	return passwordInputRe.MatchString(html)
}

func responseLooksLikeLoginPage(res Response) bool {
	ct := strings.ToLower(res.ContentType)
	if ct != "" && !strings.Contains(ct, "html") && !strings.Contains(ct, "text/") && !strings.Contains(ct, "xml") {
		return false
	}
	return looksLikeLoginPage(res.Text)
}

func safePath(u *url.URL) string {
	if u == nil {
		return "/"
	}
	p := u.EscapedPath()
	if p == "" {
		return "/"
	}
	return p
}

// origin is a normalized scheme/host/port tuple. Default ports are made
// explicit so http://host and http://host:80 compare equal.
type origin struct {
	scheme   string
	hostname string
	port     string
}

func newOrigin(u *url.URL) (origin, error) {
	if u == nil {
		return origin{}, errors.New("invalid destination")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return origin{}, errors.New("unsupported destination scheme")
	}
	if u.User != nil {
		return origin{}, errors.New("destination must not contain user info")
	}
	if u.Opaque != "" || u.Host == "" {
		return origin{}, errors.New("invalid destination host")
	}
	hostname := strings.ToLower(u.Hostname())
	if hostname == "" {
		return origin{}, errors.New("invalid destination host")
	}
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return origin{scheme: scheme, hostname: hostname, port: port}, nil
}

func (o origin) matches(u *url.URL) bool {
	other, err := newOrigin(u)
	if err != nil {
		return false
	}
	return o == other
}

// resolveTarget resolves ref against base and rejects anything outside o.
func resolveTarget(o origin, base *url.URL, ref string) (*url.URL, error) {
	if strings.ContainsAny(ref, "\r\n\x00") {
		return nil, errors.New("invalid destination")
	}
	r, err := url.Parse(ref)
	if err != nil {
		return nil, errors.New("invalid destination")
	}
	resolved := base.ResolveReference(r)
	if resolved.User != nil || !o.matches(resolved) {
		return nil, errors.New("destination not allowed")
	}
	resolved.Fragment = ""
	resolved.RawFragment = ""
	if resolved.Path == "" {
		resolved.Path = "/"
	}
	return resolved, nil
}

type cookieJar struct {
	values map[string]string
	order  []string
}

func newCookieJar() *cookieJar {
	return &cookieJar{values: make(map[string]string)}
}

func (j *cookieJar) ingest(res *http.Response) {
	if j == nil || res == nil {
		return
	}
	for _, c := range res.Cookies() {
		if c.Name == "" {
			continue
		}
		if _, ok := j.values[c.Name]; !ok {
			j.order = append(j.order, c.Name)
		}
		j.values[c.Name] = c.Value
	}
}

func (j *cookieJar) header() string {
	if j == nil || len(j.order) == 0 {
		return ""
	}
	parts := make([]string, 0, len(j.order))
	for _, name := range j.order {
		parts = append(parts, name+"="+j.values[name])
	}
	return strings.Join(parts, "; ")
}

func (j *cookieJar) hasAny() bool {
	return j != nil && len(j.values) > 0
}

func (j *cookieJar) clear() {
	if j == nil {
		return
	}
	j.values = make(map[string]string)
	j.order = nil
}

func normalizeHeaders(caller http.Header) http.Header {
	out := make(http.Header)
	for k, vals := range caller {
		ck := textproto.CanonicalMIMEHeaderKey(k)
		if ck == "" || skipForwardHeader[ck] {
			continue
		}
		for _, v := range vals {
			out.Add(ck, v)
		}
	}
	return out
}

func buildHeaders(defaults, caller http.Header) http.Header {
	call := normalizeHeaders(caller)
	h := make(http.Header)
	for k, vals := range defaults {
		for _, v := range vals {
			h.Add(k, v)
		}
	}
	for k, vals := range call {
		h.Del(k)
		for _, v := range vals {
			h.Add(k, v)
		}
	}
	return h
}

type httpResult struct {
	Status      int
	Body        []byte
	ContentType string
	Location    string
}

func doHTTP(
	ctx context.Context,
	hc *http.Client,
	jar *cookieJar,
	method string,
	u *url.URL,
	headers http.Header,
	body []byte,
	timeout time.Duration,
) (*httpResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if int64(len(body)) > maxRequestBytes {
		return nil, errRequestTooLarge
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, u.String(), reader)
	if err != nil {
		return nil, fmt.Errorf("invalid request at %s", safePath(u))
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	if jar != nil && jar.hasAny() {
		req.Header.Set("Cookie", jar.header())
	}

	res, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("network error at %s: %w", safePath(u), ctx.Err())
		}
		return nil, &retryableError{err: &networkError{path: safePath(u), cause: err}}
	}
	defer res.Body.Close()
	if jar != nil {
		jar.ingest(res)
	}

	if res.ContentLength > maxResponseBytes {
		return nil, errBodyTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("network error at %s: %w", safePath(u), ctx.Err())
		}
		return nil, &retryableError{err: &networkError{path: safePath(u), cause: err}}
	}
	if int64(len(data)) > maxResponseBytes {
		return nil, errBodyTooLarge
	}

	return &httpResult{
		Status:      res.StatusCode,
		Body:        data,
		ContentType: res.Header.Get("Content-Type"),
		Location:    res.Header.Get("Location"),
	}, nil
}

func decodeText(body []byte, contentType string) string {
	if len(body) == 0 || strings.HasPrefix(contentType, "image/") || strings.HasPrefix(contentType, "application/pdf") {
		return ""
	}
	if mediaType, params, err := mime.ParseMediaType(contentType); err == nil {
		if _, ok := params["charset"]; !ok && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")) {
			return string(body)
		}
	}
	enc, _, _ := charset.DetermineEncoding(body, contentType)
	if enc == nil {
		return string(body)
	}
	decoded, err := io.ReadAll(transform.NewReader(bytes.NewReader(body), enc.NewDecoder()))
	if err != nil {
		return string(body)
	}
	return string(decoded)
}

func responseFrom(r *httpResult, location string) Response {
	return Response{
		Status:      r.Status,
		Body:        r.Body,
		Text:        decodeText(r.Body, r.ContentType),
		ContentType: r.ContentType,
		Location:    location,
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
