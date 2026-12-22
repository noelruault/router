package item04

import (
	"context"
	"sync"
)

func Fetch(ctx context.Context, ids []int, workers int, fn func(context.Context, int) (string, error)) ([]string, error) {
	// Check if context is already cancelled
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Handle empty ids
	if len(ids) == 0 {
		return []string{}, nil
	}

	// Normalize workers
	if workers <= 0 {
		workers = 1
	}

	// Create a cancel context for in-flight workers
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Results slice to maintain order
	results := make([]string, len(ids))

	// Channel to send work
	workChan := make(chan workItem, workers)
	// Channel to receive results
	resultChan := make(chan result, len(ids))

	// WaitGroup to track workers
	var wg sync.WaitGroup

	// Launch workers
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for work := range workChan {
				value, err := fn(cancelCtx, work.id)
				resultChan <- result{idx: work.idx, value: value, err: err}
			}
		}()
	}

	// Send work items
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(workChan)
		for i, id := range ids {
			workChan <- workItem{idx: i, id: id}
		}
	}()

	// Collect results
	var firstErr error
	for i := 0; i < len(ids); i++ {
		res := <-resultChan
		if firstErr == nil {
			if res.err != nil {
				firstErr = res.err
				cancel() // Cancel in-flight workers
			} else {
				results[res.idx] = res.value
			}
		}
	}

	// Wait for all goroutines to exit
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	return results, nil
}

type workItem struct {
	idx int
	id  int
}

type result struct {
	idx   int
	value string
	err   error
}
