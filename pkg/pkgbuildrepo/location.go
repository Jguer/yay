package pkgbuildrepo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/leonelquinteros/gotext"

	"github.com/Jguer/yay/v13/pkg/download"
	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/settings/exe"
	"github.com/Jguer/yay/v13/pkg/text"
)

type Location struct {
	Dir      string
	IsGit    bool
	CloneURL string
}

func Resolve(name, url, cacheDir string) Location {
	if path, ok := strings.CutPrefix(url, "file://"); ok {
		return Location{Dir: path}
	}

	if isGitURL(url) {
		return Location{
			Dir:      filepath.Join(cacheDir, name),
			IsGit:    true,
			CloneURL: strings.TrimPrefix(url, "git+"),
		}
	}

	return Location{Dir: url}
}

// Refresh clones missing git repos and pulls existing ones only when refresh is
// set. A failed pull keeps the existing checkout so yay stays usable offline.
func Refresh(ctx context.Context, logger *text.Logger, cmdBuilder exe.GitCmdBuilder,
	name, url, cacheDir string, refresh bool,
) (Location, error) {
	loc := Resolve(name, url, cacheDir)
	if err := ctx.Err(); err != nil {
		return loc, err
	}
	if !loc.IsGit {
		return loc, nil
	}

	cloned := isGitCheckout(loc.Dir)
	if cloned && !refresh {
		return loc, nil
	}

	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return loc, err
	}

	if cloned {
		if err := setRemoteURL(ctx, cmdBuilder, loc); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return loc, ctxErr
			}
			logger.Warnln("pkgbuild repo", name+":", err)
		}
	}

	if err := download.PkgbuildRepoClone(ctx, cmdBuilder, loc.CloneURL, name, cacheDir); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return loc, ctxErr
		}
		if cloned {
			logger.Warnln("pkgbuild repo", name+":", gotext.Get("using existing checkout:"), err)

			return loc, nil
		}

		return loc, err
	}

	return loc, nil
}

func isGitCheckout(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))

	return err == nil
}

func setRemoteURL(ctx context.Context, cmdBuilder exe.GitCmdBuilder, loc Location) error {
	_, stderr, err := cmdBuilder.Capture(
		cmdBuilder.BuildGitCmd(ctx, loc.Dir, "remote", "set-url", "origin", loc.CloneURL))
	if err != nil {
		return fmt.Errorf("%s%w", stderr, err)
	}

	return nil
}

func isGitURL(url string) bool {
	bare := strings.TrimPrefix(url, "git+")

	for _, scheme := range settings.PkgbuildRepoGitSchemes {
		if strings.HasPrefix(bare, scheme) {
			return true
		}
	}

	if strings.Contains(bare, "://") || strings.Contains(bare, "::") {
		return false
	}

	if settings.IsPkgbuildRepoScpURL(bare) {
		return true
	}

	return strings.HasSuffix(bare, ".git")
}
