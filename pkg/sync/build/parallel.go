package build

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/Jguer/yay/v13/pkg/dep"

	gosrc "github.com/Morganamilo/go-srcinfo"
	"github.com/leonelquinteros/gotext"
)

type buildResult struct {
	dests map[string]string
	err   error
}

// Recheck recipes after edits, hooks and previous layers. With a shared
// BUILDDIR, makepkg derives its workspace from pkgbase, not the checkout path.
func (installer *Installer) verifiedLayer(ctx context.Context, layer map[string]*dep.InstallInfo,
	buildDirs map[string]string, lastLayer bool,
) (map[string]*dep.InstallInfo, error) {
	type check struct {
		info *gosrc.Srcinfo
		err  error
	}
	checks := make(map[string]*check)
	for _, info := range layer {
		if info.Source.IsBuiltFromSource() {
			checks[info.AURBase] = &check{}
		}
	}
	if len(checks) < 2 {
		return layer, nil
	}

	err := runParallel(ctx, checks, installer.parallelBuilds, func(base string, result *check) error {
		dir := buildDirs[base]
		cmd := installer.exeCmd.BuildMakepkgCmd(ctx, dir, "--printsrcinfo")
		// A subprocess may keep makepkg's output pipes open after cancellation.
		cmd.WaitDelay = time.Second
		out, stderr, err := installer.exeCmd.Capture(cmd)
		if err != nil {
			result.err = fmt.Errorf("%s: %w: %s", dir, err, stderr)
		} else {
			result.info, result.err = gosrc.Parse(out)
		}
		if result.err != nil {
			if lastLayer {
				return nil // Other independent bases can still build.
			}
			return fmt.Errorf("%s: %w", base, result.err)
		}
		if result.info.Pkgbase != base {
			return fmt.Errorf("%s: %s", dir,
				gotext.Get("expected pkgbase %s, found %s. Regenerate .SRCINFO before building in parallel", base, result.info.Pkgbase))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// With a shared PKGDEST, even unrequested split packages and
	// automatically generated debug packages can overwrite each other.
	owners := make(map[string]string)
	for base, result := range checks {
		if result.err != nil {
			continue
		}
		names := []string{base + "-debug"}
		for i := range result.info.Packages {
			names = append(names, result.info.Packages[i].Pkgname)
		}
		for _, name := range names {
			if owner, ok := owners[name]; ok && owner != base {
				return nil, errors.New(gotext.Get(
					"package bases %s and %s may both produce %s, build them separately with distinct output directories",
					owner, base, name))
			}
			owners[name] = base
		}
	}

	verified := maps.Clone(layer)
	for name, info := range layer {
		if result := checks[info.AURBase]; info.Source.IsBuiltFromSource() && result.err != nil {
			installer.failedAndIgnored[name] = result.err
			delete(verified, name)
		}
	}
	return verified, nil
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
