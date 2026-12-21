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
	"github.com/Jguer/yay/v13/pkg/vcs"
)

const testProviders = `
	yay.register_provider("brew", {
		install = function(names) yay.run({ "brew", "install", unpack(names) }) end,
		update = function() yay.run({ "brew", "upgrade" }) end,
	})
	yay.register_provider("fw", { update = function() yay.run({ "fw", "update" }) end })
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

	assert.Equal(t, []string{"foo", "aur/b", "brew/", "fw/c"}, native)
	assert.Equal(t, map[string][]string{"brew": {"a", "user/tap/d"}}, external)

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

	t.Run("rejects download only and restricted modes", func(t *testing.T) {
		t.Parallel()

		run, shown := newProviderRuntime(t, "")
		require.Error(t, syncInstallWithProviders(t.Context(), run, newArgs("w"), &mock.DBExecutor{}))
		run.Cfg.Mode = parser.ModeAUR
		require.Error(t, syncInstallWithProviders(t.Context(), run, newArgs(), &mock.DBExecutor{}))
		assert.Empty(t, shown())
	})
}

func TestSyncUpgradeRunsProviderUpdates(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		mode  parser.TargetMode
		flags []string
		want  []string
	}{
		"-Su":        {flags: []string{"S", "u"}, want: []string{"brew upgrade", "fw update"}},
		"-Suw":       {flags: []string{"S", "u", "w"}, want: []string{}},
		"-Su --aur":  {mode: parser.ModeAUR, flags: []string{"S", "u"}, want: []string{}},
		"-Su --repo": {mode: parser.ModeRepo, flags: []string{"S", "u"}, want: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			run, shown := newProviderRuntime(t, "")
			run.Cfg.Mode = tt.mode
			run.VCSStore = &vcs.Mock{}
			run.AURClient = &mockaur.MockAUR{GetFn: func(context.Context, *aur.Query) ([]aur.Pkg, error) {
				return nil, nil
			}}

			args := parser.MakeArguments()
			require.NoError(t, args.AddArg(tt.flags...))

			require.NoError(t, syncInstallWithProviders(t.Context(), run, args, &mock.DBExecutor{
				InstalledRemotePackagesFn:     func() map[string]alpm.Package { return nil },
				InstalledRemotePackageNamesFn: func() []string { return nil },
				ReposFn:                       func() []string { return nil },
				SyncUpgradesFn:                func(bool) (map[string]db.SyncUpgrade, error) { return nil, nil },
			}))
			assert.Equal(t, tt.want, shown())
		})
	}
}

func TestUpdateProviders(t *testing.T) {
	t.Parallel()

	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	all := []string{"brew upgrade", "fw update"}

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
			err := updateProviders(ctx, run, tt.nativeErr)
			assert.Equal(t, tt.wantErr, err != nil, "%v", err)
			assert.Equal(t, tt.want, shown())
		})
	}
}
