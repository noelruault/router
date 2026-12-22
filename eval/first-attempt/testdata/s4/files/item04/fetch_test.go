package item04

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchBasic(t *testing.T) {
	ids := []int{1, 2, 3}
	results, err := Fetch(context.Background(), ids, 2, func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("result_%d", id), nil
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	expected := []string{"result_1", "result_2", "result_3"}
	for i, res := range results {
		if res != expected[i] {
			t.Errorf("result[%d]: expected %q, got %q", i, expected[i], res)
		}
	}
}

func TestFetchEmptyIds(t *testing.T) {
	results, err := Fetch(context.Background(), []int{}, 2, func(ctx context.Context, id int) (string, error) {
		t.Fatal("fn should not be called")
		return "", nil
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 0 {
		t.Fatalf("expected empty results, got %d", len(results))
	}
}

func TestFetchAlreadyCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var called int32
	results, err := Fetch(ctx, []int{1, 2, 3}, 2, func(ctx context.Context, id int) (string, error) {
		atomic.AddInt32(&called, 1)
		return "", nil
	})

	if err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	if results != nil {
		t.Fatalf("expected nil results, got %v", results)
	}

	if called != 0 {
		t.Fatalf("fn should not be called, but was called %d times", called)
	}
}

func TestFetchError(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	expectedErr := errors.New("test error")
	var callCount int32

	results, err := Fetch(context.Background(), ids, 2, func(ctx context.Context, id int) (string, error) {
		atomic.AddInt32(&callCount, 1)
		if id == 3 {
			return "", expectedErr
		}
		time.Sleep(10 * time.Millisecond)
		return fmt.Sprintf("result_%d", id), nil
	})

	if err != expectedErr {
		t.Fatalf("expected %v, got %v", expectedErr, err)
	}

	if results == nil {
		t.Fatal("expected results to be non-nil")
	}

	if len(results) != 5 {
		t.Fatalf("expected 5 results, got %d", len(results))
	}
}

func TestFetchWorkerLimit(t *testing.T) {
	maxConcurrent := int32(0)
	currentConcurrent := int32(0)
	ids := []int{1, 2, 3, 4, 5, 6}
	workers := 2

	_, _ = Fetch(context.Background(), ids, workers, func(ctx context.Context, id int) (string, error) {
		curr := atomic.AddInt32(&currentConcurrent, 1)
		for {
			max := atomic.LoadInt32(&maxConcurrent)
			if curr <= int32(max) {
				break
			}
			if atomic.CompareAndSwapInt32(&maxConcurrent, max, curr) {
				break
			}
		}

		time.Sleep(5 * time.Millisecond)
		atomic.AddInt32(&currentConcurrent, -1)
		return fmt.Sprintf("result_%d", id), nil
	})

	if maxConcurrent > int32(workers) {
		t.Errorf("exceeded worker limit: max concurrent was %d, limit was %d", maxConcurrent, workers)
	}
}

func TestFetchOrder(t *testing.T) {
	ids := []int{10, 20, 30, 40, 50}
	results, err := Fetch(context.Background(), ids, 3, func(ctx context.Context, id int) (string, error) {
		time.Sleep(time.Duration(id%10) * time.Millisecond)
		return fmt.Sprintf("r_%d", id), nil
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := []string{"r_10", "r_20", "r_30", "r_40", "r_50"}
	for i, res := range results {
		if res != expected[i] {
			t.Errorf("result[%d]: expected %q, got %q", i, expected[i], res)
		}
	}
}

func TestFetchWorkersZero(t *testing.T) {
	ids := []int{1, 2, 3}
	results, err := Fetch(context.Background(), ids, 0, func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("result_%d", id), nil
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}
}

func TestFetchWorkersNegative(t *testing.T) {
	ids := []int{1, 2, 3}
	results, err := Fetch(context.Background(), ids, -1, func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("result_%d", id), nil
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}
}

func TestFetchContextCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var called bool
	results, err := Fetch(ctx, []int{1}, 1, func(fctx context.Context, id int) (string, error) {
		called = true
		return "", nil
	})

	if called {
		t.Fatal("fn should not be called with cancelled context")
	}

	if err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	if results != nil {
		t.Fatalf("expected nil results, got %v", results)
	}
}

func TestFetchNoGoroutineLeaks(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}

	_, _ = Fetch(context.Background(), ids, 2, func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("result_%d", id), nil
	})

	time.Sleep(100 * time.Millisecond)

	expectedGoroutines := runtime.NumGoroutine()

	for i := 0; i < 10; i++ {
		_, _ = Fetch(context.Background(), ids, 2, func(ctx context.Context, id int) (string, error) {
			return fmt.Sprintf("result_%d", id), nil
		})
	}

	finalGoroutines := runtime.NumGoroutine()
	if finalGoroutines > expectedGoroutines+1 {
		t.Fatalf("goroutine leak detected: expected ~%d, got %d", expectedGoroutines, finalGoroutines)
	}
}

func TestFetchConcurrentResultCollection(t *testing.T) {
	ids := make([]int, 100)
	for i := 0; i < 100; i++ {
		ids[i] = i
	}

	results, err := Fetch(context.Background(), ids, 5, func(ctx context.Context, id int) (string, error) {
		return fmt.Sprintf("r_%d", id), nil
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for i, res := range results {
		expected := fmt.Sprintf("r_%d", i)
		if res != expected {
			t.Errorf("result[%d]: expected %q, got %q", i, expected, res)
		}
	}
}

func TestFetchErrorPreservesPartialResults(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	expectedErr := errors.New("test error")

	results, err := Fetch(context.Background(), ids, 2, func(ctx context.Context, id int) (string, error) {
		if id == 3 {
			return "", expectedErr
		}
		return fmt.Sprintf("r_%d", id), nil
	})

	if err != expectedErr {
		t.Fatalf("expected %v, got %v", expectedErr, err)
	}

	if len(results) != 5 {
		t.Fatalf("expected 5 results, got %d", len(results))
	}
}

func TestFetchMultipleErrors(t *testing.T) {
	ids := []int{1, 2, 3, 4, 5}
	err1 := errors.New("error 1")
	err2 := errors.New("error 2")

	results, err := Fetch(context.Background(), ids, 2, func(ctx context.Context, id int) (string, error) {
		if id == 2 {
			return "", err1
		}
		if id == 4 {
			return "", err2
		}
		return fmt.Sprintf("r_%d", id), nil
	})

	if err != err1 && err != err2 {
		t.Fatalf("expected first error, got %v", err)
	}

	if results == nil {
		t.Fatal("expected results to be non-nil")
	}
}

func TestFetchFunctionChecksContext(t *testing.T) {
	ids := []int{1, 2, 3}
	expectedErr := errors.New("fn error")

	results, err := Fetch(context.Background(), ids, 2, func(fctx context.Context, id int) (string, error) {
		if id == 2 {
			select {
			case <-fctx.Done():
				return "", fctx.Err()
			case <-time.After(1 * time.Millisecond):
				break
			}
			return "", expectedErr
		}
		return fmt.Sprintf("r_%d", id), nil
	})

	if err != expectedErr {
		t.Fatalf("expected %v, got %v", expectedErr, err)
	}

	if results == nil {
		t.Fatal("expected results")
	}
}
