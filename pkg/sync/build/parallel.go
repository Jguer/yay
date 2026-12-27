package build

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"strings"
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

// All workers read the same output assignments, frozen before --nobuild.
type layerPlan struct {
	limit             int
	owners            map[string]string
	sourcePreparation map[string]chan struct{}
}

// makepkg may update a shared VCS checkout in SRCDEST and then copy it
// into srcdir. Keep that pair of operations together across VCS recipes.
// Compilation and packaging can still run concurrently.
func usesVCS(sources []gosrc.ArchString) bool {
	for _, source := range sources {
		url := source.Value
		if _, value, ok := strings.Cut(url, "::"); ok {
			url = value
		}
		scheme, _, ok := strings.Cut(url, ":")
		if !ok {
			continue
		}
		protocol, _, _ := strings.Cut(scheme, "+")
		switch protocol {
		case "bzr", "fossil", "git", "hg", "svn":
			return true
		}
	}
	return false
}

var errPlanChanged = errors.New(gotext.Get("package outputs changed during preparation"))

func (installer *Installer) readBuildInfo(ctx context.Context, dir string) (*gosrc.Srcinfo, error) {
	cmd := installer.exeCmd.BuildMakepkgCmd(ctx, dir, "--printsrcinfo")
	// A subprocess may keep makepkg's output pipes open after cancellation.
	cmd.WaitDelay = time.Second
	out, stderr, err := installer.exeCmd.Capture(cmd)
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", dir, err, stderr)
	}
	return gosrc.Parse(out)
}

// pkgver() can rewrite a recipe during --nobuild. Never let a worker write
// an archive outside its original assignments, even if the name was unused.
func (installer *Installer) checkOutputs(ctx context.Context, plan layerPlan,
	dir, base string, dests map[string]string,
) error {
	for name := range dests {
		if plan.owners[name] != base {
			return fmt.Errorf("%w: %s (%s)", errPlanChanged, name, dir)
		}
	}
	// A dynamic pkgbase can change even when the version stays the same.
	current, err := installer.readBuildInfo(ctx, dir)
	if err != nil {
		return fmt.Errorf("%w: %w", errPlanChanged, err)
	}
	if current.Pkgbase != base {
		return fmt.Errorf("%w: %s (%s)", errPlanChanged, current.Pkgbase, dir)
	}
	for i := range current.Packages {
		if name := current.Packages[i].Pkgname; plan.owners[name] != base {
			return fmt.Errorf("%w: %s (%s)", errPlanChanged, name, dir)
		}
	}
	return nil
}

// Recheck recipes after edits, hooks and previous layers. With a shared
// BUILDDIR, makepkg derives its workspace from pkgbase, not the checkout path.
func (installer *Installer) verifiedLayer(ctx context.Context, layer map[string]*dep.InstallInfo,
	buildDirs map[string]string, lastLayer bool, plan *layerPlan,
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

	err := runParallel(ctx, checks, plan.limit, func(base string, result *check) error {
		dir := buildDirs[base]
		result.info, result.err = installer.readBuildInfo(ctx, dir)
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
	plan.owners = make(map[string]string)
	plan.sourcePreparation = make(map[string]chan struct{})
	sourceLock := make(chan struct{}, 1)
	sourceOwners := make(map[string]string)
	for base, result := range checks {
		if result.err != nil {
			continue
		}
		if usesVCS(result.info.Source) {
			plan.sourcePreparation[base] = sourceLock
		}
		// Retries of failed source downloads also write to SRCDEST.
		// makepkg uses the alias before :: or the last URL component.
		for _, src := range result.info.Source {
			name, _, aliased := strings.Cut(src.Value, "::")
			if !aliased {
				name = path.Base(src.Value)
			}
			if prev, ok := sourceOwners[name]; ok && prev != base {
				plan.sourcePreparation[base] = sourceLock
				plan.sourcePreparation[prev] = sourceLock
			}
			sourceOwners[name] = base
		}
		names := []string{base + "-debug"}
		for i := range result.info.Packages {
			names = append(names, result.info.Packages[i].Pkgname)
		}
		for _, name := range names {
			if owner, ok := plan.owners[name]; ok && owner != base {
				return nil, errors.New(gotext.Get(
					"package bases %s and %s may both produce %s, build them separately with distinct output directories",
					owner, base, name))
			}
			plan.owners[name] = base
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
		if result.err != nil && (!lastLayer || errors.Is(result.err, errPlanChanged)) {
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
	dispatch, stop := context.WithCancel(ctx)
	defer stop()
	// A later failure can rule out retrying a layer even after dispatch stops.
	failures := make([]error, min(limit, len(tasks)))
	var workers sync.WaitGroup
	for i := range failures {
		workers.Go(func() {
			for base := range jobs {
				if dispatch.Err() != nil {
					return
				}
				if err := run(base, tasks[base]); err != nil {
					failures[i] = err
					stop()
					return
				}
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return errors.Join(failures...)
}
