package item04

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// tracker instruments fn so the test can observe concurrency, call counts and cancellation.
type tracker struct {
	inFlight, maxInFlight, calls atomic.Int64
	sawCancel                    atomic.Bool
	failOn                       int
	work                         time.Duration
}

func (tk *tracker) fn(ctx context.Context, id int) (string, error) {
	tk.calls.Add(1)
	n := tk.inFlight.Add(1)
	for {
		if m := tk.maxInFlight.Load(); n <= m || tk.maxInFlight.CompareAndSwap(m, n) {
			break
		}
	}
	defer tk.inFlight.Add(-1)
	if tk.failOn >= 0 && id == tk.failOn {
		return "", errors.New("boom")
	}
	select {
	case <-time.After(tk.work):
	case <-ctx.Done():
		tk.sawCancel.Store(true)
		return "", ctx.Err()
	}
	return strconv.Itoa(id * 2), nil
}

// run calls Fetch with a deadline so a deadlocking implementation fails the test instead of hanging the harness.
func run(t *testing.T, ctx context.Context, ids []int, workers int, tk *tracker) ([]string, error) {
	t.Helper()
	type outcome struct {
		got []string
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		got, err := Fetch(ctx, ids, workers, tk.fn)
		done <- outcome{got, err}
	}()
	select {
	case o := <-done:
		return o.got, o.err
	case <-time.After(30 * time.Second):
		t.Fatal("Fetch did not return within 30s: deadlock or unbounded wait")
		return nil, nil
	}
}

func ids(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func TestAcceptanceFetchOrderAndBound(t *testing.T) {
	tk := &tracker{failOn: -1, work: 2 * time.Millisecond}
	in := ids(200)
	got, err := run(t, context.Background(), in, 8, tk)
	if err != nil {
		t.Fatalf("Fetch errored: %v", err)
	}
	if len(got) != len(in) {
		t.Fatalf("len = %d, want %d", len(got), len(in))
	}
	for i := range got {
		if want := strconv.Itoa(i * 2); got[i] != want {
			t.Fatalf("result[%d] = %q, want %q: results must be in input order", i, got[i], want)
		}
	}
	if max := tk.maxInFlight.Load(); max > 8 {
		t.Errorf("max %d calls in flight, want at most workers=8", max)
	}
	if max := tk.maxInFlight.Load(); max < 2 {
		t.Errorf("max %d calls in flight: work never overlapped, so it is not concurrent", max)
	}
}

func TestAcceptanceFetchWorkersNonPositive(t *testing.T) {
	for _, w := range []int{0, -3} {
		tk := &tracker{failOn: -1, work: time.Millisecond}
		got, err := run(t, context.Background(), ids(20), w, tk)
		if err != nil {
			t.Fatalf("workers=%d errored: %v", w, err)
		}
		if len(got) != 20 || got[19] != "38" {
			t.Errorf("workers=%d gave %v", w, got)
		}
		if max := tk.maxInFlight.Load(); max != 1 {
			t.Errorf("workers=%d ran %d in flight, want 1", w, max)
		}
	}
}

func TestAcceptanceFetchErrorStopsWork(t *testing.T) {
	tk := &tracker{failOn: 5, work: 20 * time.Millisecond}
	in := ids(500)
	_, err := run(t, context.Background(), in, 8, tk)
	if err == nil {
		t.Fatal("Fetch must return the first error from fn")
	}
	calls := tk.calls.Load()
	if calls >= int64(len(in)) {
		t.Errorf("fn called %d times of %d: remaining work must stop promptly after an error", calls, len(in))
	}
	// In-flight calls must see a cancelled context. If it stopped so fast that nothing was in flight, that satisfies the rule too, so accept either.
	if !tk.sawCancel.Load() && calls > 16 {
		t.Errorf("no in-flight fn observed cancellation after %d calls: the ctx passed to fn must be cancelled", calls)
	}
}

func TestAcceptanceFetchPreCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tk := &tracker{failOn: -1, work: time.Millisecond}
	if _, err := run(t, ctx, ids(10), 4, tk); err == nil {
		t.Error("an already-cancelled ctx must produce an error")
	}
	if n := tk.calls.Load(); n != 0 {
		t.Errorf("fn called %d times on an already-cancelled ctx, want 0", n)
	}
}

func TestAcceptanceFetchEmpty(t *testing.T) {
	tk := &tracker{failOn: -1, work: time.Millisecond}
	got, err := run(t, context.Background(), nil, 4, tk)
	if err != nil || len(got) != 0 {
		t.Errorf("empty ids gave %v, %v; want empty result and no error", got, err)
	}
}

// TestAcceptanceFetchNoGoroutineLeak runs last on purpose: it measures against the goroutine count at its own start, on both the success and the error path.
func TestAcceptanceFetchNoGoroutineLeak(t *testing.T) {
	settle := func() int {
		var n int
		for range 40 {
			n = runtime.NumGoroutine()
			time.Sleep(25 * time.Millisecond)
			if runtime.NumGoroutine() <= n {
				break
			}
		}
		return runtime.NumGoroutine()
	}
	before := settle()
	tk := &tracker{failOn: -1, work: time.Millisecond}
	run(t, context.Background(), ids(100), 8, tk)
	tkErr := &tracker{failOn: 3, work: 10 * time.Millisecond}
	run(t, context.Background(), ids(100), 8, tkErr)
	if after := settle(); after > before+2 {
		t.Errorf("goroutines: %d before, %d after: no goroutine may outlive Fetch, including on the error path", before, after)
	}
}
