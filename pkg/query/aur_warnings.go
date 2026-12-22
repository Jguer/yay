package query

import (
	"strings"

	"github.com/leonelquinteros/gotext"

	"github.com/Jguer/aur"
	alpm "github.com/Jguer/dyalpm"

	"github.com/Jguer/yay/v13/pkg/db"
	"github.com/Jguer/yay/v13/pkg/text"
)

type AURWarnings struct {
	Orphans    []string
	OutOfDate  []string
	Missing    []string
	LocalNewer []string
	FromRepo   []string

	log *text.Logger
}

func NewWarnings(logger *text.Logger) *AURWarnings {
	return &AURWarnings{log: logger}
}

func (warnings *AURWarnings) AddToWarnings(remote map[string]alpm.Package, aurPkg *aur.Pkg) {
	name := aurPkg.Name
	pkg, ok := remote[name]
	if !ok || pkg.ShouldIgnore() {
		return
	}

	if aurPkg.Maintainer == "" {
		warnings.Orphans = append(warnings.Orphans, name)
	}

	if aurPkg.OutOfDate != 0 {
		warnings.OutOfDate = append(warnings.OutOfDate, name)
	}

	cmp := db.VerCmp(pkg.Version(), aurPkg.Version)

	// Signature-validated means it was installed from a sync repo that has since dropped it.
	if cmp < 0 && db.InstalledFromRepo(pkg) {
		warnings.FromRepo = append(warnings.FromRepo, name)
	}

	if !isDevelPackage(pkg) && cmp > 0 {
		left, right := GetVersionDiff(pkg.Version(), aurPkg.Version)

		newerMsg := gotext.Get("%s: local (%s) is newer than AUR (%s)",
			text.Cyan(name),
			left, right,
		)

		warnings.LocalNewer = append(warnings.LocalNewer, newerMsg)
	}
}

func (warnings *AURWarnings) CalculateMissing(remoteNames []string,
	remote map[string]alpm.Package, aurData map[string]*aur.Pkg,
) {
	for _, name := range remoteNames {
		if _, ok := aurData[name]; !ok && !remote[name].ShouldIgnore() {
			if _, ok := aurData[strings.TrimSuffix(name, "-debug")]; !ok {
				warnings.Missing = append(warnings.Missing, name)
			}
		}
	}
}

func (warnings *AURWarnings) Print() {
	normalMissing, debugMissing := filterDebugPkgs(warnings.Missing)

	if len(normalMissing) > 0 {
		warnings.log.Warnln(gotext.Get("Packages not in AUR:"), formatNames(normalMissing))
	}

	if len(debugMissing) > 0 {
		warnings.log.Warnln(gotext.Get("Missing AUR Debug Packages:"), formatNames(debugMissing))
	}

	if len(warnings.Orphans) > 0 {
		warnings.log.Warnln(gotext.Get("Orphan (unmaintained) AUR Packages:"), formatNames(warnings.Orphans))
	}

	if len(warnings.OutOfDate) > 0 {
		warnings.log.Warnln(gotext.Get("Flagged Out Of Date AUR Packages:"), formatNames(warnings.OutOfDate))
	}

	if len(warnings.FromRepo) > 0 {
		warnings.log.Warnln(gotext.Get("Packages previously installed from a repository, now upgraded from AUR:"),
			formatNames(warnings.FromRepo))
	}

	if len(warnings.LocalNewer) > 0 {
		for _, newer := range warnings.LocalNewer {
			warnings.log.Warnln(newer)
		}
	}
}

func filterDebugPkgs(names []string) (normal, debug []string) {
	normal = make([]string, 0, len(names))
	debug = make([]string, 0, len(names))

	for _, name := range names {
		if strings.HasSuffix(name, "-debug") {
			debug = append(debug, name)
		} else {
			normal = append(normal, name)
		}
	}

	return
}

func formatNames(names []string) string {
	return " " + text.Cyan(strings.Join(names, "  "))
}
