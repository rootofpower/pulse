package probe

import (
	"context"
	"sync"
	"time"

	"github.com/rootofpower/pulse/internal/config"
)

// Checker is anything that can check a target.
//
// Go interfaces are satisfied implicitly: *Prober has a matching Check
// method, so it is a Checker without declaring it anywhere. Tests use this
// to pass in a fake checker.
type Checker interface {
	Check(ctx context.Context, t config.Target) Result
}

// Run probes every target on its own schedule until ctx is cancelled, then
// waits for in-flight checks to finish before returning.
//
// onResult is called after every check. It can run concurrently from
// several goroutines, so it must be safe for concurrent use.
func Run(ctx context.Context, c Checker, targets []config.Target, onResult func(Result)) {
	// A WaitGroup counts running goroutines, so we can wait for all of them.
	var wg sync.WaitGroup

	for _, t := range targets {
		// wg.Go starts the function in a new goroutine, a lightweight thread
		// managed by the Go runtime. Thousands of them are cheap.
		//
		// Since Go 1.22 every loop iteration has its own copy of t, so each
		// goroutine safely captures "its" target.
		wg.Go(func() {
			runTarget(ctx, c, t, onResult)
		})
	}

	wg.Wait()
}

// runTarget checks one target immediately, then once per interval.
func runTarget(ctx context.Context, c Checker, t config.Target, onResult func(Result)) {
	ticker := time.NewTicker(t.Interval)
	defer ticker.Stop()

	for {
		res := c.Check(ctx, t)

		// If we're shutting down, this check was probably cut short by the
		// cancelled context. Its result is noise, so drop it.
		if ctx.Err() != nil {
			return
		}
		onResult(res)

		// select waits on several channel operations and runs whichever is
		// ready first: either shutdown or the next tick.
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
