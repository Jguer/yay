package pkgbuildrepo

import (
	"context"
	"fmt"

	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/settings/exe"
	"github.com/Jguer/yay/v13/pkg/text"
)

// Load refreshes every configured repo and returns an index of the packages
// they provide. Repos are processed in order, so earlier repos mask later ones
// (and all repos mask the AUR downstream).
//
// Errors are fatal on purpose. A repo exists to mask the AUR, so quietly
// carrying on without it would install the AUR package the user configured the
// repo to override. The one exception is an unreachable remote for a repo that
// is already cloned: Refresh warns and keeps using the existing checkout, which
// still masks (just with older content) and keeps yay usable offline.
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
