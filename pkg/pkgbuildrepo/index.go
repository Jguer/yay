package pkgbuildrepo

import (
	"os"
	"path/filepath"
	"strings"

	gosrc "github.com/Morganamilo/go-srcinfo"

	"github.com/Jguer/yay/v13/pkg/text"
)

type Entry struct {
	RepoName string
	Dir      string
	Pkgbase  string
	Version  string
	Srcinfo  *gosrc.Srcinfo
}

// Index resolves names by priority: pkgname, then pkgbase, then provides.
// Within each tier the first repo to claim a name wins.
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

// GetPackage and Get are safe on a nil Index.
func (i *Index) GetPackage(name string) (*Entry, bool) {
	if i == nil {
		return nil, false
	}

	e, ok := i.byPackageName[name]

	return e, ok
}

func (i *Index) Get(name string) (*Entry, bool) {
	if i == nil {
		return nil, false
	}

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

func provideName(value string) string {
	if i := strings.IndexAny(value, "=<>"); i >= 0 {
		return value[:i]
	}

	return value
}
