package item04

import (
	"context"
	"sync"
)

type workItem struct {
	index int
	id    int
}

type resultItem struct {
	index int
	value string
	err   error
}

func Fetch(ctx context.Context, ids []int, workers int, fn func(context.Context, int) (string, error)) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if len(ids) == 0 {
		return []string{}, nil
	}

	if workers <= 0 {
		workers = 1
	}

	results := make([]string, len(ids))
	workChan := make(chan workItem, workers)
	resultChan := make(chan resultItem, workers)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for work := range workChan {
				value, err := fn(ctx, work.id)
				resultChan <- resultItem{index: work.index, value: value, err: err}
			}
		}()
	}

	go func() {
		defer close(workChan)
		for i, id := range ids {
			workChan <- workItem{index: i, id: id}
		}
	}()

	var firstErr error
	for i := 0; i < len(ids); i++ {
		result := <-resultChan
		if result.err != nil && firstErr == nil {
			firstErr = result.err
			cancel()
		}
		results[result.index] = result.value
	}

	wg.Wait()
	return results, firstErr
}
