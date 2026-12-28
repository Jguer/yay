package dep

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	aurc "github.com/Jguer/aur"
	alpm "github.com/Jguer/dyalpm"
	gosrc "github.com/Morganamilo/go-srcinfo"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/leonelquinteros/gotext"

	"github.com/Jguer/yay/v13/pkg/db"
	"github.com/Jguer/yay/v13/pkg/dep/topo"
	"github.com/Jguer/yay/v13/pkg/intrange"
	"github.com/Jguer/yay/v13/pkg/pkgbuildrepo"
	aur "github.com/Jguer/yay/v13/pkg/query"
	"github.com/Jguer/yay/v13/pkg/settings/parser"
	"github.com/Jguer/yay/v13/pkg/text"
)

type InstallInfo struct {
	LastModified int64
	Version      string
	LocalVersion string
	AURBase      string
	SyncDBName   string
	RepoName     string
	SrcinfoPath  string
	Maintainer   string
	Source       Source
	Reason       Reason
	IsGroup      bool
	Upgrade      bool
	Devel        bool
}

func (i *InstallInfo) String() string {
	return fmt.Sprintf("InstallInfo{Source: %v, Reason: %v}", i.Source, i.Reason)
}

type (
	Reason int
	Source int
)

func (r Reason) String() string {
	return ReasonNames[r]
}

func (s Source) String() string {
	return SourceNames[s]
}

func (s Source) IsBuiltFromSource() bool {
	return s == AUR || s == SrcInfo || s == PkgbuildRepo
}

const (
	Explicit Reason = iota // 0
	Dep                    // 1
	MakeDep                // 2
	CheckDep               // 3
)

var ReasonNames = map[Reason]string{
	Explicit: gotext.Get("Explicit"),
	Dep:      gotext.Get("Dependency"),
	MakeDep:  gotext.Get("Make Dependency"),
	CheckDep: gotext.Get("Check Dependency"),
}

const (
	AUR Source = iota
	Sync
	Local
	SrcInfo
	PkgbuildRepo
	Missing
)

var SourceNames = map[Source]string{
	AUR:          gotext.Get("AUR"),
	Sync:         gotext.Get("Sync"),
	Local:        gotext.Get("Local"),
	SrcInfo:      gotext.Get("SRCINFO"),
	PkgbuildRepo: gotext.Get("PKGBUILD Repo"),
	Missing:      gotext.Get("Missing"),
}

var bgColorMap = map[Source]string{
	AUR:          "lightblue",
	Sync:         "lemonchiffon",
	Local:        "darkolivegreen1",
	PkgbuildRepo: "lightcyan",
	Missing:      "tomato",
}

var colorMap = map[Reason]string{
	Explicit: "black",
	Dep:      "deeppink",
	MakeDep:  "navyblue",
	CheckDep: "forestgreen",
}

type Grapher struct {
	logger        *text.Logger
	providerCache map[string][]aur.Pkg

	dbExecutor      db.Executor
	aurClient       aurc.QueryClient
	pkgbuildRepos   *pkgbuildrepo.Index
	repoPkgCache    map[*pkgbuildrepo.Entry][]*aurc.Pkg
	fullGraph       bool // If true, the graph will include all dependencies including already installed ones or repo
	noConfirm       bool // If true, the graph will not prompt for confirmation
	noDeps          bool // If true, the graph will not include dependencies
	noCheckDeps     bool // If true, the graph will not include check dependencies
	needed          bool // If true, the graph will only include packages that are not installed
	rebuildTreePkgs map[string]db.IPackage
	targetMode      parser.TargetMode
}

func (g *Grapher) SetPkgbuildRepos(index *pkgbuildrepo.Index) {
	g.pkgbuildRepos = index
}

// PkgbuildRepos may return nil; Index lookups are nil-safe.
func (g *Grapher) PkgbuildRepos() *pkgbuildrepo.Index {
	return g.pkgbuildRepos
}

func NewGrapher(dbExecutor db.Executor, aurCache aurc.QueryClient,
	fullGraph, noConfirm, noDeps, noCheckDeps, needed bool,
	logger *text.Logger,
) *Grapher {
	return &Grapher{
		dbExecutor:    dbExecutor,
		aurClient:     aurCache,
		fullGraph:     fullGraph,
		noConfirm:     noConfirm,
		noDeps:        noDeps,
		noCheckDeps:   noCheckDeps,
		needed:        needed,
		providerCache: make(map[string][]aurc.Pkg, 5),
		repoPkgCache:  make(map[*pkgbuildrepo.Entry][]*aurc.Pkg),
		logger:        logger,
	}
}

func NewGraph() *topo.Graph[string, *InstallInfo] {
	return topo.New[string, *InstallInfo]()
}

func (g *Grapher) SetRebuildMode(ctx context.Context, mode parser.RebuildMode) error {
	g.rebuildTreePkgs = nil
	if mode != parser.RebuildModeTree {
		return nil
	}

	installed := g.dbExecutor.InstalledRemotePackages()
	if len(installed) == 0 {
		return nil
	}

	pkgs, err := g.aurClient.Get(ctx, &aurc.Query{
		By: aurc.Name, Needles: slices.Sorted(maps.Keys(installed)),
	})
	if err != nil {
		return err
	}

	g.rebuildTreePkgs = make(map[string]db.IPackage, len(pkgs))
	for i := range pkgs {
		pkg := &pkgs[i]
		if local := installed[pkg.Name]; local != nil {
			g.rebuildTreePkgs[pkg.Name] = local
			g.providerCache[pkg.Name] = []aur.Pkg{*pkg}
		}
	}

	return nil
}

func (g *Grapher) installedAURDep(depString string) string {
	depName, depMod, _ := splitDep(depString)
	if pkg := g.rebuildTreePkgs[depName]; pkg != nil && pkgSatisfies(depName, pkg.Version(), depString) {
		return depName
	}
	for name, pkg := range g.rebuildTreePkgs {
		for _, provide := range pkg.Provides() {
			if depMod != "" && provide.Mod == alpm.DepModAny {
				continue
			}
			if provideSatisfies(provide.String(), depString, pkg.Version()) {
				return name
			}
		}
	}

	return ""
}
func (g *Grapher) SetTargetMode(mode parser.TargetMode) {
	g.targetMode = mode
}

func (g *Grapher) GraphFromTargets(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo], targets []string,
) (*topo.Graph[string, *InstallInfo], error) {
	if graph == nil {
		graph = NewGraph()
	}

	targets = aur.RemoveInvalidTargets(g.logger, targets, g.targetMode)
	aurTargets := make([]string, 0, len(targets))

	for _, targetString := range targets {
		target := ToTarget(targetString)

		switch target.DB {
		case "": // unspecified db
			if g.targetMode == parser.ModeAUR {
				handled, err := g.graphPkgbuildRepoTarget(ctx, graph, target)
				if err != nil {
					return nil, err
				}

				if !handled {
					aurTargets = append(aurTargets, target.Name)
				}

				continue
			}

			if pkg := g.dbExecutor.SyncSatisfier(target.Name); pkg != nil {
				g.GraphSyncPkg(ctx, graph, pkg, nil)

				continue
			}

			groupPackages := g.dbExecutor.PackagesFromGroup(target.Name)
			if len(groupPackages) > 0 {
				dbName := groupPackages[0].DB().Name()
				g.GraphSyncGroup(ctx, graph, target.Name, dbName)

				continue
			}

			if g.targetMode == parser.ModeRepo {
				g.logger.Errorln(gotext.Get("No package found for"), " ", target)
				return graph, &aur.ErrTargetNotFound{}
			}

			handled, err := g.graphPkgbuildRepoTarget(ctx, graph, target)
			if err != nil {
				return nil, err
			}

			if handled {
				continue
			}

			fallthrough
		case "aur":
			aurTargets = append(aurTargets, target.Name)
		default:
			handled, err := g.graphPkgbuildRepoTarget(ctx, graph, target)
			if err != nil {
				return nil, err
			}

			if handled {
				continue
			}

			pkg, err := g.dbExecutor.SatisfierFromDB(target.Name, target.DB)
			if err != nil {
				return nil, err
			}
			if pkg != nil {
				g.GraphSyncPkg(ctx, graph, pkg, nil)
				continue
			}

			groupPackages, err := g.dbExecutor.PackagesFromGroupAndDB(target.Name, target.DB)
			if err != nil {
				return nil, err
			}
			if len(groupPackages) > 0 {
				g.GraphSyncGroup(ctx, graph, target.Name, target.DB)

				continue
			}

			g.logger.Errorln(gotext.Get("No package found for"), " ", target)
		}
	}

	var errA error
	graph, errA = g.GraphFromAUR(ctx, graph, aurTargets)
	if errA != nil {
		return nil, errA
	}

	return graph, nil
}

func (g *Grapher) pickSrcInfoPkgs(pkgs []*aurc.Pkg) ([]*aurc.Pkg, error) {
	final := make([]*aurc.Pkg, 0, len(pkgs))
	for i := range pkgs {
		g.logger.Println(text.Magenta(strconv.Itoa(i+1)+" ") + text.Bold(pkgs[i].Name) +
			" " + text.Cyan(pkgs[i].Version))
		g.logger.Println("    " + pkgs[i].Description)
	}
	g.logger.Infoln(gotext.Get("Packages to exclude") + " (eg: \"1 2 3\", \"1-3\", \"^4\"):")

	numberBuf, err := g.logger.GetInput("", g.noConfirm)
	if err != nil {
		return nil, err
	}

	include, exclude, _, otherExclude := intrange.ParseNumberMenu(numberBuf)
	isInclude := len(exclude) == 0 && otherExclude.Cardinality() == 0

	for i := 1; i <= len(pkgs); i++ {
		target := i - 1

		if isInclude && !include.Get(i) {
			final = append(final, pkgs[target])
		}

		if !isInclude && (exclude.Get(i)) {
			final = append(final, pkgs[target])
		}
	}

	return final, nil
}

func (g *Grapher) addAurPkgProvides(pkg *aurc.Pkg, graph *topo.Graph[string, *InstallInfo]) {
	for i := range pkg.Provides {
		depName, mod, version := splitDep(pkg.Provides[i])
		g.logger.Debugln(pkg.String() + " provides: " + depName)
		graph.AddProvides(depName, &alpm.Depend{
			Name:    depName,
			Version: version,
			Mod:     aurDepModToAlpmDep(mod),
		}, pkg.Name)
	}
}

func (g *Grapher) GraphFromSrcInfos(ctx context.Context, graph *topo.Graph[string, *InstallInfo],
	srcInfos map[string]*gosrc.Srcinfo,
) (*topo.Graph[string, *InstallInfo], error) {
	if graph == nil {
		graph = NewGraph()
	}

	aurPkgsAdded := []*aurc.Pkg{}
	for pkgBuildDir, pkgbuild := range srcInfos {
		aurPkgs, err := PackagesFromSrcinfo(g.dbExecutor, pkgbuild)
		if err != nil {
			return nil, err
		}

		if len(aurPkgs) > 1 {
			var errPick error
			aurPkgs, errPick = g.pickSrcInfoPkgs(aurPkgs)
			if errPick != nil {
				return nil, errPick
			}
		}

		for _, pkg := range aurPkgs {
			reason := Explicit
			if pkg := g.dbExecutor.LocalPackage(pkg.Name); pkg != nil {
				reason = Reason(pkg.Reason())
			}

			graph.AddNode(pkg.Name)

			g.addAurPkgProvides(pkg, graph)

			g.ValidateAndSetNodeInfo(graph, pkg.Name, &topo.NodeInfo[*InstallInfo]{
				Color:      colorMap[reason],
				Background: bgColorMap[AUR],
				Value: &InstallInfo{
					Source:      SrcInfo,
					Reason:      reason,
					SrcinfoPath: pkgBuildDir,
					AURBase:     pkg.PackageBase,
					Version:     pkg.Version,
				},
			})
		}

		aurPkgsAdded = append(aurPkgsAdded, aurPkgs...)
	}

	g.AddDepsForPkgs(ctx, aurPkgsAdded, graph)

	return graph, nil
}

func (g *Grapher) repoEntryPkgs(entry *pkgbuildrepo.Entry) ([]*aurc.Pkg, error) {
	if pkgs, ok := g.repoPkgCache[entry]; ok {
		return pkgs, nil
	}

	pkgs, err := PackagesFromSrcinfo(g.dbExecutor, entry.Srcinfo)
	if err != nil {
		return nil, err
	}

	g.repoPkgCache[entry] = pkgs

	return pkgs, nil
}

func repoInstallInfo(entry *pkgbuildrepo.Entry, pkg *aurc.Pkg, reason Reason) *InstallInfo {
	return &InstallInfo{
		Source:      PkgbuildRepo,
		Reason:      reason,
		SrcinfoPath: entry.Dir,
		AURBase:     pkg.PackageBase,
		RepoName:    entry.RepoName,
		Version:     pkg.Version,
	}
}

func (g *Grapher) graphPkgbuildRepoPkg(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo], pkg *aurc.Pkg, info *InstallInfo,
) {
	g.GraphAURTarget(ctx, graph, pkg, info)
	g.addDepNodes(ctx, pkg, graph)
}

// graphPkgbuildRepoTarget reports false when no repo satisfies target, so the
// caller can fall back to the AUR or a sync DB.
func (g *Grapher) graphPkgbuildRepoTarget(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo], target Target,
) (bool, error) {
	entry, ok := g.pkgbuildRepos.Get(target.Name)
	if !ok || (target.DB != "" && target.DB != entry.RepoName) {
		return false, nil
	}

	return g.graphPkgbuildRepoEntry(ctx, graph, entry, target.DepString())
}

// graphPkgbuildRepoEntry reports false when nothing in entry satisfies target,
// letting the caller fall back to the AUR.
func (g *Grapher) graphPkgbuildRepoEntry(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo], entry *pkgbuildrepo.Entry,
	target string,
) (handled bool, err error) {
	aurPkgs, err := g.repoEntryPkgs(entry)
	if err != nil {
		return false, err
	}

	selected := SelectPackagesForTarget(target, entry.Pkgbase, aurPkgs)
	if len(selected) == 0 {
		return false, nil
	}

	for _, pkg := range selected {
		local := g.dbExecutor.LocalPackage(pkg.Name)
		if g.needed && local != nil && db.VerCmp(local.Version(), pkg.Version) >= 0 {
			g.logger.Warnln(gotext.Get("%s is up to date -- skipping", text.Cyan(pkg.Name+"-"+pkg.Version)))

			continue
		}

		reason := Explicit
		if local != nil {
			reason = Reason(local.Reason())
		}

		g.graphPkgbuildRepoPkg(ctx, graph, pkg, repoInstallInfo(entry, pkg, reason))
	}

	return true, nil
}

// graphPkgbuildRepoDep returns the name of the package graphed for dep, or ""
// if no output of entry satisfies it.
func (g *Grapher) graphPkgbuildRepoDep(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo], entry *pkgbuildrepo.Entry, dep string, reason Reason,
) (string, error) {
	aurPkgs, err := g.repoEntryPkgs(entry)
	if err != nil {
		return "", err
	}

	for _, pkg := range aurPkgs {
		if satisfiesAur(dep, pkg) {
			g.graphPkgbuildRepoPkg(ctx, graph, pkg, repoInstallInfo(entry, pkg, g.localReason(pkg.Name, reason)))

			return pkg.Name, nil
		}
	}

	return "", nil
}

func (g *Grapher) GraphPkgbuildRepoUpgrade(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo], entry *pkgbuildrepo.Entry,
	name, localVersion string, reason Reason, devel bool,
) error {
	aurPkgs, err := g.repoEntryPkgs(entry)
	if err != nil {
		return err
	}

	for _, pkg := range aurPkgs {
		if pkg.Name != name {
			continue
		}

		info := repoInstallInfo(entry, pkg, reason)
		info.LocalVersion = localVersion
		info.Upgrade = true
		info.Devel = devel
		if devel {
			info.Version = "latest-commit"
		}

		g.graphPkgbuildRepoPkg(ctx, graph, pkg, info)
	}

	return nil
}

// localReason never demotes an installed explicit package to a dependency.
func (g *Grapher) localReason(name string, reason Reason) Reason {
	if localPkg := g.dbExecutor.LocalPackage(name); localPkg != nil {
		if r := Reason(localPkg.Reason()); r < reason {
			return r
		}
	}

	return reason
}

func (g *Grapher) AddDepsForPkgs(ctx context.Context, pkgs []*aur.Pkg, graph *topo.Graph[string, *InstallInfo]) {
	for _, pkg := range pkgs {
		g.addDepNodes(ctx, pkg, graph)
	}
}

func (g *Grapher) addDepNodes(ctx context.Context, pkg *aur.Pkg, graph *topo.Graph[string, *InstallInfo]) {
	if len(pkg.MakeDepends) > 0 {
		g.addNodes(ctx, graph, pkg.Name, pkg.MakeDepends, MakeDep)
	}

	if !g.noDeps && len(pkg.Depends) > 0 {
		g.addNodes(ctx, graph, pkg.Name, pkg.Depends, Dep)
	}

	if !g.noCheckDeps && !g.noDeps && len(pkg.CheckDepends) > 0 {
		g.addNodes(ctx, graph, pkg.Name, pkg.CheckDepends, CheckDep)
	}
}

func (g *Grapher) GraphSyncPkg(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo],
	pkg alpm.Package, upgradeInfo *db.SyncUpgrade,
) *topo.Graph[string, *InstallInfo] {
	if graph == nil {
		graph = NewGraph()
	}

	graph.AddNode(pkg.Name())
	provides := pkg.Provides()
	for i := range provides {
		p := &provides[i]
		g.logger.Debugln(pkg.Name() + " provides: " + p.String())
		graph.AddProvides(p.Name, p, pkg.Name())
	}

	dbName := pkg.DB().Name()
	info := &InstallInfo{
		Source:     Sync,
		Reason:     Explicit,
		Version:    pkg.Version(),
		SyncDBName: dbName,
	}

	if upgradeInfo == nil {
		if localPkg := g.dbExecutor.LocalPackage(pkg.Name()); localPkg != nil {
			info.Reason = Reason(localPkg.Reason())
		}
	} else {
		info.Upgrade = true
		info.Reason = Reason(upgradeInfo.Reason)
		info.LocalVersion = upgradeInfo.LocalVersion
	}

	g.ValidateAndSetNodeInfo(graph, pkg.Name(), &topo.NodeInfo[*InstallInfo]{
		Color:      colorMap[info.Reason],
		Background: bgColorMap[info.Source],
		Value:      info,
	})

	return graph
}

func (g *Grapher) GraphSyncGroup(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo],
	groupName, dbName string,
) *topo.Graph[string, *InstallInfo] {
	if graph == nil {
		graph = NewGraph()
	}

	graph.AddNode(groupName)

	g.ValidateAndSetNodeInfo(graph, groupName, &topo.NodeInfo[*InstallInfo]{
		Color:      colorMap[Explicit],
		Background: bgColorMap[Sync],
		Value: &InstallInfo{
			Source:     Sync,
			Reason:     Explicit,
			Version:    "",
			SyncDBName: dbName,
			IsGroup:    true,
		},
	})

	return graph
}

func (g *Grapher) GraphAURTarget(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo],
	pkg *aurc.Pkg, instalInfo *InstallInfo,
) *topo.Graph[string, *InstallInfo] {
	if graph == nil {
		graph = NewGraph()
	}

	graph.AddNode(pkg.Name)

	g.addAurPkgProvides(pkg, graph)

	g.ValidateAndSetNodeInfo(graph, pkg.Name, &topo.NodeInfo[*InstallInfo]{
		Color:      colorMap[instalInfo.Reason],
		Background: bgColorMap[instalInfo.Source],
		Value:      instalInfo,
	})

	return graph
}

func (g *Grapher) GraphFromAUR(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo],
	targets []string,
) (*topo.Graph[string, *InstallInfo], error) {
	if graph == nil {
		graph = NewGraph()
	}

	if len(targets) == 0 {
		return graph, nil
	}

	aurPkgs, errCache := g.aurClient.Get(ctx, &aurc.Query{By: aurc.Name, Needles: targets})
	if errCache != nil {
		g.logger.Errorln(errCache)
	}

	for i := range aurPkgs {
		pkg := &aurPkgs[i]
		if _, ok := g.providerCache[pkg.Name]; !ok {
			g.providerCache[pkg.Name] = []aurc.Pkg{*pkg}
		}
	}

	aurPkgsAdded := []*aurc.Pkg{}

	var packagesNotFound int

	for _, target := range targets {
		if cachedProvidePkg, ok := g.providerCache[target]; ok {
			aurPkgs = cachedProvidePkg
		} else {
			var errA error
			aurPkgs, errA = g.aurClient.Get(ctx, &aurc.Query{By: aurc.Provides, Needles: []string{target}, Contains: true})
			if errA != nil {
				g.logger.Errorln(gotext.Get("Failed to find AUR package for"), " ", target, ":", errA)
			}
		}

		if len(aurPkgs) == 0 {
			g.logger.Errorln(gotext.Get("No AUR package found for"), " ", target)
			packagesNotFound++

			continue
		}

		aurPkg := &aurPkgs[0]
		if len(aurPkgs) > 1 {
			chosen := g.provideMenu(target, aurPkgs)
			aurPkg = chosen
			g.providerCache[target] = []aurc.Pkg{*aurPkg}
		}

		reason := Explicit
		if pkg := g.dbExecutor.LocalPackage(aurPkg.Name); pkg != nil {
			reason = Reason(pkg.Reason())

			if g.needed {
				if db.VerCmp(pkg.Version(), aurPkg.Version) >= 0 {
					g.logger.Warnln(gotext.Get("%s is up to date -- skipping", text.Cyan(pkg.Name()+"-"+pkg.Version())))
					continue
				}
			}
		}

		graph = g.GraphAURTarget(ctx, graph, aurPkg, &InstallInfo{
			AURBase:      aurPkg.PackageBase,
			Reason:       reason,
			Source:       AUR,
			Version:      aurPkg.Version,
			LastModified: int64(aurPkg.LastModified),
			Maintainer:   aurPkg.Maintainer,
		})
		aurPkgsAdded = append(aurPkgsAdded, aurPkg)
	}

	g.AddDepsForPkgs(ctx, aurPkgsAdded, graph)

	if packagesNotFound == len(targets) {
		return graph, &aur.ErrTargetNotFound{}
	}

	return graph, nil
}

func (g *Grapher) findDepsFromAUR(ctx context.Context,
	graph *topo.Graph[string, *InstallInfo],
	parentPkgName string,
	deps []string,
) (pkgsToAdd []aurc.Pkg, missing []string) {
	if len(deps) == 0 {
		return nil, nil
	}

	pkgsToAdd = make([]aurc.Pkg, 0, len(deps))

	missingNeedles := make([]string, 0, len(deps))
	uncachedDeps := make([]string, 0, len(deps))
	for _, depString := range deps {
		if _, ok := g.providerCache[depString]; !ok {
			uncachedDeps = append(uncachedDeps, depString)
			depName, _, _ := splitDep(depString)
			missingNeedles = append(missingNeedles, depName)
		}
	}

	if len(missingNeedles) != 0 {
		g.logger.Debugln("deps to find", missingNeedles)
		// provider search is more demanding than a simple search
		// try to find name match if possible and then try to find provides.
		aurPkgs, errCache := g.aurClient.Get(ctx, &aurc.Query{
			By: aurc.Name, Needles: missingNeedles, Contains: false,
		})
		if errCache != nil {
			g.logger.Errorln(errCache)
		}

		for i := range aurPkgs {
			pkg := &aurPkgs[i]
			// Cache by the full depString (including version) for each dep whose name matches.
			// Already cached deps are left alone so a chosen provider is not asked for again.
			for _, depString := range uncachedDeps {
				depName, _, _ := splitDep(depString)
				if depName == pkg.Name {
					g.providerCache[depString] = append(g.providerCache[depString], *pkg)
				}
			}

			for _, val := range pkg.Provides {
				if val == pkg.Name {
					continue
				}
				// Also check provides against versioned deps
				provideName, _, _ := splitDep(val)
				for _, depString := range uncachedDeps {
					depName, _, _ := splitDep(depString)
					if depName == provideName {
						g.providerCache[depString] = append(g.providerCache[depString], *pkg)
					}
				}
			}
		}
	}

	for _, depString := range deps {
		var aurPkgs []aurc.Pkg
		depName, _, _ := splitDep(depString)

		if cachedProvidePkg, ok := g.providerCache[depString]; ok {
			aurPkgs = cachedProvidePkg
		} else {
			var errA error
			aurPkgs, errA = g.aurClient.Get(ctx, &aurc.Query{By: aurc.Provides, Needles: []string{depName}, Contains: true})
			if errA != nil {
				g.logger.Errorln(gotext.Get("Failed to find AUR package for"), depString, ":", errA)
			}
		}

		// remove packages that don't satisfy the dependency
		satisfyingPkgs := make([]aurc.Pkg, 0, len(aurPkgs))
		for i := range aurPkgs {
			if satisfiesAur(depString, &aurPkgs[i]) {
				satisfyingPkgs = append(satisfyingPkgs, aurPkgs[i])
			}
		}
		aurPkgs = satisfyingPkgs

		if len(aurPkgs) == 0 {
			// set of packages that require this dependency
			requiredBySet := mapset.NewThreadUnsafeSet[string]()

			// add current parent
			requiredBySet.Add(parentPkgName)

			// if dependency is already in graph, get all packages that require it
			if graph.Exists(depName) {
				if deps := graph.Dependents(depName); deps != nil {
					for parent := range deps {
						requiredBySet.Add(parent)
					}
				}
			}

			requiredBySlice := requiredBySet.ToSlice()
			requiredByStr := strings.Join(requiredBySlice, ", ")
			g.logger.Errorln(gotext.Get("No AUR package found for"), " ", depString, " (", gotext.Get("required by"), ": ", requiredByStr, ")")

			missing = append(missing, depString)

			continue
		}

		pkg := aurPkgs[0]
		if len(aurPkgs) > 1 {
			chosen := g.provideMenu(depString, aurPkgs)
			pkg = *chosen
		}

		g.providerCache[depString] = []aurc.Pkg{pkg}
		pkgsToAdd = append(pkgsToAdd, pkg)
	}

	return pkgsToAdd, missing
}

func (g *Grapher) ValidateAndSetNodeInfo(graph *topo.Graph[string, *InstallInfo],
	node string, nodeInfo *topo.NodeInfo[*InstallInfo],
) {
	info := graph.GetNodeInfo(node)
	if info != nil && info.Value != nil {
		if info.Value.Reason < nodeInfo.Value.Reason {
			return // refuse to downgrade reason
		}
		if info.Value.Upgrade {
			return // refuse to overwrite an upgrade
		}
	}

	graph.SetNodeInfo(node, nodeInfo)
}

func (g *Grapher) addNodes(
	ctx context.Context,
	graph *topo.Graph[string, *InstallInfo],
	parentPkgName string,
	deps []string,
	depType Reason,
) {
	pending := dedupeDeps(deps)

	// Check if in graph already
	keep := pending[:0]
	for _, depString := range pending {
		depName, _, _ := splitDep(depString)
		handled := false

		if graph.Exists(depName) {
			if err := graph.DependOn(depName, parentPkgName); err != nil {
				g.logger.Warnln(depString, parentPkgName, err)
			}

			handled = true
		}

		if p := graph.GetProviderInfo(depName); p != nil {
			if provideSatisfies(p.String(), depString, p.Version) {
				if err := graph.DependOn(p.Provider, parentPkgName); err != nil {
					g.logger.Warnln(p.Provider, parentPkgName, err)
				}

				handled = true
			}
		}

		if !handled {
			keep = append(keep, depString)
		}
	}
	pending = keep

	// Check installed
	keep = pending[:0]
	for _, depString := range pending {
		depName, _, _ := splitDep(depString)
		if !g.dbExecutor.LocalSatisfierExists(depString) {
			keep = append(keep, depString)
		} else if name := g.installedAURDep(depString); name != "" {
			g.providerCache[depString] = g.providerCache[name]
			keep = append(keep, depString)
		} else if g.fullGraph {
			g.ValidateAndSetNodeInfo(
				graph,
				depName,
				&topo.NodeInfo[*InstallInfo]{Color: colorMap[depType], Background: bgColorMap[Local]})

			if err := graph.DependOn(depName, parentPkgName); err != nil {
				g.logger.Warnln(depName, parentPkgName, err)
			}
		}
	}
	pending = keep

	// Check Sync
	keep = pending[:0]
	for _, depString := range pending {
		if g.installedAURDep(depString) != "" {
			keep = append(keep, depString)
			continue
		}
		alpmPkg := g.dbExecutor.SyncSatisfier(depString)
		if alpmPkg == nil {
			keep = append(keep, depString)

			continue
		}

		if err := graph.DependOn(alpmPkg.Name(), parentPkgName); err != nil {
			g.logger.Warnln("repo dep warn:", depString, parentPkgName, err)
		}

		dbName := alpmPkg.DB().Name()
		g.ValidateAndSetNodeInfo(
			graph,
			alpmPkg.Name(),
			&topo.NodeInfo[*InstallInfo]{
				Color:      colorMap[depType],
				Background: bgColorMap[Sync],
				Value: &InstallInfo{
					Source:     Sync,
					Reason:     depType,
					Version:    alpmPkg.Version(),
					SyncDBName: dbName,
				},
			})

		if newDeps := alpmPkg.Depends(); len(newDeps) != 0 && g.fullGraph {
			newDepsSlice := make([]string, 0, len(newDeps))
			for _, newDep := range newDeps {
				newDepsSlice = append(newDepsSlice, newDep.Name)
			}

			g.addNodes(ctx, graph, alpmPkg.Name(), newDepsSlice, Dep)
		}
	}
	pending = keep

	if g.pkgbuildRepos != nil {
		keep = pending[:0]
		for _, depString := range pending {
			depName, _, _ := splitDep(depString)

			entry, ok := g.pkgbuildRepos.Get(depName)
			if !ok {
				keep = append(keep, depString)

				continue
			}

			pkgName, err := g.graphPkgbuildRepoDep(ctx, graph, entry, depString, depType)
			if err != nil || pkgName == "" {
				if err != nil {
					g.logger.Warnln("pkgbuild repo dep warn:", depString, parentPkgName, err)
				}

				keep = append(keep, depString)

				continue
			}

			if err := graph.DependOn(pkgName, parentPkgName); err != nil {
				g.logger.Warnln("pkgbuild repo dep warn:", depString, parentPkgName, err)
			}
		}
		pending = keep
	}

	// Check AUR
	pkgsToAdd, missing := g.findDepsFromAUR(ctx, graph, parentPkgName, pending)
	for i := range pkgsToAdd {
		aurPkg := &pkgsToAdd[i]
		reason := depType
		localVersion := ""
		if local := g.rebuildTreePkgs[aurPkg.Name]; local != nil {
			reason = min(reason, Reason(local.Reason()))
			localVersion = local.Version()
		}
		if err := graph.DependOn(aurPkg.Name, parentPkgName); err != nil {
			g.logger.Warnln("aur dep warn:", aurPkg.Name, parentPkgName, err)
		}

		graph.SetNodeInfo(
			aurPkg.Name,
			&topo.NodeInfo[*InstallInfo]{
				Color:      colorMap[reason],
				Background: bgColorMap[AUR],
				Value: &InstallInfo{
					Source:       AUR,
					Reason:       reason,
					LocalVersion: localVersion,
					AURBase:      aurPkg.PackageBase,
					Version:      aurPkg.Version,
					LastModified: int64(aurPkg.LastModified),
					Maintainer:   aurPkg.Maintainer,
				},
			})

		g.addAurPkgProvides(aurPkg, graph)
		g.addDepNodes(ctx, aurPkg, graph)
	}

	// Add missing to graph
	for _, depString := range missing {
		depName, mod, ver := splitDep(depString)
		// no dep found. add as missing
		if err := graph.DependOn(depName, parentPkgName); err != nil {
			g.logger.Warnln("missing dep warn:", depString, parentPkgName, err)
		}
		graph.SetNodeInfo(depName, &topo.NodeInfo[*InstallInfo]{
			Color:      colorMap[depType],
			Background: bgColorMap[Missing],
			Value: &InstallInfo{
				Source:  Missing,
				Reason:  depType,
				Version: fmt.Sprintf("%s%s", mod, ver),
			},
		})
	}
}

// dedupeDeps returns the unique entries of deps in first-seen order.
func dedupeDeps(deps []string) []string {
	if len(deps) == 0 {
		return nil
	}

	out := make([]string, 0, len(deps))
	for _, d := range deps {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}

	return out
}

func (g *Grapher) provideMenu(dep string, options []aur.Pkg) *aur.Pkg {
	size := len(options)
	if size == 1 {
		return &options[0]
	}

	var str strings.Builder
	str.WriteString(text.Bold(gotext.Get("There are %[1]d providers available for %[2]s:", size, dep)))
	str.WriteString("\n")

	size = 1
	str.WriteString(g.logger.SprintOperationInfo(gotext.Get("Repository AUR"), "\n    "))

	for i := range options {
		str.WriteString(fmt.Sprintf("%d) %s ", size, options[i].Name))
		size++
	}

	g.logger.OperationInfoln(str.String())

	for {
		g.logger.Println(gotext.Get("\nEnter a number (default=1): "))

		if g.noConfirm {
			g.logger.Println("1")

			return &options[0]
		}

		numberBuf, err := g.logger.GetInput("", false)
		if err != nil {
			g.logger.Errorln(err)

			return &options[0]
		}

		if numberBuf == "" {
			return &options[0]
		}

		num, err := strconv.Atoi(numberBuf)
		if err != nil {
			g.logger.Errorln(gotext.Get("invalid number: %s", numberBuf))

			continue
		}

		if num < 1 || num >= size {
			g.logger.Errorln(gotext.Get("invalid value: %d is not between %d and %d",
				num, 1, size-1))

			continue
		}

		return &options[num-1]
	}
}

// SelectPackagesForTarget returns the outputs of pkgs satisfying target. A bare
// pkgbase target with no matching output selects every output.
func SelectPackagesForTarget(target, pkgbase string, pkgs []*aur.Pkg) []*aur.Pkg {
	selected := make([]*aur.Pkg, 0, len(pkgs))
	for _, pkg := range pkgs {
		if satisfiesAur(target, pkg) {
			selected = append(selected, pkg)
		}
	}

	if len(selected) == 0 && target == pkgbase {
		return slices.Clone(pkgs)
	}

	return selected
}

// PackagesFromSrcinfo converts repository metadata into package metadata used
// by dependency resolution and local package information displays.
func PackagesFromSrcinfo(dbExecutor db.Executor, srcInfo *gosrc.Srcinfo) ([]*aur.Pkg, error) {
	pkgs := make([]*aur.Pkg, 0, 1)

	alpmArch, err := dbExecutor.AlpmArchitectures()
	if err != nil {
		return nil, fmt.Errorf("reading architectures for .SRCINFO: %w", err)
	}

	alpmArch = append(alpmArch, "") // srcinfo assumes no value as ""

	getDesc := func(pkg *gosrc.Package) string { return cmp.Or(pkg.Pkgdesc, srcInfo.Pkgdesc) }

	// srcInfo.Packages holds only the per-package overrides; anything declared
	// once at the pkgbase level lives on srcInfo itself. Fall back to it so a
	// plain (non-split) PKGBUILD does not report these as empty.
	fallback := func(pkg, base []string) []string {
		if len(pkg) > 0 {
			return pkg
		}

		return base
	}

	for i := range srcInfo.Packages {
		pkg := &srcInfo.Packages[i]

		pkgs = append(pkgs, &aur.Pkg{
			ID:            0,
			Name:          pkg.Pkgname,
			PackageBaseID: 0,
			PackageBase:   srcInfo.Pkgbase,
			Version:       srcInfo.Version(),
			Description:   getDesc(pkg),
			URL:           cmp.Or(pkg.URL, srcInfo.URL),
			Depends:       slices.Concat(archStringToString(alpmArch, pkg.Depends), archStringToString(alpmArch, srcInfo.Depends)),
			MakeDepends:   archStringToString(alpmArch, srcInfo.MakeDepends),
			CheckDepends:  archStringToString(alpmArch, srcInfo.CheckDepends),
			Conflicts:     slices.Concat(archStringToString(alpmArch, pkg.Conflicts), archStringToString(alpmArch, srcInfo.Conflicts)),
			Provides:      slices.Concat(archStringToString(alpmArch, pkg.Provides), archStringToString(alpmArch, srcInfo.Provides)),
			Replaces:      slices.Concat(archStringToString(alpmArch, pkg.Replaces), archStringToString(alpmArch, srcInfo.Replaces)),
			OptDepends:    slices.Concat(archStringToString(alpmArch, pkg.OptDepends), archStringToString(alpmArch, srcInfo.OptDepends)),
			Groups:        fallback(pkg.Groups, srcInfo.Groups),
			License:       fallback(pkg.License, srcInfo.License),
			Keywords:      []string{},
		})
	}

	return pkgs, nil
}

func archStringToString(alpmArches []string, archString []gosrc.ArchString) []string {
	pkgs := make([]string, 0, len(archString))

	for _, arch := range archString {
		if db.ArchIsSupported(alpmArches, arch.Arch) {
			pkgs = append(pkgs, arch.Value)
		}
	}

	return pkgs
}

func aurDepModToAlpmDep(mod string) alpm.DepMod {
	switch mod {
	case "=":
		return alpm.DepModEQ
	case ">=":
		return alpm.DepModGE
	case "<=":
		return alpm.DepModLE
	case ">":
		return alpm.DepModGT
	case "<":
		return alpm.DepModLT
	}
	return alpm.DepModAny
}
