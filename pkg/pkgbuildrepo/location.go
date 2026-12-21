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

// Location describes where a repository's PKGBUILDs live on disk and how the
// directory is kept up to date.
type Location struct {
	// Dir is the local directory scanned for PKGBUILDs.
	Dir string
	// IsGit reports whether Dir is a git checkout refreshed via clone/pull.
	IsGit bool
	// CloneURL is the git URL to clone/pull when IsGit is true.
	CloneURL string
}

// Resolve maps a repo's configured URL to a Location, following the makepkg
// source convention: remote schemes and git+file:// point at a git checkout in
// cacheDir/name; plain file:// and bare paths are used in place.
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

// Refresh resolves the repo location and, for git repos, ensures the clone
// exists in cacheDir. It always clones a missing repo; an existing clone is
// pulled only when refresh is true, so routine installs work offline while
// -Sy keeps repos up to date. Local directory repos are used in place.
//
// Except for cancellation, a refresh that fails against an existing clone is
// downgraded to a warning: the checkout is stale but still masks the AUR, which
// beats aborting every yay invocation because a remote is unreachable.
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

	// git clones into cacheDir/name, so the cache dir must exist first.
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return loc, err
	}

	// An existing clone keeps pulling from whatever URL it was created with, so
	// point it at the configured one before pulling. Otherwise editing a repo's
	// url in init.lua would silently keep serving the old remote forever.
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

// setRemoteURL repoints an existing clone's origin at the configured URL.
func setRemoteURL(ctx context.Context, cmdBuilder exe.GitCmdBuilder, loc Location) error {
	_, stderr, err := cmdBuilder.Capture(
		cmdBuilder.BuildGitCmd(ctx, loc.Dir, "remote", "set-url", "origin", loc.CloneURL))
	if err != nil {
		return fmt.Errorf("%s%w", stderr, err)
	}

	return nil
}

// isGitURL reports whether url is cloned rather than used in place. Schemes not
// in settings.PkgbuildRepoGitSchemes (http://, git://, anything unsupported)
// never reach here — NormalizePkgbuildRepos rejects them — but treating them as
// non-git keeps this a total function.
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

	// Scp-style SSH URLs do not need a .git suffix. Other bare paths are only
	// git URLs when they name a repository directly.
	if settings.IsPkgbuildRepoScpURL(bare) {
		return true
	}

	return strings.HasSuffix(bare, ".git")
}
