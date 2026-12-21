package main

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/leonelquinteros/gotext"

	"github.com/Jguer/yay/v13/pkg/dep"
	"github.com/Jguer/yay/v13/pkg/pkgbuildrepo"
	"github.com/Jguer/yay/v13/pkg/runtime"
)

const pkgbuildReposCacheDir = ".pkgbuild-repos"

// loadPkgbuildRepoIndex returns nil when no repos apply to this run.
func loadPkgbuildRepoIndex(ctx context.Context, run *runtime.Runtime, refresh bool) (*pkgbuildrepo.Index, error) {
	if len(run.Cfg.PkgbuildRepos) == 0 || !run.Cfg.Mode.AtLeastAUR() {
		return nil, nil
	}

	cacheDir := filepath.Join(run.Cfg.BuildDir, pkgbuildReposCacheDir)

	index, err := pkgbuildrepo.Load(ctx, run.Logger.Child("pkgbuildrepo"), run.CmdBuilder,
		run.Cfg.PkgbuildRepos, cacheDir, refresh)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", gotext.Get("error loading PKGBUILD repositories"), err)
	}

	return index, nil
}

func attachPkgbuildRepos(ctx context.Context, run *runtime.Runtime,
	grapher *dep.Grapher, refresh bool,
) error {
	index, err := loadPkgbuildRepoIndex(ctx, run, refresh)
	if err != nil {
		return err
	}

	grapher.SetPkgbuildRepos(index)

	return nil
}
