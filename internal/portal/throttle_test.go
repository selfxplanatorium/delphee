package portal

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPortalThrottleDoesNotOverlapQueuedWork(t *testing.T) {
	th := newThrottle(10 * time.Millisecond)
	events := make(chan string, 8)
	release := make(chan struct{})
	firstDone := make(chan error, 1)
	secondDone := make(chan error, 1)

	go func() {
		firstDone <- th.run(context.Background(), func() error {
			events <- "first:start"
			<-release
			events <- "first:end"
			return nil
		})
	}()

	select {
	case ev := <-events:
		if ev != "first:start" {
			t.Fatalf("first event = %q", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("first task did not start")
	}

	go func() {
		secondDone <- th.run(context.Background(), func() error {
			events <- "second:start"
			return nil
		})
	}()

	time.Sleep(30 * time.Millisecond)
	select {
	case ev := <-events:
		t.Fatalf("second task ran while first active: %q", ev)
	default:
	}

	close(release)
	if err := <-firstDone; err != nil {
		t.Fatalf("first task: %v", err)
	}
	if err := <-secondDone; err != nil {
		t.Fatalf("second task: %v", err)
	}

	if ev := <-events; ev != "first:end" {
		t.Fatalf("second event = %q", ev)
	}
	if ev := <-events; ev != "second:start" {
		t.Fatalf("third event = %q", ev)
	}
}

func TestPortalThrottleContinuesAfterRejectedTask(t *testing.T) {
	th := newThrottle(0)
	if err := th.run(context.Background(), func() error {
		return errors.New("boom")
	}); err == nil || err.Error() != "boom" {
		t.Fatalf("first run error = %v", err)
	}
	ran := false
	if err := th.run(context.Background(), func() error {
		ran = true
		return nil
	}); err != nil {
		t.Fatalf("second run error = %v", err)
	}
	if !ran {
		t.Fatal("second task did not run after rejected first task")
	}
}

func TestPortalThrottleRespectsGapAndContext(t *testing.T) {
	th := newThrottle(80 * time.Millisecond)
	var starts []time.Time
	if err := th.run(context.Background(), func() error {
		starts = append(starts, time.Now())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := th.run(context.Background(), func() error {
		starts = append(starts, time.Now())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if gap := starts[1].Sub(starts[0]); gap < 60*time.Millisecond {
		t.Fatalf("gap between starts = %v, want at least ~80ms", gap)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	ran := false
	err := th.run(ctx, func() error {
		ran = true
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled queued run error = %v", err)
	}
	if ran {
		t.Fatal("canceled run executed its task")
	}
	// The slot must be released after cancellation.
	if err := th.run(context.Background(), func() error { return nil }); err != nil {
		t.Fatalf("run after cancellation: %v", err)
	}
}
