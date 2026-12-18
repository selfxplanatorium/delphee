package portal

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

const (
	pathWarmup = "/totem/jsp/Iscrizioni/autenticazione.jsp?language=IT"
	pathLogin  = "/totem/jsp/Iscrizioni/sStudentiLoginIntro.jsp"

	fetchAccept     = "text/html,application/xhtml+xml,*/*;q=0.8"
	proxyAccept     = "*/*"
	acceptLanguage  = "it-IT,it;q=0.9,en;q=0.6"
	networkAttempts = 3
)

// Client is one Delphi session. It is not safe for concurrent use: the caller
// serializes operations for each session.
type Client struct {
	scheme string
	host   string
	origin origin

	cookies   *cookieJar
	transport *http.Transport
	http      *http.Client

	creds    *credentials
	loggedIn bool
	closed   bool
	initErr  error

	pace  *throttle
	sleep func(context.Context, time.Duration) error
}

type credentials struct {
	matricola string
	password  string
}

// New creates a Delphi client bound to the origin of base.
func New(base string) *Client {
	c := &Client{
		cookies: newCookieJar(),
		pace:    newThrottle(1200 * time.Millisecond),
		sleep:   sleepContext,
	}
	c.transport = newTransport()
	c.http = newHTTPClient(c.transport)

	u, err := url.Parse(base)
	if err != nil {
		c.initErr = errors.New("invalid base URL")
		return c
	}
	o, err := newOrigin(u)
	if err != nil {
		c.initErr = errors.New("invalid base URL")
		return c
	}
	c.origin = o
	c.scheme = o.scheme
	c.host = u.Host
	return c
}

func newTransport() *http.Transport {
	return &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		DisableCompression:    true,
		ForceAttemptHTTP2:     true,
	}
}

func newHTTPClient(t *http.Transport) *http.Client {
	return &http.Client{
		Transport: t,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (c *Client) ready() error {
	if c == nil || c.closed {
		return errors.New("client closed")
	}
	if c.initErr != nil {
		return c.initErr
	}
	return nil
}

func (c *Client) baseRoot() *url.URL {
	return &url.URL{Scheme: c.scheme, Host: c.host, Path: "/"}
}

func (c *Client) sleepCtx(ctx context.Context, d time.Duration) error {
	if c.sleep != nil {
		return c.sleep(ctx, d)
	}
	return sleepContext(ctx, d)
}

// Login authenticates the session and retains the credentials in memory for
// transparent re-login when Delphi expires the session.
func (c *Client) Login(ctx context.Context, matricola, password string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.ready(); err != nil {
		return err
	}
	c.loggedIn = false
	if err := c.doLogin(ctx, credentials{matricola: matricola, password: password}); err != nil {
		return err
	}
	creds := credentials{matricola: matricola, password: password}
	c.creds = &creds
	c.loggedIn = true
	return nil
}

func (c *Client) doLogin(ctx context.Context, creds credentials) error {
	delay := 500 * time.Millisecond
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := c.attemptLogin(ctx, creds)
		if err == nil {
			return nil
		}
		if !isRetryable(err) {
			return err
		}
		last = err
		if attempt == 2 {
			break
		}
		if err := c.sleepCtx(ctx, delay); err != nil {
			return err
		}
		delay *= 4
	}
	return last
}

func (c *Client) attemptLogin(ctx context.Context, creds credentials) error {
	c.cookies.clear()
	if _, err := c.fetchRaw(ctx, pathWarmup, nil); err != nil {
		return err
	}
	form := url.Values{
		"login":    {creds.matricola},
		"password": {creds.password},
		"entra":    {"Entra"},
	}
	res, err := c.fetchRaw(ctx, pathLogin, form)
	if err != nil {
		var ae *authError
		if errors.As(err, &ae) {
			return ErrCredentials
		}
		return err
	}
	onLoginPage := looksLikeLoginPage(res.Text)
	credError := credErrorRe.MatchString(res.Text)
	if !c.cookies.hasAny() || (onLoginPage && credError) {
		return ErrCredentials
	}
	if onLoginPage {
		return &retryableError{err: errors.New("login form returned after POST; session not established")}
	}
	return nil
}

func (c *Client) ensureLoggedIn(ctx context.Context) error {
	if c.loggedIn {
		return nil
	}
	if c.creds == nil {
		return ErrCredentials
	}
	return c.Login(ctx, c.creds.matricola, c.creds.password)
}

func (c *Client) relogin(ctx context.Context) error {
	c.loggedIn = false
	if c.creds == nil {
		return ErrCredentials
	}
	return c.Login(ctx, c.creds.matricola, c.creds.password)
}

func (c *Client) requestWithRetry(
	ctx context.Context,
	method string,
	u *url.URL,
	headers http.Header,
	body []byte,
	timeout time.Duration,
) (*httpResult, error) {
	delay := time.Second
	var last error
	for attempt := 0; attempt < networkAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var res *httpResult
		err := c.pace.run(ctx, func() error {
			var err error
			res, err = doHTTP(ctx, c.http, c.cookies, method, u, headers, body, timeout)
			return err
		})
		if err == nil {
			return res, nil
		}
		if !isRetryable(err) {
			return nil, err
		}
		last = err
		if attempt == networkAttempts-1 {
			break
		}
		if err := c.sleepCtx(ctx, delay); err != nil {
			return nil, err
		}
		delay *= 4
	}
	return nil, last
}

func fetchHeaders() http.Header {
	h := make(http.Header)
	h.Set("User-Agent", userAgent)
	h.Set("Accept", fetchAccept)
	h.Set("Accept-Language", acceptLanguage)
	return h
}

func proxyHeaders() http.Header {
	h := fetchHeaders()
	h.Set("Accept", proxyAccept)
	return h
}

func (c *Client) fetchRaw(ctx context.Context, path string, form url.Values) (Response, error) {
	start, err := resolveTarget(c.origin, c.baseRoot(), path)
	if err != nil {
		return Response{}, err
	}
	method := http.MethodGet
	var body []byte
	headers := fetchHeaders()
	if form != nil {
		method = http.MethodPost
		body = []byte(form.Encode())
		headers.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	current := start
	for hop := 0; hop <= maxRedirects; hop++ {
		res, err := c.requestWithRetry(ctx, method, current, headers, body, portalRequestTimeout)
		if err != nil {
			return Response{}, err
		}
		if res.Status >= 300 && res.Status < 400 && res.Location != "" {
			next, err := resolveTarget(c.origin, current, res.Location)
			if err != nil {
				return Response{}, err
			}
			if hop >= maxRedirects {
				return Response{}, &retryableError{err: fmt.Errorf("too many redirects from %s", safePath(start))}
			}
			current = next
			method = http.MethodGet
			body = nil
			headers = fetchHeaders()
			continue
		}
		if res.Status >= 500 {
			return Response{}, &retryableError{err: fmt.Errorf("delphi %d at %s", res.Status, safePath(current))}
		}
		if res.Status == http.StatusUnauthorized || res.Status == http.StatusForbidden {
			return Response{}, &authError{status: res.Status, path: safePath(current)}
		}
		return responseFrom(res, current.RequestURI()), nil
	}
	return Response{}, &retryableError{err: fmt.Errorf("too many redirects from %s", safePath(start))}
}

// Fetch performs a GET for a nil form or a form POST otherwise. It follows
// same-origin redirects and retries once after an automatic re-login when the
// session has expired.
func (c *Client) Fetch(ctx context.Context, path string, form url.Values) (Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.ready(); err != nil {
		return Response{}, err
	}
	if err := c.ensureLoggedIn(ctx); err != nil {
		return Response{}, err
	}

	for attempt := 0; attempt < 2; attempt++ {
		res, err := c.fetchRaw(ctx, path, form)
		if err == nil {
			if !responseLooksLikeLoginPage(res) {
				return res, nil
			}
			if attempt == 1 {
				return Response{}, errSessionLost
			}
			if err := c.relogin(ctx); err != nil {
				return Response{}, err
			}
			continue
		}
		var ae *authError
		if errors.As(err, &ae) {
			if attempt == 1 {
				return Response{}, err
			}
			if err := c.relogin(ctx); err != nil {
				return Response{}, err
			}
			continue
		}
		return Response{}, err
	}
	return Response{}, errSessionLost
}

func isDelphiLoginProxyResponse(res Response) bool {
	if res.Status >= 300 && res.Status < 400 && res.Location != "" && loginLocationRe.MatchString(res.Location) {
		return true
	}
	return responseLooksLikeLoginPage(res)
}

func (c *Client) proxyOnce(ctx context.Context, method, path string, headers http.Header, body []byte) (Response, error) {
	target, err := resolveTarget(c.origin, c.baseRoot(), path)
	if err != nil {
		return Response{}, err
	}
	if method == "" {
		method = http.MethodGet
	}
	h := buildHeaders(proxyHeaders(), headers)
	res, err := doHTTP(ctx, c.http, c.cookies, method, target, h, body, portalRequestTimeout)
	if err != nil {
		return Response{}, err
	}
	return responseFrom(res, res.Location), nil
}

// Inspect performs a paced GET without following a stateful portal redirect.
func (c *Client) Inspect(ctx context.Context, path string) (Response, error) {
	if err := c.pace.run(ctx, nil); err != nil {
		return Response{}, err
	}
	return c.Proxy(ctx, http.MethodGet, path, nil, nil)
}

// Proxy forwards one request without following redirects. It returns the
// upstream status and Location as-is, and re-authenticates once if Delphi
// answers with its login page.
func (c *Client) Proxy(ctx context.Context, method, path string, headers http.Header, body []byte) (Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.ready(); err != nil {
		return Response{}, err
	}
	if err := c.ensureLoggedIn(ctx); err != nil {
		return Response{}, err
	}

	for attempt := 0; attempt < 2; attempt++ {
		res, err := c.proxyOnce(ctx, method, path, headers, body)
		if err != nil {
			return Response{}, err
		}
		if !isDelphiLoginProxyResponse(res) {
			return res, nil
		}
		if attempt == 1 {
			return Response{}, errSessionLost
		}
		if err := c.relogin(ctx); err != nil {
			return Response{}, err
		}
	}
	return Response{}, errSessionLost
}

// Close releases idle connections and clears secrets held in memory.
func (c *Client) Close() {
	if c == nil || c.closed {
		return
	}
	c.closed = true
	c.loggedIn = false
	c.creds = nil
	if c.cookies != nil {
		c.cookies.clear()
	}
	if c.transport != nil {
		c.transport.CloseIdleConnections()
	}
}
