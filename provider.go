package main

import (
	"context"
	"errors"

	"github.com/leonelquinteros/gotext"

	"github.com/Jguer/yay/v13/pkg/db"
	"github.com/Jguer/yay/v13/pkg/runtime"
	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/settings/lua"
	"github.com/Jguer/yay/v13/pkg/settings/parser"
	"github.com/Jguer/yay/v13/pkg/sync/build"
	"github.com/Jguer/yay/v13/pkg/text"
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
		err := syncInstall(ctx, run, cmdArgs, dbExecutor)
		if skipProviders || len(cmdArgs.Targets) > 0 || !cmdArgs.ExistsArg("u", "sysupgrade") {
			return err
		}

		return updateProviders(ctx, run, err)
	}

	if skipProviders {
		return errors.New(gotext.Get("provider targets can't be used with --aur, --repo or --downloadonly"))
	}

	if len(native) > 0 || cmdArgs.ExistsArg("u", "sysupgrade", "y", "refresh") {
		nativeArgs := cmdArgs.Copy()
		nativeArgs.Targets = native

		if err := syncInstall(ctx, run, nativeArgs, dbExecutor); err != nil {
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

// splitProviderTargets separates provider/pkg targets, keyed by provider name.
func splitProviderTargets(engine *lua.Engine, targets []string) (native []string, external map[string][]string) {
	external = make(map[string][]string)

	for _, target := range targets {
		source, name := text.SplitDBFromName(target)
		if provider := engine.Provider(source); provider != nil && provider.CanInstall() && name != "" {
			external[source] = append(external[source], name)
		} else {
			native = append(native, target)
		}
	}

	return native, external
}

// updateProviders attempts every provider even if one fails. It does nothing
// when the native upgrade stopped early: that includes the user declining it.
func updateProviders(ctx context.Context, run *runtime.Runtime, nativeErr error) error {
	var failedBuilds *build.FailedIgnoredPkgError
	if nativeErr != nil && !errors.As(nativeErr, &failedBuilds) {
		return nativeErr
	}

	errs := []error{nativeErr}

	for _, provider := range run.Lua.Providers() {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}

		if !provider.CanUpdate() {
			continue
		}

		run.Logger.OperationInfoln(gotext.Get("Updating %s packages...", text.Cyan(provider.Name)))
		errs = append(errs, provider.Update(ctx, settings.NoConfirm))
	}

	return errors.Join(errs...)
}
