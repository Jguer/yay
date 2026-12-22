package db

import (
	"time"

	alpm "github.com/Jguer/dyalpm"

	"github.com/Jguer/yay/v13/pkg/text"
)

type (
	IPackage = alpm.Package
	Depend   = alpm.Depend
)

// VerCmp performs version comparison according to Pacman conventions. Return
// value is <0 if and only if v1 is older than v2.
func VerCmp(v1, v2 string) int {
	return alpm.VerCmp(v1, v2)
}

type Upgrade struct {
	Name          string
	Base          string
	Repository    string
	LocalVersion  string
	RemoteVersion string
	Reason        alpm.PkgReason
	// Technical debt. This is provider specific information
	Extra        string // Extra information to be displayed
	LastModified int64  // Unix timestamp of last AUR modification, 0 for non-AUR packages
	Maintainer   string // AUR maintainer username, empty for orphaned or non-AUR packages
}

type SyncUpgrade struct {
	Package      alpm.Package
	LocalVersion string
	Reason       alpm.PkgReason
}

type Executor interface {
	AlpmArchitectures() ([]string, error)
	BiggestPackages() []IPackage
	Cleanup()
	InstalledRemotePackageNames() []string
	InstalledRemotePackages() map[string]IPackage
	InstalledSyncPackageNames() []string
	IsCorrectVersionInstalled(string, string) bool
	LastBuildTime() time.Time
	LocalPackage(string) IPackage
	LocalPackages() []IPackage
	LocalSatisfierExists(string) bool
	PackageDepends(IPackage) []Depend
	PackageGroups(IPackage) []string
	PackageOptionalDepends(IPackage) []Depend
	PackageProvides(IPackage) []Depend
	PackageReplaces(IPackage) []Depend
	PackagesFromGroup(string) []IPackage
	PackagesFromGroupAndDB(string, string) ([]IPackage, error)
	RefreshHandle() error
	SyncUpgrades(enableDowngrade bool) (
		map[string]SyncUpgrade, error)
	Repos() []string
	SatisfierFromDB(string, string) (IPackage, error)
	SyncPackage(string) IPackage
	SyncPackageFromDB(string, string) IPackage
	SyncPackages(...string) []IPackage
	SyncSatisfier(string) IPackage
	SyncSatisfierExists(string) bool

	SetLogger(logger *text.Logger)
}

// InstalledFromRepo reports whether an installed package was verified by signature,
// i.e. it came from a signed sync repository rather than a local makepkg build.
func InstalledFromRepo(pkg IPackage) bool {
	v, ok := pkg.(interface{ PkgValidation() alpm.PkgValidation })
	return ok && v.PkgValidation()&alpm.PkgValidationSignature != 0
}
