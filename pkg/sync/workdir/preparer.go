package workdir

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Jguer/yay/v13/pkg/db"
	"github.com/Jguer/yay/v13/pkg/dep"
	"github.com/Jguer/yay/v13/pkg/download"
	"github.com/Jguer/yay/v13/pkg/menus"
	"github.com/Jguer/yay/v13/pkg/runtime"
	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/settings/exe"
	"github.com/Jguer/yay/v13/pkg/settings/parser"
	"github.com/Jguer/yay/v13/pkg/sync/build"
	"github.com/Jguer/yay/v13/pkg/text"

	gosrc "github.com/Morganamilo/go-srcinfo"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/leonelquinteros/gotext"
)

type HookType string

const (
	// PreDownloadSourcesHook is called before sourcing a package
	PreDownloadSourcesHook HookType = "pre-download-sources"
)

type HookFn func(ctx context.Context, run *runtime.Runtime, w io.Writer,
	pkgbuildDirsByBase map[string]string, installed mapset.Set[string],
) error

type Hook struct {
	Name   string
	Hookfn HookFn
	Type   HookType
	// SkipRepoManaged keeps hooks that reset or clean git state away from
	// PKGBUILD repo checkouts, which hold the user's own work.
	SkipRepoManaged bool
}

type Preparer struct {
	dbExecutor      db.Executor
	cmdBuilder      exe.ICmdBuilder
	cfg             *settings.Configuration
	hooks           []Hook
	downloadSources bool
	log             *text.Logger

	makeDeps []string
}

func NewPreparerWithoutHooks(dbExecutor db.Executor, cmdBuilder exe.ICmdBuilder,
	cfg *settings.Configuration, logger *text.Logger, downloadSources bool,
) *Preparer {
	return &Preparer{
		dbExecutor:      dbExecutor,
		cmdBuilder:      cmdBuilder,
		cfg:             cfg,
		hooks:           []Hook{},
		downloadSources: downloadSources,
		log:             logger,
	}
}

func NewPreparer(dbExecutor db.Executor, cmdBuilder exe.ICmdBuilder,
	cfg *settings.Configuration, logger *text.Logger,
) *Preparer {
	preper := NewPreparerWithoutHooks(dbExecutor, cmdBuilder, cfg, logger, true)

	if cfg.CleanMenu {
		preper.hooks = append(preper.hooks, Hook{
			Name:            "clean",
			Hookfn:          menus.CleanFn,
			Type:            PreDownloadSourcesHook,
			SkipRepoManaged: true,
		})
	}

	if cfg.DiffMenu {
		preper.hooks = append(preper.hooks, Hook{
			Name:            "diff",
			Hookfn:          menus.DiffFn,
			Type:            PreDownloadSourcesHook,
			SkipRepoManaged: true,
		})
	}

	if cfg.EditMenu {
		preper.hooks = append(preper.hooks, Hook{
			Name:   "edit",
			Hookfn: menus.EditFn,
			Type:   PreDownloadSourcesHook,
		})
	}

	return preper
}

func (preper *Preparer) ShouldCleanAURDirs(run *runtime.Runtime, pkgBuildDirs map[string]string,
	targets []map[string]*dep.InstallInfo,
) build.PostInstallHookFunc {
	if !preper.cfg.CleanAfter {
		return nil
	}

	cleanDirs := dropRepoManagedDirs(pkgBuildDirs, targets)
	if len(cleanDirs) == 0 {
		return nil
	}

	preper.log.Debugln("added post install hook to clean up AUR dirs", cleanDirs)

	return func(ctx context.Context) error {
		cleanAfter(ctx, run, run.CmdBuilder, cleanDirs)
		return nil
	}
}

func (preper *Preparer) ShouldCleanMakeDeps(run *runtime.Runtime, cmdArgs *parser.Arguments) build.PostInstallHookFunc {
	if len(preper.makeDeps) == 0 || cmdArgs.ExistsArg("w", "downloadonly") {
		return nil
	}

	switch preper.cfg.RemoveMake {
	case "yes":
		break
	case "no":
		return nil
	default:
		isYesDefault := preper.cfg.RemoveMake == "askyes"
		if !preper.log.ContinueTask(gotext.Get("Remove make dependencies after install?"),
			isYesDefault, settings.NoConfirm) {
			return nil
		}
	}

	preper.log.Debugln("added post install hook to clean up AUR makedeps", preper.makeDeps)

	return func(ctx context.Context) error {
		return removeMake(ctx, preper.cfg, run.CmdBuilder, preper.makeDeps, cmdArgs)
	}
}

func (preper *Preparer) Run(ctx context.Context, run *runtime.Runtime,
	targets []map[string]*dep.InstallInfo,
) (pkgbuildDirsByBase map[string]string, err error) {
	preper.Present(targets)

	pkgBuildDirs, err := preper.PrepareWorkspace(ctx, run, targets)
	if err != nil {
		return nil, err
	}

	return pkgBuildDirs, nil
}

func (preper *Preparer) Present(targets []map[string]*dep.InstallInfo) {
	pkgsBySourceAndReason := map[string]map[string][]string{}

	for _, layer := range targets {
		for pkgName, info := range layer {
			source := dep.SourceNames[info.Source]
			reason := dep.ReasonNames[info.Reason]

			var pkgStr string
			if info.Version != "" {
				pkgStr = text.Cyan(fmt.Sprintf("%s-%s", pkgName, info.Version))
			} else {
				pkgStr = text.Cyan(pkgName)
			}

			if _, ok := pkgsBySourceAndReason[source]; !ok {
				pkgsBySourceAndReason[source] = map[string][]string{}
			}

			pkgsBySourceAndReason[source][reason] = append(pkgsBySourceAndReason[source][reason], pkgStr)

			if info.Reason == dep.MakeDep {
				preper.makeDeps = append(preper.makeDeps, pkgName)
			}
		}
	}

	for source, pkgsByReason := range pkgsBySourceAndReason {
		for reason, pkgs := range pkgsByReason {
			preper.log.Printf(text.Bold("%s %s (%d):")+" %s\n",
				source,
				reason,
				len(pkgs),
				strings.Join(pkgs, ", "))
		}
	}
}

func (preper *Preparer) PrepareWorkspace(ctx context.Context,
	run *runtime.Runtime, targets []map[string]*dep.InstallInfo,
) (map[string]string, error) {
	aurBasesToClone := mapset.NewThreadUnsafeSet[string]()
	pkgBuildDirsByBase := make(map[string]string, len(targets))

	for _, layer := range targets {
		for _, info := range layer {
			switch info.Source {
			case dep.AUR:
				pkgBase := info.AURBase
				pkgBuildDir := filepath.Join(preper.cfg.BuildDir, pkgBase)
				if preper.needToCloneAURBase(info, pkgBuildDir) {
					aurBasesToClone.Add(pkgBase)
				}
				pkgBuildDirsByBase[pkgBase] = pkgBuildDir
			case dep.SrcInfo, dep.PkgbuildRepo:
				pkgBuildDirsByBase[info.AURBase] = info.SrcinfoPath
			}
		}
	}

	if _, errA := download.AURPKGBUILDRepos(ctx,
		preper.cmdBuilder, preper.log.Child("download"), aurBasesToClone.ToSlice(),
		preper.cfg.AURURL, preper.cfg.BuildDir, false); errA != nil {
		return nil, errA
	}

	if !preper.downloadSources {
		return pkgBuildDirsByBase, nil
	}

	if err := mergePkgbuilds(ctx, preper.cmdBuilder,
		dropRepoManagedDirs(pkgBuildDirsByBase, targets)); err != nil {
		return nil, err
	}

	remoteNames := preper.dbExecutor.InstalledRemotePackageNames()
	remoteNamesCache := mapset.NewThreadUnsafeSet(remoteNames...)
	if err := preper.runPreDownloadSourcesHooks(ctx, run, os.Stdout,
		pkgBuildDirsByBase, remoteNamesCache, targets); err != nil {
		return nil, err
	}

	if errP := downloadPKGBUILDSourceFanout(ctx, preper.cmdBuilder,
		pkgBuildDirsByBase, false, preper.cfg.MaxConcurrentDownloads); errP != nil {
		preper.log.Errorln(errP)
	}

	if err := runAURPostDownloadLuaHooks(run, pkgBuildDirsByBase, remoteNamesCache, targets); err != nil {
		return nil, err
	}

	if preper.cfg.ParallelBuilds > 1 && len(pkgBuildDirsByBase) > 1 {
		if err := preper.verifyLocalBases(ctx, targets, pkgBuildDirsByBase); err != nil {
			return nil, err
		}
	}
	return pkgBuildDirsByBase, nil
}

// Check the final PKGBUILDs after merges, edits and hooks. With a shared
// BUILDDIR, makepkg derives its workspace from pkgbase, not the checkout path.
func (preper *Preparer) verifyLocalBases(ctx context.Context, targets []map[string]*dep.InstallInfo, dirs map[string]string) error {
	checked := make(map[string]bool)
	for _, layer := range targets {
		for _, info := range layer {
			if info.Source != dep.SrcInfo && info.Source != dep.PkgbuildRepo {
				continue
			}
			base := info.AURBase
			if checked[base] {
				continue
			}
			dir := dirs[base]
			out, stderr, err := preper.cmdBuilder.Capture(preper.cmdBuilder.BuildMakepkgCmd(ctx, dir, "--printsrcinfo"))
			if err != nil {
				return fmt.Errorf("%s: %w: %s", dir, err, stderr)
			}
			current, err := gosrc.Parse(out)
			if err != nil {
				return fmt.Errorf("%s: %w", dir, err)
			}
			if current.Pkgbase != base {
				return fmt.Errorf("%s: %s", dir,
					gotext.Get("expected pkgbase %s, found %s. Regenerate .SRCINFO before building in parallel", base, current.Pkgbase))
			}
			checked[base] = true
		}
	}
	return nil
}

func (preper *Preparer) needToCloneAURBase(installInfo *dep.InstallInfo, pkgbuildDir string) bool {
	if preper.cfg.ReDownload == "all" {
		return true
	}

	srcinfoFile := filepath.Join(pkgbuildDir, ".SRCINFO")
	if pkgbuild, err := gosrc.ParseFile(srcinfoFile); err == nil {
		if db.VerCmp(pkgbuild.Version(), installInfo.Version) >= 0 {
			preper.log.OperationInfoln(
				gotext.Get("PKGBUILD up to date, skipping download: %s",
					text.Cyan(installInfo.AURBase)))
			return false
		}
	}

	return true
}
