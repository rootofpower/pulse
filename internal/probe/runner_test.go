package probe

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rootofpower/pulse/internal/config"
)

// fakeChecker satisfies the Checker interface without doing any network I/O.
type fakeChecker struct{}

func (fakeChecker) Check(_ context.Context, t config.Target) Result {
	return Result{Target: t.Name, Success: true, StatusCode: 200}
}

func TestRunProbesEachTargetRepeatedly(t *testing.T) {
	targets := []config.Target{
		{Name: "a", Interval: 20 * time.Millisecond},
		{Name: "b", Interval: 20 * time.Millisecond},
	}

	// onResult is called from several goroutines, so guard the map with a mutex.
	// Without it, `go test -race` reports a data race.
	var mu sync.Mutex
	counts := map[string]int{}
	onResult := func(r Result) {
		mu.Lock()
		defer mu.Unlock()
		counts[r.Target]++
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	Run(ctx, fakeChecker{}, targets, onResult)

	mu.Lock()
	defer mu.Unlock()
	for _, name := range []string{"a", "b"} {
		// First check at t=0, then about every 20ms for 150ms. Expect at least 3
		// to leave room for slow CI machines.
		if counts[name] < 3 {
			t.Errorf("target %q probed %d times, want >= 3", name, counts[name])
		}
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	targets := []config.Target{{Name: "a", Interval: time.Hour}}
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		Run(ctx, fakeChecker{}, targets, func(Result) {})
		close(done) // closing a channel wakes up everyone waiting on it
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after context was cancelled")
	}
}
