package build

import (
	"context"
	"fmt"
	"sync"

	"github.com/leonelquinteros/gotext"
)

type buildResult struct {
	dests map[string]string
	err   error
}

// Each package base owns one result, even if several split packages need it.
// Only the caller collects archives and updates installation state.
func buildParallel(ctx context.Context, bases []string, limit int, lastLayer bool,
	build func(string) (map[string]string, error),
) (map[string]*buildResult, error) {
	results := make(map[string]*buildResult, len(bases))
	jobs := make(chan string, len(bases))
	for _, base := range bases {
		if results[base] == nil {
			results[base] = &buildResult{}
			jobs <- base
		}
	}
	close(jobs)

	// Stop dispatching after a dependency failure, but let running makepkg
	// commands finish before the installer retries the merged layer.
	dispatch, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var workers sync.WaitGroup
	for range min(limit, len(results)) {
		workers.Go(func() {
			for base := range jobs {
				if dispatch.Err() != nil {
					return
				}
				result := results[base]
				result.dests, result.err = build(base)
				if result.err != nil && !lastLayer {
					stop(fmt.Errorf("%s - %w", gotext.Get("error making: %s", base), result.err))
					return
				}
			}
		})
	}
	workers.Wait()
	return results, context.Cause(dispatch)
}
