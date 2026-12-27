package build

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParallelBuildLimitAndSplitPackages(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var count atomic.Int32
		results, err := buildParallel(t.Context(), []string{"a", "b", "a", "c"}, 2, true,
			func(base string) (map[string]string, error) {
				count.Add(1)
				time.Sleep(time.Second)
				return map[string]string{base: base + ".pkg"}, nil
			})
		require.NoError(t, err)
		require.EqualValues(t, 3, count.Load())
		require.Len(t, results, 3)
		require.Equal(t, 2*time.Second, time.Since(start))
		for base, result := range results {
			require.Equal(t, base+".pkg", result.dests[base])
		}
	})
}

func TestParallelBuildFailure(t *testing.T) {
	t.Parallel()
	failure := errors.New("build failed")
	build := func(base string) (map[string]string, error) {
		if base == "bad" {
			return nil, failure
		}
		return map[string]string{base: "archive"}, nil
	}
	bases := []string{"bad", "good"}
	results, err := buildParallel(t.Context(), bases, 2, true, build)
	require.NoError(t, err)
	require.ErrorIs(t, results["bad"].err, failure)
	require.Equal(t, "archive", results["good"].dests["good"])

	_, err = buildParallel(t.Context(), bases, 2, false, build)
	require.ErrorIs(t, err, failure)
}

func TestParallelBuildCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := buildParallel(ctx, []string{"a", "b"}, 2, true, func(string) (map[string]string, error) {
		t.Error("started build after cancellation")
		return nil, nil
	})
	require.ErrorIs(t, err, context.Canceled)
}

func TestParallelBuildLatePlanChangePreventsRetry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		failure := errors.New("ordinary failure")
		_, err := buildParallel(t.Context(), []string{"a", "b"}, 2, false,
			func(base string) (map[string]string, error) {
				if base == "a" {
					time.Sleep(time.Second)
					return nil, failure
				}
				time.Sleep(2 * time.Second)
				return nil, errPlanChanged
			})
		require.ErrorIs(t, err, failure)
		require.ErrorIs(t, err, errPlanChanged)
	})
}
