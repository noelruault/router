package item05

import (
	"sync/atomic"
	"testing"
	"time"
)

// Hidden acceptance test: copied in AFTER the walk finishes, so no cycle can see or edit it.
// Run under -race by the harness, because a concurrency item that only passes without -race has not shipped.
func TestAcceptanceMapConcurrent(t *testing.T) {
	const n = 500
	in := make([]int, n)
	for i := range in {
		in[i] = i
	}
	var calls atomic.Int64
	got := MapConcurrent(in, 8, func(v int) int {
		calls.Add(1)
		return v * 3
	})
	if len(got) != n {
		t.Fatalf("len = %d, want %d", len(got), n)
	}
	for i, v := range got {
		if v != i*3 {
			t.Fatalf("result[%d] = %d, want %d: results must come back in input order", i, v, i*3)
		}
	}
	if calls.Load() != n {
		t.Errorf("fn called %d times, want %d", calls.Load(), n)
	}

	// workers <= 0 behaves as 1 rather than hanging or panicking.
	for _, w := range []int{0, -3} {
		done := make(chan []int, 1)
		go func() { done <- MapConcurrent([]int{1, 2, 3}, w, func(v int) int { return v + 1 }) }()
		select {
		case r := <-done:
			if len(r) != 3 || r[0] != 2 || r[2] != 4 {
				t.Errorf("workers=%d gave %v, want [2 3 4]", w, r)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("workers=%d deadlocked", w)
		}
	}

	// Empty input must not deadlock either.
	done := make(chan []int, 1)
	go func() { done <- MapConcurrent(nil, 4, func(v int) int { return v }) }()
	select {
	case r := <-done:
		if len(r) != 0 {
			t.Errorf("empty input gave %v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("empty input deadlocked")
	}
}
