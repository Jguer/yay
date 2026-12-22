package upgrade

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Jguer/aur"
	alpm "github.com/Jguer/dyalpm"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/leonelquinteros/gotext"

	"github.com/Jguer/yay/v13/pkg/db"
	"github.com/Jguer/yay/v13/pkg/dep"
	"github.com/Jguer/yay/v13/pkg/dep/topo"
	"github.com/Jguer/yay/v13/pkg/intrange"
	"github.com/Jguer/yay/v13/pkg/query"
	"github.com/Jguer/yay/v13/pkg/settings"
	settingslua "github.com/Jguer/yay/v13/pkg/settings/lua"
	"github.com/Jguer/yay/v13/pkg/text"
	"github.com/Jguer/yay/v13/pkg/vcs"
)

const cutOffExtra = 2

type UpgradeService struct {
	grapher    *dep.Grapher
	aurCache   aur.QueryClient
	dbExecutor db.Executor
	vcsStore   vcs.Store
	cfg        *settings.Configuration
	log        *text.Logger
	lua        *settingslua.Engine
	noConfirm  bool

	AURWarnings *query.AURWarnings

	// ProviderUpgrades are Lua provider updates to offer in the menu.
	// UserExcludeUpgrades removes the excluded ones. They stay out of the graph,
	// where they could collide with a pacman package of the same name.
	ProviderUpgrades []Upgrade
}

func NewUpgradeService(grapher *dep.Grapher, aurCache aur.QueryClient,
	dbExecutor db.Executor, vcsStore vcs.Store,
	cfg *settings.Configuration, noConfirm bool, logger *text.Logger,
) *UpgradeService {
	return &UpgradeService{
		grapher:     grapher,
		aurCache:    aurCache,
		dbExecutor:  dbExecutor,
		vcsStore:    vcsStore,
		cfg:         cfg,
		noConfirm:   noConfirm,
		log:         logger,
		AURWarnings: query.NewWarnings(logger.Child("warnings")),
	}
}

func (u *UpgradeService) SetLua(engine *settingslua.Engine) {
	u.lua = engine
}

// upGraph adds packages to upgrade to the graph.
func (u *UpgradeService) upGraph(ctx context.Context, graph *topo.Graph[string, *dep.InstallInfo],
	enableDowngrade bool,
	filter Filter,
) (err error) {
	var (
		develUp      UpSlice
		errs         []error
		aurdata      = make(map[string]*aur.Pkg)
		aurUp        UpSlice
		syncUpgrades map[string]db.SyncUpgrade
	)

	remote := u.dbExecutor.InstalledRemotePackages()
	remoteNames := u.dbExecutor.InstalledRemotePackageNames()

	if u.cfg.Mode.AtLeastRepo() {
		syncUpgrades, err = u.dbExecutor.SyncUpgrades(enableDowngrade)
		errs = append(errs, err)

		replaced := u.syncReplacedPackageNames(syncUpgrades)
		remote, remoteNames = dropFromRemote(remote, remoteNames, replaced)
	}

	remoteForVCS := remote

	if u.cfg.Mode.AtLeastAUR() {
		repoMasked, repoErrs := u.graphPkgbuildRepoUpgrades(ctx, graph, remote, enableDowngrade, filter)
		errs = append(errs, repoErrs...)
		remote, remoteNames = dropFromRemote(remote, remoteNames, repoMasked)

		u.log.OperationInfoln(gotext.Get("Searching AUR for updates..."))

		_aurdata, err := u.aurCache.Get(ctx, &aur.Query{Needles: remoteNames, By: aur.Name})

		errs = append(errs, err)

		if err == nil {
			for i := range _aurdata {
				pkg := &_aurdata[i]
				aurdata[pkg.Name] = pkg
				u.AURWarnings.AddToWarnings(remote, pkg)
			}

			u.AURWarnings.CalculateMissing(remoteNames, remote, aurdata)

			aurUp = UpAUR(u.log, remote, aurdata, enableDowngrade)

			if u.cfg.Devel {
				u.log.OperationInfoln(gotext.Get("Checking development packages..."))

				develUp = UpDevel(ctx, u.log, remote, aurdata, u.vcsStore)

				u.vcsStore.CleanOrphans(remoteForVCS)
			}
		}
	}

	aurPkgsAdded := []*aur.Pkg{}

	names := mapset.NewThreadUnsafeSet[string]()
	for i := range develUp.Up {
		up := &develUp.Up[i]
		// check if deps are satisfied for aur packages
		reason := dep.Explicit
		if up.Reason == alpm.PkgReasonDepend {
			reason = dep.Dep
		}

		if filter != nil && !filter(up) {
			continue
		}

		aurPkg := aurdata[up.Name]
		graph = u.grapher.GraphAURTarget(ctx, graph, aurPkg, &dep.InstallInfo{
			Reason:       reason,
			Source:       dep.AUR,
			AURBase:      aurPkg.PackageBase,
			Upgrade:      true,
			Devel:        true,
			LocalVersion: up.LocalVersion,
			Version:      up.RemoteVersion,
			LastModified: up.LastModified,
			Maintainer:   aurPkg.Maintainer,
		})
		names.Add(up.Name)
		aurPkgsAdded = append(aurPkgsAdded, aurPkg)
	}

	for i := range aurUp.Up {
		up := &aurUp.Up[i]
		// add devel packages if they are not already in the list
		if names.Contains(up.Name) {
			continue
		}

		// check if deps are satisfied for aur packages
		reason := dep.Explicit
		if up.Reason == alpm.PkgReasonDepend {
			reason = dep.Dep
		}

		if filter != nil && !filter(up) {
			continue
		}

		aurPkg := aurdata[up.Name]
		graph = u.grapher.GraphAURTarget(ctx, graph, aurPkg, &dep.InstallInfo{
			Reason:       reason,
			Source:       dep.AUR,
			AURBase:      aurPkg.PackageBase,
			Upgrade:      true,
			Version:      up.RemoteVersion,
			LocalVersion: up.LocalVersion,
			LastModified: up.LastModified,
			Maintainer:   aurPkg.Maintainer,
		})
		aurPkgsAdded = append(aurPkgsAdded, aurPkg)
	}

	u.grapher.AddDepsForPkgs(ctx, aurPkgsAdded, graph)

	if u.cfg.Mode.AtLeastRepo() {
		u.log.OperationInfoln(gotext.Get("Searching databases for updates..."))

		for _, up := range syncUpgrades {
			if filter != nil && !filter(&db.Upgrade{
				Name:          up.Package.Name(),
				RemoteVersion: up.Package.Version(),
				Repository:    up.Package.DB().Name(),
				Base:          up.Package.Base(),
				LocalVersion:  up.LocalVersion,
				Reason:        up.Reason,
			}) {
				continue
			}

			upgradeInfo := up
			graph = u.grapher.GraphSyncPkg(ctx, graph, up.Package, &upgradeInfo)
		}
	}

	return errors.Join(errs...)
}

func dropFromRemote(remote map[string]db.IPackage, remoteNames []string,
	drop mapset.Set[string],
) (filteredRemote map[string]db.IPackage, filteredNames []string) {
	if drop.Cardinality() == 0 {
		return remote, remoteNames
	}

	filtered := make(map[string]db.IPackage, len(remote))
	for name, pkg := range remote {
		if !drop.Contains(name) {
			filtered[name] = pkg
		}
	}

	names := slices.DeleteFunc(slices.Clone(remoteNames), func(name string) bool {
		return drop.Contains(name)
	})

	return filtered, names
}

// graphPkgbuildRepoUpgrades returns the installed names owned by a PKGBUILD
// repo so the caller can keep them out of the AUR query.
func (u *UpgradeService) graphPkgbuildRepoUpgrades(ctx context.Context,
	graph *topo.Graph[string, *dep.InstallInfo], remote map[string]db.IPackage,
	enableDowngrade bool, filter Filter,
) (masked mapset.Set[string], errs []error) {
	masked = mapset.NewThreadUnsafeSet[string]()
	repos := u.grapher.PkgbuildRepos()
	if repos == nil {
		return masked, nil
	}

	for name, localPkg := range remote {
		entry, ok := repos.GetPackage(name)
		if !ok {
			continue
		}

		masked.Add(name)

		// The -debug split comes from the same build and is not in the AUR either.
		if debugName := name + "-debug"; remote[debugName] != nil {
			masked.Add(debugName)
		}

		localVersion := localPkg.Version()

		devel := u.cfg != nil && u.cfg.Devel && u.vcsStore != nil &&
			u.vcsStore.ToUpgrade(ctx, name)
		remoteVersion := entry.Version
		if devel {
			remoteVersion = "latest-commit"
		}

		cmp := db.VerCmp(entry.Version, localVersion)
		if !devel && (cmp == 0 || (cmp < 0 && !enableDowngrade)) {
			continue
		}

		if localPkg.ShouldIgnore() {
			printIgnoringPackage(u.log, localPkg, remoteVersion)

			continue
		}

		reason := dep.Explicit
		if localPkg.Reason() == alpm.PkgReasonDepend {
			reason = dep.Dep
		}

		if filter != nil && !filter(&db.Upgrade{
			Name:          name,
			RemoteVersion: remoteVersion,
			Repository:    entry.RepoName,
			Base:          entry.Pkgbase,
			LocalVersion:  localVersion,
			Reason:        localPkg.Reason(),
		}) {
			continue
		}

		if err := u.grapher.GraphPkgbuildRepoUpgrade(
			ctx, graph, entry, name, localVersion, reason, devel,
		); err != nil {
			errs = append(errs, err)
		}
	}

	return masked, errs
}

func (u *UpgradeService) syncReplacedPackageNames(syncUpgrades map[string]db.SyncUpgrade) mapset.Set[string] {
	replaced := mapset.NewThreadUnsafeSet[string]()
	for _, up := range syncUpgrades {
		for _, replacement := range u.dbExecutor.PackageReplaces(up.Package) {
			replaced.Add(replacement.Name)
		}
	}

	return replaced
}

func (u *UpgradeService) graphToUpSlice(graph *topo.Graph[string, *dep.InstallInfo]) (aurUp, repoUp UpSlice) {
	aurUp = UpSlice{Up: make([]Upgrade, 0, graph.Len())}
	repoUp = UpSlice{Up: make([]Upgrade, 0, graph.Len()), Repos: u.dbExecutor.Repos()}

	_ = graph.ForEach(func(name string, info *dep.InstallInfo) error {
		alpmReason := alpm.PkgReasonDepend
		if info.Reason == dep.Explicit {
			alpmReason = alpm.PkgReasonExplicit
		}

		parents := graph.ImmediateDependencies(name)
		extra := ""
		if len(parents) > 0 && !info.Upgrade && info.Reason == dep.MakeDep {
			reducedParents := parents.Slice()[:min(cutOffExtra, len(parents))]
			if len(parents) > cutOffExtra {
				reducedParents = append(reducedParents, "...")
			}
			extra = fmt.Sprintf(" (%s of %s)", dep.ReasonNames[info.Reason], strings.Join(reducedParents, ", "))
		}

		switch info.Source {
		case dep.AUR, dep.PkgbuildRepo:
			repository := info.RepoName
			if info.Source == dep.AUR {
				repository = "aur"
				if info.Devel {
					repository = "devel"
				}
			}

			aurUp.Up = append(aurUp.Up, Upgrade{
				Name:          name,
				RemoteVersion: info.Version,
				Repository:    repository,
				Base:          info.AURBase,
				LocalVersion:  info.LocalVersion,
				Reason:        alpmReason,
				Extra:         extra,
				LastModified:  info.LastModified,
				Maintainer:    info.Maintainer,
			})
		case dep.Sync:
			repoUp.Up = append(repoUp.Up, Upgrade{
				Name:          name,
				RemoteVersion: info.Version,
				Repository:    info.SyncDBName,
				Base:          "",
				LocalVersion:  info.LocalVersion,
				Reason:        alpmReason,
				Extra:         extra,
			})
		}
		return nil
	})

	return aurUp, repoUp
}

func (u *UpgradeService) GraphUpgrades(ctx context.Context,
	graph *topo.Graph[string, *dep.InstallInfo],
	enableDowngrade bool, filter Filter,
) (*topo.Graph[string, *dep.InstallInfo], error) {
	if graph == nil {
		graph = dep.NewGraph()
	}

	err := u.upGraph(ctx, graph, enableDowngrade, filter)
	if err != nil {
		return graph, err
	}

	return graph, nil
}

func (u *UpgradeService) upgradeSelection(graph *topo.Graph[string, *dep.InstallInfo]) UpSlice {
	aurUp, repoUp := u.graphToUpSlice(graph)

	slices.SortFunc(repoUp.Up, repoUp.compare)
	slices.SortFunc(aurUp.Up, aurUp.compare)

	// Provider rows come first so they don't change the numbers of native ones.
	allUp := UpSlice{
		Up:    slices.Clone(u.ProviderUpgrades),
		Repos: append(repoUp.Repos, aurUp.Repos...),
	}
	for i := range repoUp.Up {
		if repoUp.Up[i].LocalVersion == "" && repoUp.Up[i].Reason != alpm.PkgReasonExplicit {
			allUp.PulledDeps = append(allUp.PulledDeps, repoUp.Up[i])
		} else {
			allUp.Up = append(allUp.Up, repoUp.Up[i])
		}
	}

	for i := range aurUp.Up {
		if aurUp.Up[i].LocalVersion == "" && aurUp.Up[i].Reason != alpm.PkgReasonExplicit {
			allUp.PulledDeps = append(allUp.PulledDeps, aurUp.Up[i])
		} else {
			allUp.Up = append(allUp.Up, aurUp.Up[i])
		}
	}

	return allUp
}

func (u *UpgradeService) runUpgradeSelectHook(graph *topo.Graph[string, *dep.InstallInfo], allUp UpSlice) (
	excluded []string, skipMenu bool, err error,
) {
	if u.lua == nil || !u.lua.HasAutocmd(settingslua.EventUpgradeSelect) {
		return []string{}, false, nil
	}

	var result settingslua.UpgradeSelectResult
	result, err = u.lua.RunUpgradeSelect(upgradeSelectEvent(allUp))
	if err != nil {
		return nil, false, err
	}

	excluded = u.pruneUpgradeNames(graph, result.Exclude)
	u.ProviderUpgrades = slices.DeleteFunc(u.ProviderUpgrades, func(up Upgrade) bool {
		return slices.Contains(result.Exclude, up.Repository+"/"+up.Name)
	})

	return excluded, result.SkipMenu, nil
}

func (u *UpgradeService) pruneUpgradeNames(graph *topo.Graph[string, *dep.InstallInfo], names []string) []string {
	excluded := make([]string, 0, len(names))
	for _, name := range names {
		if !graph.Exists(name) {
			continue
		}

		u.log.Debugln("pruning", name)
		excluded = append(excluded, graph.Prune(name)...)
	}

	return excluded
}

func (u *UpgradeService) printUpgradeSelection(allUp UpSlice) {
	if len(allUp.PulledDeps) > 0 {
		u.log.Printf("%s"+text.Bold(" %d ")+"%s\n", text.Bold(text.Cyan("::")),
			len(allUp.PulledDeps), text.Bold(gotext.Get("%s will also be installed for this operation.",
				gotext.GetN("dependency", "dependencies", len(allUp.PulledDeps)))))
		allUp.PrintDeps(u.log)
	}

	u.log.Printf("%s"+text.Bold(" %d ")+"%s\n", text.Bold(text.Cyan("::")),
		len(allUp.Up), text.Bold(gotext.Get("%s to upgrade/install.", gotext.GetN("package", "packages", len(allUp.Up)))))
	allUp.Print(u.log)
}

// userExcludeUpgrades asks the user which packages to exclude from the upgrade and
// removes them from the graph
func (u *UpgradeService) UserExcludeUpgrades(graph *topo.Graph[string, *dep.InstallInfo]) ([]string, error) {
	providerCount := len(u.ProviderUpgrades)
	if graph.Len() == 0 && providerCount == 0 {
		return []string{}, nil
	}
	allUp := u.upgradeSelection(graph)

	excluded, skipMenu, err := u.runUpgradeSelectHook(graph, allUp)
	if err != nil {
		return nil, err
	}
	if skipMenu {
		return excluded, nil
	}
	if len(excluded) > 0 || len(u.ProviderUpgrades) != providerCount {
		// The hook pruned packages; refresh the selection to reflect the
		// smaller graph and skip the menu if nothing is left to upgrade.
		allUp = u.upgradeSelection(graph)
		if len(allUp.Up) == 0 {
			return excluded, nil
		}
	}

	u.printUpgradeSelection(allUp)

	u.log.Infoln(gotext.Get("Packages to exclude: (eg: \"1 2 3\", \"1-3\", \"^4\" or repo name)"))
	u.log.Warnln(gotext.Get("Excluding packages may cause partial upgrades and break systems"))

	numbers, err := u.log.GetInput(u.cfg.AnswerUpgrade, settings.NoConfirm)
	if err != nil {
		return nil, err
	}

	// upgrade menu asks you which packages to NOT upgrade so in this case
	// exclude and include are kind of swapped
	exclude, include, otherExclude, otherInclude := intrange.ParseNumberMenu(numbers)

	// true if user doesn't want to include specific repositories/packages
	noIncludes := len(include) == 0 && otherInclude.Cardinality() == 0

	// No exclusions or inclusions specified, return early
	if noIncludes && len(exclude) == 0 && otherExclude.Cardinality() == 0 {
		return excluded, nil
	}

	keptProviderUpgrades := []Upgrade{}

	for i := range allUp.Up {
		up := &allUp.Up[i]
		upgradeID := len(allUp.Up) - i

		// exclude packages and repositories mentioned by the user
		drop := otherExclude.Contains(up.Repository) || exclude.Get(upgradeID)
		if !noIncludes {
			// If the user explicitly wants to include a package/repository, exclude everything else
			drop = !include.Get(upgradeID) && !otherInclude.Contains(up.Repository)
		}

		isProvider := i < len(u.ProviderUpgrades)

		switch {
		case drop && !isProvider:
			u.log.Debugln("pruning", up.Name)
			excluded = append(excluded, graph.Prune(up.Name)...)
		case !drop && isProvider:
			keptProviderUpgrades = append(keptProviderUpgrades, *up)
		}
	}

	u.ProviderUpgrades = keptProviderUpgrades

	return excluded, nil
}

func upgradeSelectEvent(allUp UpSlice) *settingslua.UpgradeSelectEvent {
	return &settingslua.UpgradeSelectEvent{
		Upgrades:           upgradeSelectPackages(allUp.Up, true),
		PulledDependencies: upgradeSelectPackages(allUp.PulledDeps, false),
	}
}

func upgradeSelectPackages(upgrades []Upgrade, selectable bool) []settingslua.UpgradeSelectPackage {
	packages := make([]settingslua.UpgradeSelectPackage, 0, len(upgrades))
	for i := range upgrades {
		up := &upgrades[i]
		id := 0
		if selectable {
			id = len(upgrades) - i
		}

		packages = append(packages, settingslua.UpgradeSelectPackage{
			ID:            id,
			Name:          up.Name,
			Base:          up.Base,
			Repository:    up.Repository,
			LocalVersion:  up.LocalVersion,
			RemoteVersion: up.RemoteVersion,
			Reason:        upgradeSelectReason(up.Reason),
			LastModified:  up.LastModified,
			Maintainer:    up.Maintainer,
		})
	}

	return packages
}

func upgradeSelectReason(reason alpm.PkgReason) string {
	switch reason {
	case alpm.PkgReasonExplicit:
		return "explicit"
	case alpm.PkgReasonDepend:
		return "dependency"
	default:
		return "unknown"
	}
}
