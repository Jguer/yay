package pkgbuildrepo

import (
	"context"
	"fmt"

	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/settings/exe"
	"github.com/Jguer/yay/v13/pkg/text"
)

// Load fails on any repo error: skipping a repo would silently fall back to the
// AUR package it was configured to mask.
func Load(ctx context.Context, logger *text.Logger, cmdBuilder exe.ICmdBuilder,
	repos []settings.PkgbuildRepo, cacheDir string, refresh bool,
) (*Index, error) {
	idx := NewIndex()

	for i := range repos {
		repo := repos[i]

		loc, err := Refresh(ctx, logger, cmdBuilder, repo.Name, repo.URL, cacheDir, refresh)
		if err != nil {
			return nil, fmt.Errorf("refreshing pkgbuild repo %q: %w", repo.Name, err)
		}

		dirs, err := Scan(loc.Dir, repo.Depth)
		if err != nil {
			return nil, fmt.Errorf("scanning pkgbuild repo %q: %w", repo.Name, err)
		}

		idx.AddRepo(logger, repo.Name, dirs)
	}

	return idx, nil
}
