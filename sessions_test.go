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

func TestCacheBoundsAndRefresh(t *testing.T) {
	a := api{s: &session{}, now: time.Now()}
	for i := range apiCacheMax + 1 {
		a.storeEntry(str(i), i, time.Minute, a.now)
	}
	if len(a.s.cache) != apiCacheMax || a.s.cache["0"].value != nil {
		t.Fatal("oldest cache entry was not evicted")
	}
	a.storeEntry("carriera", 1, 0, a.now)
	a.storeEntry("calendario:2026", 2, time.Minute, a.now)
	a.storeEntry("piano", 3, time.Hour, a.now)
	a.refresh("/carriera/sessione", nil)
	if a.s.cache["carriera"].value != 1 || a.s.cache["piano"].value != nil || a.s.cache["calendario:2026"].value != nil {
		t.Fatal("planner refresh invalidated the wrong sources")
	}
	if apiEntryExpired(a.s.cache["carriera"], a.now.Add(48*time.Hour)) {
		t.Fatal("transcript expired without explicit refresh")
	}
}
