package sync

import (
	"context"
	"errors"
	"sync"

	"github.com/Jguer/yay/v13/pkg/completion"
	"github.com/Jguer/yay/v13/pkg/db"
	"github.com/Jguer/yay/v13/pkg/dep"
	"github.com/Jguer/yay/v13/pkg/runtime"
	"github.com/Jguer/yay/v13/pkg/settings"
	settingslua "github.com/Jguer/yay/v13/pkg/settings/lua"
	"github.com/Jguer/yay/v13/pkg/settings/parser"
	"github.com/Jguer/yay/v13/pkg/sync/build"
	"github.com/Jguer/yay/v13/pkg/sync/srcinfo"
	"github.com/Jguer/yay/v13/pkg/sync/workdir"
	"github.com/Jguer/yay/v13/pkg/text"

	"github.com/leonelquinteros/gotext"
)

type OperationService struct {
	ctx        context.Context
	cfg        *settings.Configuration
	dbExecutor db.Executor
	logger     *text.Logger
}

func NewOperationService(ctx context.Context,
	dbExecutor db.Executor,
	run *runtime.Runtime,
) *OperationService {
	return &OperationService{
		ctx:        ctx,
		cfg:        run.Cfg,
		dbExecutor: dbExecutor,
		logger:     run.Logger.Child("operation"),
	}
}

func (o *OperationService) Run(ctx context.Context, run *runtime.Runtime,
	cmdArgs *parser.Arguments,
	targets []map[string]*dep.InstallInfo, excluded []string,
) error {
	var completionWg sync.WaitGroup
	defer completionWg.Wait()

	if len(targets) == 0 {
		o.logger.Println("", gotext.Get("there is nothing to do"))
		return nil
	}
	preparer := workdir.NewPreparer(o.dbExecutor, run.CmdBuilder, o.cfg, o.logger.Child("workdir"))
	installer := build.NewInstaller(o.dbExecutor, run.CmdBuilder,
		run.VCSStore, o.cfg.Mode, o.cfg.ReBuild,
		cmdArgs.ExistsArg("w", "downloadonly"), run.Logger.Child("installer"))

	shouldInstall := !cmdArgs.ExistsArg("w", "downloadonly")
	if cmdArgs.Op == "B" && !cmdArgs.ExistsArg("i", "install") {
		shouldInstall = false
	}
	installer.SetInstallBuiltPackages(shouldInstall)

	pkgBuildDirs, errInstall := preparer.Run(ctx, run, targets)
	if errInstall != nil {
		return errInstall
	}

	if cleanFunc := preparer.ShouldCleanMakeDeps(run, cmdArgs); cleanFunc != nil {
		installer.AddPostInstallHook(cleanFunc)
	}

	if cleanAURDirsFunc := preparer.ShouldCleanAURDirs(run, pkgBuildDirs, targets); cleanAURDirsFunc != nil {
		installer.AddPostInstallHook(cleanAURDirsFunc)
	}

	if completion.NeedsUpdate(o.cfg.CompletionPath, o.cfg.CompletionInterval, false) {
		completionWg.Go(func() {
			errComp := completion.UpdateCache(ctx, run.HTTPClient, o.dbExecutor,
				o.cfg.AURURL, o.cfg.CompletionPath, o.logger)
			if errComp != nil {
				o.logger.Warnln(errComp)
			}
		})
	}

	srcInfo, errInstall := srcinfo.NewService(o.dbExecutor, o.cfg,
		o.logger.Child("srcinfo"), run.CmdBuilder, run.VCSStore, pkgBuildDirs)
	if errInstall != nil {
		return errInstall
	}

	incompatible, errInstall := srcInfo.IncompatiblePkgs(ctx)
	if errInstall != nil {
		return errInstall
	}

	if errIncompatible := confirmIncompatible(o.logger, incompatible); errIncompatible != nil {
		return errIncompatible
	}

	if errTakeover := confirmRepoTakeovers(o.logger, srcInfo.RepoTakeovers(targets)); errTakeover != nil {
		return errTakeover
	}

	if errPGP := srcInfo.CheckPGPKeys(ctx); errPGP != nil {
		return errPGP
	}

	if errInstall := installer.Install(ctx, cmdArgs, targets, pkgBuildDirs,
		excluded, o.manualConfirmRequired(cmdArgs)); errInstall != nil {
		return errInstall
	}

	var errs []error

	failedAndIgnored, err := installer.CompileFailedAndIgnored()
	if err != nil {
		errs = append(errs, err)
	}

	if !cmdArgs.ExistsArg("w", "downloadonly") {
		if err := srcInfo.UpdateVCSStore(ctx, targets, failedAndIgnored); err != nil {
			o.logger.Warnln(err)
		}
	}

	if err := installer.RunPostInstallHooks(ctx); err != nil {
		errs = append(errs, err)
	}

	if !cmdArgs.ExistsArg("w", "downloadonly") && run.Lua != nil &&
		run.Lua.HasAutocmd(settingslua.EventPostInstall) {
		if err := run.Lua.RunPostInstall(postInstallEvent(targets)); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func (o *OperationService) manualConfirmRequired(cmdArgs *parser.Arguments) bool {
	return (!cmdArgs.ExistsArg("u", "sysupgrade") && cmdArgs.Op != "Y") || o.cfg.DoubleConfirm
}

func confirmIncompatible(logger *text.Logger, incompatible []string) error {
	return confirmList(logger, incompatible,
		gotext.Get("The following packages are not compatible with your architecture:"),
		gotext.Get("Try to build them anyway?"), true)
}

// confirmRepoTakeovers asks before a PKGBUILD-built package replaces one installed from a
// signed repository. Defaults to no, so --noconfirm aborts instead of silently swapping it.
func confirmRepoTakeovers(logger *text.Logger, takeovers []string) error {
	return confirmList(logger, takeovers,
		gotext.Get("The following packages will replace packages that came from a repository but are no longer in it:"),
		gotext.Get("Proceed with these replacements?"), false)
}

// confirmList warns about items and asks whether to continue; preset is the --noconfirm answer.
func confirmList(logger *text.Logger, items []string, header, question string, preset bool) error {
	if len(items) == 0 {
		return nil
	}

	logger.Warnln(header)

	for _, item := range items {
		logger.Print("  " + text.Cyan(item))
	}

	logger.Println()

	if !logger.ContinueTask(question, preset, settings.NoConfirm) {
		return &settings.ErrUserAbort{}
	}

	return nil
}
