package item04

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchBasic(t *testing.T) {
	ids := []int{1, 2, 3}
	ctx := context.Background()

	calls := make(map[int]int)
	var mu sync.Mutex

	fn := func(ctx context.Context, id int) (string, error) {
		mu.Lock()
		calls[id]++
		mu.Unlock()
		return fmt.Sprintf("result-%d", id), nil
	}

	results, err := Fetch(ctx, ids, 2, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	expected := []string{"result-1", "result-2", "result-3"}
	for i, r := range results {
		if r != expected[i] {
			t.Errorf("result[%d] = %q, want %q", i, r, expected[i])
		}
	}

	// Verify each id was called once
	for _, id := range ids {
		if calls[id] != 1 {
			t.Errorf("id %d called %d times, want 1", id, calls[id])
		}
	}
}

func TestFetchOrder(t *testing.T) {
	ids := []int{5, 3, 8, 1, 9}
	ctx := context.Background()

	fn := func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("val-%d", id*2), nil
	}

	results, err := Fetch(ctx, ids, 3, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := []string{"val-10", "val-6", "val-16", "val-2", "val-18"}
	for i, r := range results {
		if r != expected[i] {
			t.Errorf("result[%d] = %q, want %q", i, r, expected[i])
		}
	}
}

func TestFetchEmptyIds(t *testing.T) {
	ctx := context.Background()
	fn := func(ctx context.Context, id int) (string, error) {
		t.Error("fn should not be called")
		return "", nil
	}

	results, err := Fetch(ctx, []int{}, 2, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected empty results, got %d elements", len(results))
	}
}

func TestFetchAlreadyCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	ids := []int{1, 2, 3}
	fn := func(ctx context.Context, id int) (string, error) {
		t.Error("fn should not be called for already-cancelled context")
		return "", nil
	}

	results, err := Fetch(ctx, ids, 2, fn)
	if err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if results != nil {
		t.Fatalf("expected nil results, got %v", results)
	}
}

func TestFetchError(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	ctx := context.Background()

	var callCount int32
	fn := func(ctx context.Context, id int) (string, error) {
		atomic.AddInt32(&callCount, 1)
		if id == 3 {
			return "", errors.New("error from id 3")
		}
		return fmt.Sprintf("result-%d", id), nil
	}

	results, err := Fetch(ctx, ids, 2, fn)
	if err == nil || err.Error() != "error from id 3" {
		t.Fatalf("expected error from id 3, got %v", err)
	}

	if results == nil {
		t.Fatalf("expected results slice, got nil")
	}
	if len(results) != 5 {
		t.Fatalf("expected 5 result slots, got %d", len(results))
	}
}

func TestFetchWorkersLessThanOne(t *testing.T) {
	ids := []int{1, 2, 3}
	ctx := context.Background()

	calls := make(map[int]int)
	var mu sync.Mutex

	fn := func(ctx context.Context, id int) (string, error) {
		mu.Lock()
		calls[id]++
		mu.Unlock()
		return fmt.Sprintf("result-%d", id), nil
	}

	for _, workers := range []int{0, -1, -10} {
		calls = make(map[int]int)
		results, err := Fetch(ctx, ids, workers, fn)
		if err != nil {
			t.Fatalf("workers=%d: unexpected error: %v", workers, err)
		}
		if len(results) != 3 {
			t.Fatalf("workers=%d: expected 3 results, got %d", workers, len(results))
		}
	}
}

func TestFetchConcurrency(t *testing.T) {
	ids := make([]int, 10)
	for i := 0; i < 10; i++ {
		ids[i] = i
	}

	ctx := context.Background()
	var maxConcurrent int32
	var currentConcurrent int32

	fn := func(ctx context.Context, id int) (string, error) {
		curr := atomic.AddInt32(&currentConcurrent, 1)
		for {
			max := atomic.LoadInt32(&maxConcurrent)
			if curr <= max || atomic.CompareAndSwapInt32(&maxConcurrent, max, curr) {
				break
			}
		}

		time.Sleep(10 * time.Millisecond)
		atomic.AddInt32(&currentConcurrent, -1)
		return fmt.Sprintf("result-%d", id), nil
	}

	workers := 3
	results, err := Fetch(ctx, ids, workers, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 10 {
		t.Fatalf("expected 10 results, got %d", len(results))
	}

	max := atomic.LoadInt32(&maxConcurrent)
	if max > int32(workers) {
		t.Errorf("max concurrent calls = %d, want <= %d", max, workers)
	}
}

func TestFetchContextCancellation(t *testing.T) {
	ids := make([]int, 20)
	for i := 0; i < 20; i++ {
		ids[i] = i
	}

	ctx, cancel := context.WithCancel(context.Background())

	var callCount int32
	fn := func(ctx context.Context, id int) (string, error) {
		atomic.AddInt32(&callCount, 1)
		if id == 5 {
			cancel()
		}
		// Check if context was cancelled during our execution
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		time.Sleep(10 * time.Millisecond)
		return fmt.Sprintf("result-%d", id), nil
	}

	results, err := Fetch(ctx, ids, 3, fn)
	// Either cancelled error or nil (depending on timing)
	if err != nil && err != context.Canceled {
		t.Fatalf("expected nil or context.Canceled, got %v", err)
	}

	if results == nil {
		t.Fatalf("expected results slice, got nil")
	}

	// Verify that not all ids were called (cancellation interrupted work)
	calls := atomic.LoadInt32(&callCount)
	if calls >= int32(len(ids)) {
		t.Errorf("expected fewer than %d calls, got %d (cancellation may not have worked)", len(ids), calls)
	}
}

func TestFetchSingleWorker(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	ctx := context.Background()

	var callOrder []int
	var mu sync.Mutex

	fn := func(ctx context.Context, id int) (string, error) {
		mu.Lock()
		callOrder = append(callOrder, id)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		return fmt.Sprintf("result-%d", id), nil
	}

	results, err := Fetch(ctx, ids, 1, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 5 {
		t.Fatalf("expected 5 results, got %d", len(results))
	}

	// With a single worker, calls should be sequential
	if len(callOrder) != 5 {
		t.Fatalf("expected 5 calls, got %d", len(callOrder))
	}
}

func TestFetchDataRace(t *testing.T) {
	ids := make([]int, 100)
	for i := 0; i < 100; i++ {
		ids[i] = i
	}

	ctx := context.Background()
	fn := func(ctx context.Context, id int) (string, error) {
		if id%7 == 0 {
			return "", errors.New("error")
		}
		return fmt.Sprintf("result-%d", id), nil
	}

	for i := 0; i < 10; i++ {
		Fetch(ctx, ids, 10, fn)
	}
	// If there's a race, go test -race will catch it
}

func TestFetchMultipleErrors(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	ctx := context.Background()

	fn := func(ctx context.Context, id int) (string, error) {
		if id == 2 || id == 4 {
			return "", fmt.Errorf("error-%d", id)
		}
		return fmt.Sprintf("result-%d", id), nil
	}

	_, err := Fetch(ctx, ids, 2, fn)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}

	// Should be one of the errors (whichever was encountered first)
	if err.Error() != "error-2" && err.Error() != "error-4" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFetchContextDeadline(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	var callCount int32
	fn := func(ctx context.Context, id int) (string, error) {
		atomic.AddInt32(&callCount, 1)
		// Check if deadline exceeded
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		time.Sleep(100 * time.Millisecond)
		return fmt.Sprintf("result-%d", id), nil
	}

	results, err := Fetch(ctx, ids, 2, fn)
	// Either deadline exceeded error or nil (depending on timing)
	if err != nil && err != context.DeadlineExceeded {
		t.Fatalf("expected nil or context.DeadlineExceeded, got %v", err)
	}

	if results == nil {
		t.Fatalf("expected results slice, got nil")
	}
}

func TestFetchLargeDataset(t *testing.T) {
	ids := make([]int, 1000)
	for i := 0; i < 1000; i++ {
		ids[i] = i
	}

	ctx := context.Background()
	fn := func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("result-%d", id*2), nil
	}

	results, err := Fetch(ctx, ids, 10, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 1000 {
		t.Fatalf("expected 1000 results, got %d", len(results))
	}

	// Spot check some results to verify order
	for _, idx := range []int{0, 100, 500, 999} {
		expected := fmt.Sprintf("result-%d", ids[idx]*2)
		if results[idx] != expected {
			t.Errorf("result[%d] = %q, want %q", idx, results[idx], expected)
		}
	}
}
