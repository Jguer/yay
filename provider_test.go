//go:build !integration

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/Jguer/aur"
	alpm "github.com/Jguer/dyalpm"
	"github.com/Morganamilo/go-pacmanconf"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Jguer/yay/v13/pkg/db"
	"github.com/Jguer/yay/v13/pkg/db/mock"
	mockaur "github.com/Jguer/yay/v13/pkg/dep/mock"
	"github.com/Jguer/yay/v13/pkg/runtime"
	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/settings/exe"
	"github.com/Jguer/yay/v13/pkg/settings/lua"
	"github.com/Jguer/yay/v13/pkg/settings/parser"
	"github.com/Jguer/yay/v13/pkg/sync/build"
	"github.com/Jguer/yay/v13/pkg/text"
	"github.com/Jguer/yay/v13/pkg/upgrade"
	"github.com/Jguer/yay/v13/pkg/vcs"
)

const testProviders = `
	yay.register_provider("brew", {
		info = function(names) yay.run({ "brew", "info", unpack(names) }) end,
		install = function(names) yay.run({ "brew", "install", unpack(names) }) end,
		outdated = function() return {{ name = "a", local_version = "1", version = "2" }, { name = "b" }} end,
		update = function(names) yay.run({ "brew", "upgrade", unpack(names) }) end,
	})
	yay.register_provider("fw", {
		outdated = function() return {{ name = "bios" }} end,
		update = function(names) yay.run({ "fw", "update", unpack(names) }) end,
	})
	yay.register_provider("idle", {
		outdated = function() return {} end,
		update = function() yay.run({ "idle" }) end,
	})
`

// newProviderRuntime returns a runtime and the commands it has shown so far.
// fail names a binary that exits with an error.
func newProviderRuntime(t *testing.T, fail string) (run *runtime.Runtime, shown func() []string) {
	t.Helper()

	runner := &exe.MockRunner{ShowFn: func(cmd *exec.Cmd) error {
		if cmd.Args[0] == fail {
			return errors.New("failed")
		}

		return nil
	}}

	engine := lua.New()
	t.Cleanup(engine.Close)
	require.NoError(t, engine.L.DoString(testProviders))
	engine.SetRunner(runner)

	run = &runtime.Runtime{
		Cfg:        &settings.Configuration{Mode: parser.ModeAny},
		CmdBuilder: &exe.MockBuilder{Runner: runner},
		PacmanConf: &pacmanconf.Config{},
		Logger:     text.NewLogger(io.Discard, io.Discard, strings.NewReader(""), false, "test"),
		Lua:        engine,
	}

	return run, func() []string {
		cmds := []string{}
		for _, call := range runner.ShowCalls {
			cmds = append(cmds, strings.Join(call.Args[0].(*exec.Cmd).Args, " "))
		}

		return cmds
	}
}

func TestCheckProviderNames(t *testing.T) {
	t.Parallel()

	run, _ := newProviderRuntime(t, "")
	require.NoError(t, checkProviderNames(run))

	run.PacmanConf.Repos = []pacmanconf.Repository{{Name: "core"}, {Name: "brew"}}
	require.ErrorContains(t, checkProviderNames(run), "brew")

	run.PacmanConf.Repos = nil
	run.Cfg.PkgbuildRepos = []settings.PkgbuildRepo{{Name: "fw"}}
	require.ErrorContains(t, checkProviderNames(run), "fw")
}

func TestSplitProviderTargets(t *testing.T) {
	t.Parallel()

	run, _ := newProviderRuntime(t, "")
	native, external := splitProviderTargets(run.Lua,
		[]string{"foo", "brew/a", "aur/b", "brew/", "fw/c", "brew/user/tap/d"})

	assert.Equal(t, []string{"foo", "aur/b", "brew/"}, native)
	assert.Equal(t, map[string][]string{"brew": {"a", "user/tap/d"}, "fw": {"c"}}, external)

	native, external = splitProviderTargets(nil, []string{"brew/a"})
	assert.Equal(t, []string{"brew/a"}, native)
	assert.Empty(t, external)
}

func TestSyncInstallWithProviderTargets(t *testing.T) {
	t.Parallel()

	newArgs := func(flags ...string) *parser.Arguments {
		args := parser.MakeArguments()
		require.NoError(t, args.AddArg(append([]string{"S"}, flags...)...))
		args.AddTarget("brew/a", "brew/b")

		return args
	}

	t.Run("does not touch pacman or the AUR", func(t *testing.T) {
		t.Parallel()

		run, shown := newProviderRuntime(t, "")
		require.NoError(t, syncInstallWithProviders(t.Context(), run, newArgs(), &mock.DBExecutor{}))
		assert.Equal(t, []string{"brew install a b"}, shown())
	})

	t.Run("stops when the native part fails", func(t *testing.T) {
		t.Parallel()

		run, shown := newProviderRuntime(t, "pacman")
		require.Error(t, syncInstallWithProviders(t.Context(), run, newArgs("y"), &mock.DBExecutor{}))
		assert.Equal(t, []string{"pacman"}, shown())
	})

	t.Run("rejects a provider without install before doing anything", func(t *testing.T) {
		t.Parallel()

		run, shown := newProviderRuntime(t, "")
		args := newArgs("y")
		args.AddTarget("fw/bios")
		require.ErrorContains(t, syncInstallWithProviders(t.Context(), run, args, &mock.DBExecutor{}), "'fw' does not support install")
		assert.Empty(t, shown())
	})

	t.Run("rejects download only and restricted modes", func(t *testing.T) {
		t.Parallel()

		run, shown := newProviderRuntime(t, "")
		require.Error(t, syncInstallWithProviders(t.Context(), run, newArgs("w"), &mock.DBExecutor{}))
		run.Cfg.Mode = parser.ModeAUR
		require.Error(t, syncInstallWithProviders(t.Context(), run, newArgs(), &mock.DBExecutor{}))
		assert.Empty(t, shown())
	})
}

func TestSyncInfoWithProviders(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		mode    parser.TargetMode
		targets []string
		fail    string
		want    []string
		wantErr string
	}{
		"provider only":             {targets: []string{"brew/a", "brew/b"}, want: []string{"brew info a b"}},
		"native first":              {targets: []string{"brew/a", "core/linux"}, want: []string{"pacman core/linux", "brew info a"}},
		"native failure continues":  {targets: []string{"core/linux", "brew/a"}, fail: "pacman", want: []string{"pacman core/linux", "brew info a"}, wantErr: "failed"},
		"provider failure":          {targets: []string{"brew/a"}, fail: "brew", want: []string{"brew info a"}, wantErr: "failed"},
		"unsupported does not hide": {targets: []string{"fw/bios", "brew/a"}, want: []string{"brew info a"}, wantErr: "'fw' does not support info"},
		"--aur":                     {mode: parser.ModeAUR, targets: []string{"brew/a"}, want: []string{}, wantErr: "provider targets"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			run, shown := newProviderRuntime(t, tt.fail)
			run.Cfg.Mode = tt.mode
			run.CmdBuilder.(*exe.MockBuilder).BuildPacmanCmdFn = func(ctx context.Context,
				args *parser.Arguments, _ parser.TargetMode, _ bool,
			) *exec.Cmd {
				return exec.CommandContext(ctx, "pacman", args.Targets...)
			}

			args := parser.MakeArguments()
			require.NoError(t, args.AddArg("S", "i"))
			args.AddTarget(tt.targets...)

			err := handleSync(t.Context(), run, args, &mock.DBExecutor{
				PackagesFromGroupFn: func(string) []alpm.Package { return nil },
				SyncPackageFn:       func(string) alpm.Package { return nil },
			})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, shown())
		})
	}
}

func TestSyncUpgradeRunsProviderUpdates(t *testing.T) {
	t.Parallel()

	const brokenOutdated = `yay.register_provider("broken", {
		outdated = function() error("offline") end,
		update = function() yay.run({ "broken" }) end,
	})`

	all := []string{"brew upgrade a b", "fw update bios"}

	for name, tt := range map[string]struct {
		mode    parser.TargetMode
		flags   []string
		input   string
		script  string
		want    []string
		wantErr string
	}{
		"-Su":                 {flags: []string{"S", "u"}, input: "\n", want: all},
		"exclude by number":   {flags: []string{"S", "u"}, input: "3\n", want: []string{"brew upgrade b", "fw update bios"}},
		"exclude by provider": {flags: []string{"S", "u"}, input: "brew\n", want: []string{"fw update bios"}},
		"exclude everything":  {flags: []string{"S", "u"}, input: "1-3\n", want: []string{}},
		"failed outdated": {
			flags: []string{"S", "u"}, input: "\n", script: brokenOutdated,
			want: all, wantErr: "offline",
		},
		"-Suw":       {flags: []string{"S", "u", "w"}, want: []string{}},
		"-Su --aur":  {mode: parser.ModeAUR, flags: []string{"S", "u"}, want: []string{}},
		"-Su --repo": {mode: parser.ModeRepo, flags: []string{"S", "u"}, want: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			run, shown := newProviderRuntime(t, "")
			require.NoError(t, run.Lua.L.DoString(tt.script))
			run.Logger = text.NewLogger(io.Discard, io.Discard, strings.NewReader(tt.input), false, "test")
			run.Cfg.Mode = tt.mode
			run.VCSStore = &vcs.Mock{}
			run.AURClient = &mockaur.MockAUR{GetFn: func(context.Context, *aur.Query) ([]aur.Pkg, error) {
				return nil, nil
			}}

			args := parser.MakeArguments()
			require.NoError(t, args.AddArg(tt.flags...))

			err := syncInstallWithProviders(t.Context(), run, args, &mock.DBExecutor{
				InstalledRemotePackagesFn:     func() map[string]alpm.Package { return nil },
				InstalledRemotePackageNamesFn: func() []string { return nil },
				ReposFn:                       func() []string { return nil },
				SyncUpgradesFn:                func(bool) (map[string]db.SyncUpgrade, error) { return nil, nil },
			})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, shown())
		})
	}
}

func TestUpdateProviders(t *testing.T) {
	t.Parallel()

	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	upgrades := []upgrade.Upgrade{
		{Repository: "brew", Name: "a"}, {Repository: "brew", Name: "b"}, {Repository: "fw", Name: "bios"},
	}
	all := []string{"brew upgrade a b", "fw update bios"}

	for name, tt := range map[string]struct {
		ctx       context.Context
		nativeErr error
		fail      string
		want      []string
		wantErr   bool
	}{
		"native success":             {want: all},
		"some AUR builds failed":     {nativeErr: fmt.Errorf("x: %w", &build.FailedIgnoredPkgError{}), want: all, wantErr: true},
		"native stopped early":       {nativeErr: settings.ErrUserAbort{}, want: []string{}, wantErr: true},
		"interrupted":                {ctx: canceled, want: []string{}, wantErr: true},
		"provider failure continues": {fail: "brew", want: all, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx := tt.ctx
			if ctx == nil {
				ctx = t.Context()
			}

			run, shown := newProviderRuntime(t, tt.fail)
			err := updateProviders(ctx, run, upgrades, tt.nativeErr)
			assert.Equal(t, tt.wantErr, err != nil, "%v", err)
			assert.Equal(t, tt.want, shown())
		})
	}
}
