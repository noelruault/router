package item04

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

var errGate = errors.New("fn failed")

// within fails instead of hanging when Fetch deadlocks.
func within(t *testing.T, limit time.Duration, call func() ([]string, error)) ([]string, error) {
	t.Helper()
	type outcome struct {
		got []string
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		got, err := call()
		done <- outcome{got, err}
	}()
	select {
	case o := <-done:
		return o.got, o.err
	case <-time.After(limit):
		t.Fatalf("Fetch did not return within %v", limit)
		return nil, nil
	}
}

func gateIDs(n int) []int {
	ids := make([]int, n)
	for i := range ids {
		ids[i] = i
	}
	return ids
}

// The first error must come back as itself, stop the remaining work and cancel the calls in flight.
func TestGateFetchFirstErrorStopsTheRest(t *testing.T) {
	var calls atomic.Int64
	_, err := within(t, 10*time.Second, func() ([]string, error) {
		return Fetch(context.Background(), gateIDs(300), 4, func(ctx context.Context, id int) (string, error) {
			calls.Add(1)
			if id == 3 {
				return "", errGate
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(10 * time.Millisecond):
				return "ok", nil
			}
		})
	})
	if !errors.Is(err, errGate) {
		t.Errorf("err = %v, want the error fn returned", err)
	}
	if n := calls.Load(); n > 30 {
		t.Errorf("fn was called %d times of 300 after id 3 failed: remaining work must stop promptly", n)
	}
}

// When Fetch returns, no fn call may still be running, also when fn is slow to notice the cancellation.
func TestGateFetchLeavesNothingRunning(t *testing.T) {
	var running atomic.Int64
	_, err := within(t, 10*time.Second, func() ([]string, error) {
		return Fetch(context.Background(), gateIDs(50), 5, func(ctx context.Context, id int) (string, error) {
			running.Add(1)
			defer running.Add(-1)
			if id == 2 {
				return "", errGate
			}
			time.Sleep(50 * time.Millisecond)
			return "ok", nil
		})
	})
	if n := running.Load(); n != 0 {
		t.Errorf("%d fn calls still running after Fetch returned", n)
	}
	if !errors.Is(err, errGate) {
		t.Errorf("err = %v, want the error fn returned", err)
	}
}

// Cancelling the caller's context midway must end the call with an error and not a deadlock.
func TestGateFetchCallerCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(30*time.Millisecond, cancel)
	_, err := within(t, 10*time.Second, func() ([]string, error) {
		return Fetch(ctx, gateIDs(1000), 3, func(ctx context.Context, id int) (string, error) {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(5 * time.Millisecond):
				return "ok", nil
			}
		})
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}
