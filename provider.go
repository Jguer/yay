package main

import (
	"context"
	"errors"

	alpm "github.com/Jguer/dyalpm"
	"github.com/leonelquinteros/gotext"

	"github.com/Jguer/yay/v13/pkg/db"
	"github.com/Jguer/yay/v13/pkg/runtime"
	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/settings/lua"
	"github.com/Jguer/yay/v13/pkg/settings/parser"
	"github.com/Jguer/yay/v13/pkg/sync/build"
	"github.com/Jguer/yay/v13/pkg/text"
	"github.com/Jguer/yay/v13/pkg/upgrade"
)

// checkProviderNames rejects providers that would shadow a repository in
// repo/pkg targets.
func checkProviderNames(run *runtime.Runtime) error {
	repos := make([]string, 0, len(run.PacmanConf.Repos)+len(run.Cfg.PkgbuildRepos))
	for i := range run.PacmanConf.Repos {
		repos = append(repos, run.PacmanConf.Repos[i].Name)
	}

	for i := range run.Cfg.PkgbuildRepos {
		repos = append(repos, run.Cfg.PkgbuildRepos[i].Name)
	}

	for _, repo := range repos {
		if run.Lua.Provider(repo) != nil {
			return errors.New(gotext.Get("provider '%s' has the same name as a repository", repo))
		}
	}

	return nil
}

// syncInstallWithProviders runs the native install or upgrade, then hands
// provider/pkg targets, or a targetless upgrade, to the Lua providers.
func syncInstallWithProviders(ctx context.Context, run *runtime.Runtime,
	cmdArgs *parser.Arguments, dbExecutor db.Executor,
) error {
	native, external := splitProviderTargets(run.Lua, cmdArgs.Targets)
	skipProviders := run.Cfg.Mode != parser.ModeAny || cmdArgs.ExistsArg("w", "downloadonly")

	if len(external) == 0 {
		if skipProviders || len(cmdArgs.Targets) > 0 || !cmdArgs.ExistsArg("u", "sysupgrade") {
			return syncInstall(ctx, run, cmdArgs, dbExecutor, nil)
		}

		upgrades, outdatedErr := outdatedProviders(ctx, run)
		if err := ctx.Err(); err != nil {
			return err
		}

		return errors.Join(syncInstall(ctx, run, cmdArgs, dbExecutor, upgrades), outdatedErr)
	}

	if skipProviders {
		return errors.New(gotext.Get("provider targets can't be used with --aur, --repo or --downloadonly"))
	}

	for name := range external {
		if !run.Lua.Provider(name).CanInstall() {
			return errors.New(gotext.Get("provider '%s' does not support %s", name, "install"))
		}
	}

	if len(native) > 0 || cmdArgs.ExistsArg("u", "sysupgrade", "y", "refresh") {
		nativeArgs := cmdArgs.Copy()
		nativeArgs.Targets = native

		if err := syncInstall(ctx, run, nativeArgs, dbExecutor, nil); err != nil {
			return err
		}
	}

	for _, provider := range run.Lua.Providers() {
		names := external[provider.Name]
		if len(names) == 0 {
			continue
		}

		if err := provider.Install(ctx, names, settings.NoConfirm); err != nil {
			return err
		}
	}

	return nil
}

// syncInfoWithProviders shows native packages, then provider/pkg targets. A
// failure doesn't hide the other packages.
func syncInfoWithProviders(ctx context.Context, run *runtime.Runtime,
	cmdArgs *parser.Arguments, dbExecutor db.Executor,
) error {
	native, external := splitProviderTargets(run.Lua, cmdArgs.Targets)
	if len(external) == 0 {
		return syncInfo(ctx, run, cmdArgs, native, dbExecutor)
	}

	if run.Cfg.Mode != parser.ModeAny {
		return errors.New(gotext.Get("provider targets can't be used with --aur, --repo or --downloadonly"))
	}

	var errs []error

	// Without targets, syncInfo would list every package.
	if len(native) > 0 {
		errs = append(errs, syncInfo(ctx, run, cmdArgs, native, dbExecutor))
	}

	for _, provider := range run.Lua.Providers() {
		names := external[provider.Name]

		switch {
		case len(names) == 0:
		case !provider.CanInfo():
			errs = append(errs, errors.New(gotext.Get("provider '%s' does not support %s", provider.Name, "info")))
		default:
			errs = append(errs, provider.Info(ctx, names))
		}
	}

	return errors.Join(errs...)
}

// splitProviderTargets separates provider/pkg targets, keyed by provider name.
func splitProviderTargets(engine *lua.Engine, targets []string) (native []string, external map[string][]string) {
	external = make(map[string][]string)

	for _, target := range targets {
		source, name := text.SplitDBFromName(target)
		if provider := engine.Provider(source); provider != nil && name != "" {
			external[source] = append(external[source], name)
		} else {
			native = append(native, target)
		}
	}

	return native, external
}

// outdatedProviders lists pending provider updates. Providers that fail are
// left out, so nothing is updated without having been offered in the menu.
func outdatedProviders(ctx context.Context, run *runtime.Runtime) ([]upgrade.Upgrade, error) {
	var (
		upgrades []upgrade.Upgrade
		errs     []error
	)

	for _, provider := range run.Lua.Providers() {
		if !provider.CanUpdate() {
			continue
		}

		run.Logger.OperationInfoln(gotext.Get("Searching %s for updates...", provider.Name))

		pkgs, err := provider.Outdated(ctx)
		if err != nil {
			run.Logger.Warnln(err)
			errs = append(errs, err)

			continue
		}

		for _, pkg := range pkgs {
			upgrades = append(upgrades, upgrade.Upgrade{
				Name:          pkg.Name,
				Repository:    provider.Name,
				LocalVersion:  pkg.LocalVersion,
				RemoteVersion: pkg.Version,
				Reason:        alpm.PkgReasonExplicit,
			})
		}
	}

	return upgrades, errors.Join(errs...)
}

// updateProviders attempts every provider even if one fails. It does nothing
// when the native upgrade stopped early: that includes the user declining it.
func updateProviders(ctx context.Context, run *runtime.Runtime,
	upgrades []upgrade.Upgrade, nativeErr error,
) error {
	var failedBuilds *build.FailedIgnoredPkgError
	if len(upgrades) == 0 || (nativeErr != nil && !errors.As(nativeErr, &failedBuilds)) {
		return nativeErr
	}

	names := make(map[string][]string)
	for i := range upgrades {
		names[upgrades[i].Repository] = append(names[upgrades[i].Repository], upgrades[i].Name)
	}

	errs := []error{nativeErr}

	for _, provider := range run.Lua.Providers() {
		if len(names[provider.Name]) == 0 {
			continue
		}

		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}

		run.Logger.OperationInfoln(gotext.Get("Updating %s packages...", provider.Name))
		errs = append(errs, provider.Update(ctx, names[provider.Name], settings.NoConfirm))
	}

	return errors.Join(errs...)
}
