package item04

import (
	"context"
	"sync"
)

type work struct {
	idx int
	id  int
}

type result struct {
	idx int
	val string
	err error
}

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

	// Create a child context for cancellation
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Channels for work distribution and result collection
	workChan := make(chan work, workers)
	resultChan := make(chan result, len(ids))
	countChan := make(chan int, 1)

	var wg sync.WaitGroup

	// Launch worker goroutines
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for w := range workChan {
				val, err := fn(ctx, w.id)
				resultChan <- result{idx: w.idx, val: val, err: err}
			}
		}()
	}

	// Feed work to workers in a separate goroutine
	go func() {
		count := 0
		for idx, id := range ids {
			select {
			case workChan <- work{idx: idx, id: id}:
				count++
			case <-ctx.Done():
				break
			}
		}
		close(workChan)
		countChan <- count
	}()

	// Collect results
	results := make([]string, len(ids))
	var firstErr error
	var mu sync.Mutex

	count := <-countChan
	for i := 0; i < count; i++ {
		res := <-resultChan
		if res.err != nil {
			mu.Lock()
			if firstErr == nil {
				firstErr = res.err
				cancel() // Cancel remaining work
			}
			mu.Unlock()
		} else if firstErr == nil {
			results[res.idx] = res.val
		}
	}

	// Wait for all workers to finish
	wg.Wait()

	return results, firstErr
}
