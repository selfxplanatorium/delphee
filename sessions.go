package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/selfxplanatorium/delphee/internal/portal"
)

// M is the JSON-like shape used across the HTTP and parser layers.
type M = map[string]any

// str returns v as a string; nil and empty values become "".
func str(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

const (
	// demoMatricola is the offline demo account student id.
	demoMatricola = "0000000"
	demoPassword  = "demo"

	defaultIdleTTL = 30 * time.Minute
	sweepInterval  = 5 * time.Minute

	loginRateWindow = 60 * time.Second
	loginRateMax    = 5
)

func isDemoLogin(matricola, password string) bool {
	return matricola == demoMatricola && password == demoPassword
}

// session is one logged-in user, keyed by an opaque bearer token. Each token
// owns its own upstream client, GOMP session and in-memory cache.
type session struct {
	base     string
	demo     bool
	client   *portal.Client
	gomp     *portal.Gomp
	cache    map[string]cacheEntry
	cacheSeq uint64

	// Authentication state exposed by /session/* and used for cache keys.

	matricola string
	since     int64

	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}

	lastUsed  atomic.Int64
	closeOnce sync.Once
}

func newSession(base string, demo bool, client *portal.Client, matricola string, now time.Time) *session {
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{
		base:   base,
		demo:   demo,
		client: client,
		cache:  make(map[string]cacheEntry),

		matricola: matricola,
		since:     now.UnixMilli(),
		ctx:       ctx,
		cancel:    cancel,
		sem:       make(chan struct{}, 1),
	}
	s.lastUsed.Store(now.UnixMilli())
	return s
}

func (s *session) info() M {
	return M{"state": "logged_in", "matricola": s.matricola, "since": s.since, "lastError": nil}
}

func (s *session) touch(now int64) {
	s.lastUsed.Store(now)
}

func (s *session) isClosed() bool {
	return s.ctx.Err() != nil
}

// acquire serializes a full protected workflow for this session. It stops
// waiting when the request is canceled or the session is logged out/evicted.
func (s *session) acquire(ctx context.Context) error {
	select {
	case s.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *session) release() {
	<-s.sem
}

// requestContext ties an upstream request to both the client request and the
// session lifetime. Logout or idle eviction cancels in-flight work.
func (s *session) requestContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(s.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// close cancels the session, waits for any active workflow to leave the
// semaphore, then closes the GOMP and Delphi clients in order.
func (s *session) close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.cancel()
		// A canceled workflow may still be unwinding. Hold the slot while
		// dropping all session state so cleanup cannot race a portal request.
		s.sem <- struct{}{}
		defer s.release()
		clear(s.cache)
		if s.gomp != nil {
			s.gomp.Close()
			s.gomp = nil
		}
		if s.client != nil {
			s.client.Close()
			s.client = nil
		}
	})
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// loginLimiter is a per-matricola rolling-window limiter for login attempts.
type loginLimiter struct {
	mu   sync.Mutex
	hits map[string][]int64
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{hits: make(map[string][]int64)}
}

func (l *loginLimiter) allow(who string, now int64) (bool, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	window := loginRateWindow.Milliseconds()
	cutoff := now - window
	old := l.hits[who]
	bucket := make([]int64, 0, len(old)+1)
	for _, t := range old {
		if t > cutoff {
			bucket = append(bucket, t)
		}
	}
	if len(bucket) >= loginRateMax {
		l.hits[who] = bucket
		retryAfterMs := bucket[0] + window - now
		if retryAfterMs < 0 {
			retryAfterMs = 0
		}
		return false, retryAfterMs
	}
	bucket = append(bucket, now)
	l.hits[who] = bucket

	if len(l.hits) > 1000 {
		for k, v := range l.hits {
			active := false
			for _, t := range v {
				if t > cutoff {
					active = true
					break
				}
			}
			if !active {
				delete(l.hits, k)
			}
		}
	}
	return true, 0
}

// server is the HTTP application: routes, sessions, cache ownership and the
// login limiter. It implements http.Handler and Close.
type server struct {
	base       string
	production bool
	logger     *slog.Logger

	mu       sync.Mutex
	sessions map[string]*session
	closed   bool

	limiter *loginLimiter
	idleTTL time.Duration

	stop      chan struct{}
	sweepWG   sync.WaitGroup
	closeOnce sync.Once
}

func newServer(base string, production bool) *server {
	s := &server{
		base:       base,
		production: production,
		logger:     slog.Default(),
		sessions:   make(map[string]*session),
		limiter:    newLoginLimiter(),
		idleTTL:    defaultIdleTTL,
		stop:       make(chan struct{}),
	}
	s.sweepWG.Add(1)
	go func() {
		defer s.sweepWG.Done()
		ticker := time.NewTicker(sweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-s.stop:
				return
			case now := <-ticker.C:
				s.evictIdle(now.UnixMilli())
			}
		}
	}()
	return s
}

func (s *server) login(ctx context.Context, matricola, password string) (string, *session, error) {
	now := time.Now()
	var sess *session
	if isDemoLogin(matricola, password) {
		sess = newSession(s.base, true, nil, matricola, now)
	} else {
		client := portal.New(s.base)
		if err := client.Login(ctx, matricola, password); err != nil {
			client.Close()
			return "", nil, err
		}
		sess = newSession(s.base, false, client, matricola, now)
	}

	token, err := newToken()
	if err != nil {
		sess.close()
		return "", nil, err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		sess.close()
		return "", nil, errors.New("server closed")
	}
	s.sessions[token] = sess
	s.mu.Unlock()
	return token, sess, nil
}

func (s *server) get(token string) *session {
	if token == "" {
		return nil
	}
	s.mu.Lock()
	sess := s.sessions[token]
	now := time.Now().UnixMilli()
	if sess != nil && sess.lastUsed.Load() < now-s.idleTTL.Milliseconds() {
		delete(s.sessions, token)
		s.mu.Unlock()
		sess.close()
		return nil
	}
	if sess != nil {
		sess.touch(now)
	}
	s.mu.Unlock()
	return sess
}

func (s *server) logout(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	sess := s.sessions[token]
	if sess != nil {
		delete(s.sessions, token)
	}
	s.mu.Unlock()
	if sess != nil {
		sess.close()
	}
}

func (s *server) evictIdle(now int64) {
	cutoff := now - s.idleTTL.Milliseconds()
	s.mu.Lock()
	var evicted []*session
	for token, sess := range s.sessions {
		if sess.lastUsed.Load() < cutoff {
			delete(s.sessions, token)
			evicted = append(evicted, sess)
		}
	}
	s.mu.Unlock()
	for _, sess := range evicted {
		sess.close()
		s.logger.Info("evicted idle session")
	}
}

func (s *server) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// Close stops the sweep task and shuts down every live session.
func (s *server) Close() {
	s.closeOnce.Do(func() {
		close(s.stop)
		s.sweepWG.Wait()

		s.mu.Lock()
		s.closed = true
		all := make([]*session, 0, len(s.sessions))
		for token, sess := range s.sessions {
			delete(s.sessions, token)
			all = append(all, sess)
		}
		s.mu.Unlock()

		for _, sess := range all {
			sess.close()
		}
	})
}
