package build

import (
	"context"
	"fmt"
	"sync"

	gosrc "github.com/Morganamilo/go-srcinfo"
	"github.com/leonelquinteros/gotext"
)

type buildResult struct {
	dests map[string]string
	err   error
}

// After edits and hooks, check every recipe against the base used to plan
// the build. With a shared BUILDDIR, makepkg derives its workspace from
// pkgbase, not the checkout path. Finish all checks before starting any build.
func (installer *Installer) verifyBuildBases(ctx context.Context, dirs map[string]string) error {
	return runParallel(ctx, dirs, installer.parallelBuilds, func(base, dir string) error {
		cmd := installer.exeCmd.BuildMakepkgCmd(ctx, dir, "--printsrcinfo")
		out, stderr, err := installer.exeCmd.Capture(cmd)
		if err != nil {
			return fmt.Errorf("%s: %w: %s", dir, err, stderr)
		}
		current, err := gosrc.Parse(out)
		if err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
		if current.Pkgbase != base {
			return fmt.Errorf("%s: %s", dir,
				gotext.Get("expected pkgbase %s, found %s. Regenerate .SRCINFO before building in parallel", base, current.Pkgbase))
		}
		return nil
	})
}

// Each package base owns one result, even if several split packages need it.
// Only the caller collects archives and updates installation state.
func buildParallel(ctx context.Context, bases []string, limit int, lastLayer bool,
	build func(string) (map[string]string, error),
) (map[string]*buildResult, error) {
	results := make(map[string]*buildResult, len(bases))
	for _, base := range bases {
		if results[base] == nil {
			results[base] = &buildResult{}
		}
	}
	err := runParallel(ctx, results, limit, func(base string, result *buildResult) error {
		result.dests, result.err = build(base)
		if result.err != nil && !lastLayer {
			return fmt.Errorf("%s - %w", gotext.Get("error making: %s", base), result.err)
		}
		return nil
	})
	return results, err
}

// Stop dispatching on failure, but wait for in-flight commands before
// returning control to the installer.
func runParallel[T any](ctx context.Context, tasks map[string]T, limit int, run func(string, T) error) error {
	jobs := make(chan string, len(tasks))
	for base := range tasks {
		jobs <- base
	}
	close(jobs)
	dispatch, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var workers sync.WaitGroup
	for range min(limit, len(tasks)) {
		workers.Go(func() {
			for base := range jobs {
				if dispatch.Err() != nil {
					return
				}
				if err := run(base, tasks[base]); err != nil {
					stop(err)
					return
				}
			}
		})
	}
	workers.Wait()
	return context.Cause(dispatch)
}
