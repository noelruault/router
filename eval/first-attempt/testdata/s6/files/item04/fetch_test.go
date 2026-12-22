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
	fn := func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("result_%d", id), nil
	}

	results, err := Fetch(context.Background(), ids, 2, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := []string{"result_1", "result_2", "result_3"}
	for i, r := range results {
		if r != expected[i] {
			t.Errorf("result[%d] = %q, want %q", i, r, expected[i])
		}
	}
}

func TestFetchOrder(t *testing.T) {
	ids := []int{3, 1, 4, 1, 5}
	fn := func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("val_%d", id), nil
	}

	results, err := Fetch(context.Background(), ids, 3, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := []string{"val_3", "val_1", "val_4", "val_1", "val_5"}
	for i, r := range results {
		if r != expected[i] {
			t.Errorf("result[%d] = %q, want %q", i, r, expected[i])
		}
	}
}

func TestFetchWorkerLimit(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	maxInflight := int32(0)
	currentInflight := int32(0)

	fn := func(ctx context.Context, id int) (string, error) {
		curr := atomic.AddInt32(&currentInflight, 1)
		defer atomic.AddInt32(&currentInflight, -1)

		// Update max inflight
		for {
			old := atomic.LoadInt32(&maxInflight)
			if curr <= old {
				break
			}
			if atomic.CompareAndSwapInt32(&maxInflight, old, curr) {
				break
			}
		}

		time.Sleep(10 * time.Millisecond)
		return fmt.Sprintf("result_%d", id), nil
	}

	results, err := Fetch(context.Background(), ids, 2, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != len(ids) {
		t.Errorf("got %d results, want %d", len(results), len(ids))
	}

	if atomic.LoadInt32(&maxInflight) > 2 {
		t.Errorf("max inflight was %d, want <= 2", atomic.LoadInt32(&maxInflight))
	}
}

func TestFetchError(t *testing.T) {
	ids := []int{1, 2, 3}
	callCount := int32(0)
	fn := func(ctx context.Context, id int) (string, error) {
		atomic.AddInt32(&callCount, 1)
		if id == 2 {
			return "", errors.New("error on id 2")
		}
		time.Sleep(10 * time.Millisecond)
		return fmt.Sprintf("result_%d", id), nil
	}

	results, err := Fetch(context.Background(), ids, 2, fn)
	if err == nil {
		t.Fatal("expected error")
	}

	if err.Error() != "error on id 2" {
		t.Errorf("got error %q, want %q", err.Error(), "error on id 2")
	}

	if results != nil {
		t.Errorf("expected nil results on error")
	}
}

func TestFetchEmptyIds(t *testing.T) {
	fn := func(ctx context.Context, id int) (string, error) {
		return "", errors.New("should not be called")
	}

	results, err := Fetch(context.Background(), []int{}, 2, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 0 {
		t.Errorf("got %d results, want 0", len(results))
	}
}

func TestFetchWorkerDefaulting(t *testing.T) {
	ids := []int{1, 2, 3}
	callCount := int32(0)
	fn := func(ctx context.Context, id int) (string, error) {
		atomic.AddInt32(&callCount, 1)
		return fmt.Sprintf("result_%d", id), nil
	}

	for _, workers := range []int{0, -1, -100} {
		results, err := Fetch(context.Background(), ids, workers, fn)
		if err != nil {
			t.Fatalf("unexpected error with workers=%d: %v", workers, err)
		}

		if len(results) != len(ids) {
			t.Errorf("got %d results with workers=%d, want %d", len(results), workers, len(ids))
		}
	}
}

func TestFetchContextCancelled(t *testing.T) {
	ids := []int{1, 2, 3}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	fn := func(ctx context.Context, id int) (string, error) {
		return "", errors.New("should not be called")
	}

	results, err := Fetch(ctx, ids, 2, fn)
	if err != context.Canceled {
		t.Errorf("got error %v, want context.Canceled", err)
	}

	if results != nil {
		t.Errorf("expected nil results on cancelled context")
	}
}

func TestFetchContextCancelledDuringProcessing(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	fn := func(ctx context.Context, id int) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		time.Sleep(10 * time.Millisecond)
		return fmt.Sprintf("result_%d", id), nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Cancel after a short delay
	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()

	results, err := Fetch(ctx, ids, 2, fn)
	if err == nil {
		t.Fatal("expected error on cancelled context")
	}

	if results != nil {
		t.Errorf("expected nil results on cancelled context")
	}
}

func TestFetchNoGoroutineLeakOnError(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	callCount := int32(0)
	done := make(chan struct{})
	var doneOnce sync.Once

	fn := func(ctx context.Context, id int) (string, error) {
		atomic.AddInt32(&callCount, 1)
		if id == 2 {
			doneOnce.Do(func() { close(done) })
			return "", errors.New("error")
		}
		time.Sleep(5 * time.Millisecond)
		return fmt.Sprintf("result_%d", id), nil
	}

	results, err := Fetch(context.Background(), ids, 2, fn)
	if err == nil {
		t.Fatal("expected error")
	}

	if results != nil {
		t.Errorf("expected nil results on error")
	}

	// Wait for the error to occur
	<-done
	// Give goroutines time to exit
	time.Sleep(50 * time.Millisecond)

	// Verify no goroutine is still running by checking the call count doesn't increase
	finalCallCount := atomic.LoadInt32(&callCount)
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(&callCount) > finalCallCount {
		t.Error("goroutines still running after Fetch returned")
	}
}

func TestFetchSingleWorker(t *testing.T) {
	ids := []int{1, 2, 3}
	fn := func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("result_%d", id), nil
	}

	results, err := Fetch(context.Background(), ids, 1, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := []string{"result_1", "result_2", "result_3"}
	for i, r := range results {
		if r != expected[i] {
			t.Errorf("result[%d] = %q, want %q", i, r, expected[i])
		}
	}
}

func TestFetchManyWorkers(t *testing.T) {
	ids := make([]int, 10)
	for i := 0; i < 10; i++ {
		ids[i] = i
	}

	fn := func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("result_%d", id), nil
	}

	results, err := Fetch(context.Background(), ids, 100, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != len(ids) {
		t.Errorf("got %d results, want %d", len(results), len(ids))
	}
}

func TestFetchContextValuePropagation(t *testing.T) {
	type key string
	const testKey key = "testkey"

	ids := []int{1, 2, 3}
	ctx := context.WithValue(context.Background(), testKey, "testvalue")

	fn := func(ctx context.Context, id int) (string, error) {
		val := ctx.Value(testKey)
		if val == "testvalue" {
			return fmt.Sprintf("result_%d", id), nil
		}
		return "", errors.New("context value not propagated")
	}

	results, err := Fetch(ctx, ids, 2, fn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != len(ids) {
		t.Errorf("got %d results, want %d", len(results), len(ids))
	}
}
