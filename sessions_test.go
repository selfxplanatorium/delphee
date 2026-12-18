package main

import (
	"context"
	"testing"
	"time"
)

func TestSessionIsolationAndIdleExpiry(t *testing.T) {
	srv := newServer("http://unused.invalid", false)
	defer srv.Close()
	first, s, err := srv.login(t.Context(), "0000000", "demo")
	if err != nil {
		t.Fatal(err)
	}
	second, other, err := srv.login(t.Context(), "0000000", "demo")
	if err != nil {
		t.Fatal(err)
	}
	s.cache["sample"] = cacheEntry{}
	if first == second || len(other.cache) != 0 {
		t.Fatal("tokens shared session state")
	}
	s.lastUsed.Store(time.Now().Add(-defaultIdleTTL - time.Minute).UnixMilli())
	if srv.get(first) != nil || !s.isClosed() || len(s.cache) != 0 {
		t.Fatal("a request revived an expired session")
	}
	if srv.get(second) != other {
		t.Fatal("expiring one token invalidated another")
	}
	srv.evictIdle(time.Now().Add(defaultIdleTTL + time.Minute).UnixMilli())
	if srv.size() != 0 || !other.isClosed() {
		t.Fatal("sweep retained idle session")
	}
}

func TestLogoutCancelsPendingWorkflow(t *testing.T) {
	srv := newServer("http://unused.invalid", false)
	defer srv.Close()
	token, s, err := srv.login(t.Context(), "0000000", "demo")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := s.requestContext(context.Background())
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { srv.logout(token); close(done) }()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		s.release()
		t.Fatal("logout did not cancel pending request")
	}
	if srv.get(token) != nil {
		s.release()
		t.Fatal("token still works during logout")
	}
	s.release()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("logout failed to release session")
	}
}

func TestMirrorRouting(t *testing.T) {
	for _, path := range []string{"/totem/../session/login", "/Scripts/./x", "/CSS-extra", "//example.org", "/images/evil\\path"} {
		if isMirror(path) {
			t.Errorf("accepted %q", path)
		}
	}
	for _, raw := range []string{"http://uniroma2studenti.gomp.it/", "https://badgomp.it/", "https://gomp.it.example.org/", "https://user@gomp.it/"} {
		if planIsGOMPURL(raw) {
			t.Errorf("accepted %q", raw)
		}
	}
	got, err := mirrorGOMPLocation("Next.aspx?q=1", "https://delphi.uniroma2.it", "/WorkFlow2011/Studenti/Index.aspx")
	if err != nil || got != "/WorkFlow2011/Studenti/Next.aspx?q=1" {
		t.Fatalf("redirect %q %v", got, err)
	}
}
