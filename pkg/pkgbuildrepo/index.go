package pkgbuildrepo

import (
	"os"
	"path/filepath"
	"strings"

	gosrc "github.com/Morganamilo/go-srcinfo"

	"github.com/Jguer/yay/v13/pkg/text"
)

// Entry is one PKGBUILD found in a repository, keyed by its package base.
type Entry struct {
	RepoName string
	Dir      string
	Pkgbase  string
	Version  string
	Srcinfo  *gosrc.Srcinfo
}

// Index resolves package names to the PKGBUILD-repo entry that provides them.
// Names are resolved in tiers: a real pkgname beats a package base, which in
// turn beats a provides. Within a tier the first claim wins, so earlier repos
// mask later ones. Keeping the tiers separate means an early repo's pkgbase can
// never shadow a later repo's real package of the same name.
type Index struct {
	byPackageName map[string]*Entry
	byPkgbase     map[string]*Entry
	byProvides    map[string]*Entry
}

func NewIndex() *Index {
	return &Index{
		byPackageName: map[string]*Entry{},
		byPkgbase:     map[string]*Entry{},
		byProvides:    map[string]*Entry{},
	}
}

// AddRepo parses the .SRCINFO of each dir and adds its packages to the index.
// Directories whose .SRCINFO is missing, non-regular, or unparseable are
// skipped with a warning: a single broken PKGBUILD must not make the whole repo
// unusable.
func (i *Index) AddRepo(logger *text.Logger, repoName string, dirs []string) {
	for _, dir := range dirs {
		srcinfoPath := filepath.Join(dir, ".SRCINFO")

		info, err := os.Lstat(srcinfoPath)
		if err != nil {
			logger.Warnln("pkgbuild repo", repoName+":", "skipping", dir+":", err)

			continue
		}
		if !info.Mode().IsRegular() {
			logger.Warnln("pkgbuild repo", repoName+":", "skipping", dir+":", ".SRCINFO is not a regular file")

			continue
		}

		si, err := gosrc.ParseFile(srcinfoPath)
		if err != nil {
			logger.Warnln("pkgbuild repo", repoName+":", "skipping", dir+":", err)

			continue
		}

		entry := &Entry{
			RepoName: repoName,
			Dir:      dir,
			Pkgbase:  si.Pkgbase,
			Version:  si.Version(),
			Srcinfo:  si,
		}

		claim(i.byPkgbase, si.Pkgbase, entry)

		for _, pkg := range si.SplitPackages() {
			claim(i.byPackageName, pkg.Pkgname, entry)

			for _, prov := range pkg.Provides {
				claim(i.byProvides, provideName(prov.Value), entry)
			}
		}
	}
}

// GetPackage resolves only a concrete package name. Package-base aliases and
// provides are intentionally excluded because they do not establish ownership.
func (i *Index) GetPackage(name string) (*Entry, bool) {
	e, ok := i.byPackageName[name]

	return e, ok
}

// Get resolves a package name to its entry, preferring a real package name over
// a package base, and either over a provides.
func (i *Index) Get(name string) (*Entry, bool) {
	for _, tier := range []map[string]*Entry{i.byPackageName, i.byPkgbase, i.byProvides} {
		if e, ok := tier[name]; ok {
			return e, true
		}
	}

	return nil, false
}

func claim(tier map[string]*Entry, name string, entry *Entry) {
	if name == "" {
		return
	}

	if _, exists := tier[name]; !exists {
		tier[name] = entry
	}
}

// provideName strips any version constraint from a provides value, e.g.
// "libfoo.so=1" or "bar>=2.0" becomes the bare package name.
func provideName(value string) string {
	if i := strings.IndexAny(value, "=<>"); i >= 0 {
		return value[:i]
	}

	return value
}
