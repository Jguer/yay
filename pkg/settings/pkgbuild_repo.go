package settings

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

const DefaultPkgbuildRepoDepth = 3

// PkgbuildRepo packages take priority over the AUR. Name comes from the
// yay.opt.pkgbuild_repos table key.
type PkgbuildRepo struct {
	Name  string `json:"name" lua:"name"`
	URL   string `json:"url" lua:"url"`
	Depth int    `json:"depth" lua:"depth"`
}

func (c *Configuration) NormalizePkgbuildRepos() error {
	seen := make(map[string]struct{}, len(c.PkgbuildRepos))

	for i := range c.PkgbuildRepos {
		name := c.PkgbuildRepos[i].Name
		if name == "" || name == "." || strings.HasPrefix(name, "-") || !filepath.IsLocal(name) || filepath.Base(name) != name {
			return fmt.Errorf("invalid PKGBUILD repository name %q", name)
		}

		if _, dup := seen[name]; dup {
			return fmt.Errorf("duplicate PKGBUILD repository name %q", name)
		}
		seen[name] = struct{}{}

		if err := validatePkgbuildRepoURL(name, c.PkgbuildRepos[i].URL); err != nil {
			return err
		}

		if c.PkgbuildRepos[i].Depth <= 0 {
			c.PkgbuildRepos[i].Depth = DefaultPkgbuildRepoDepth
		}
	}

	return nil
}

var insecurePkgbuildRepoSchemes = []string{"http://", "git://"}

// PkgbuildRepoGitSchemes is shared by validation and pkgbuildrepo.Resolve so
// the two cannot disagree on what gets cloned.
var PkgbuildRepoGitSchemes = []string{"https://", "ssh://", "file://"}

// IsPkgbuildRepoScpURL matches git's scp-like syntax (host:path, colon before
// any slash).
func IsPkgbuildRepoScpURL(url string) bool {
	bare := strings.TrimPrefix(url, "git+")
	if filepath.IsAbs(bare) || strings.Contains(bare, "://") || strings.Contains(bare, "::") {
		return false
	}

	colon := strings.IndexByte(bare, ':')
	slash := strings.IndexByte(bare, '/')

	return colon > 0 && colon < len(bare)-1 && (slash == -1 || colon < slash)
}

func validatePkgbuildRepoURL(name, url string) error {
	if url == "" {
		return fmt.Errorf("PKGBUILD repository %q has no url", name)
	}

	if strings.HasPrefix(url, "-") {
		return fmt.Errorf("PKGBUILD repository %q has an invalid url %q", name, url)
	}

	bare := strings.TrimPrefix(url, "git+")
	for _, scheme := range insecurePkgbuildRepoSchemes {
		if strings.HasPrefix(bare, scheme) {
			return fmt.Errorf("PKGBUILD repository %q uses insecure protocol %s in %q",
				name, strings.TrimSuffix(scheme, "://"), url)
		}
	}

	if path, ok := strings.CutPrefix(bare, "file://"); ok && !filepath.IsAbs(path) {
		return fmt.Errorf("PKGBUILD repository %q url %q must be absolute", name, url)
	}

	if scheme, _, ok := strings.Cut(bare, "://"); ok {
		if slices.Contains(PkgbuildRepoGitSchemes, scheme+"://") {
			return nil
		}

		return fmt.Errorf("PKGBUILD repository %q uses unsupported protocol %s in %q", name, scheme, url)
	}

	if !filepath.IsAbs(url) && !IsPkgbuildRepoScpURL(url) {
		return fmt.Errorf("PKGBUILD repository %q url %q must be absolute", name, url)
	}

	return nil
}
