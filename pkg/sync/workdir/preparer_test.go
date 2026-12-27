//go:build !integration

package workdir

import (
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Jguer/yay/v13/pkg/db/mock"
	"github.com/Jguer/yay/v13/pkg/dep"
	"github.com/Jguer/yay/v13/pkg/runtime"
	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/settings/exe"
	"github.com/Jguer/yay/v13/pkg/settings/parser"
	"github.com/Jguer/yay/v13/pkg/text"
)

func newTestLogger() *text.Logger {
	return text.NewLogger(io.Discard, io.Discard, strings.NewReader(""), true, "test")
}

// Test order of pre-download-sources hooks
func TestPreDownloadSourcesHooks(t *testing.T) {
	testCases := []struct {
		name     string
		cfg      *settings.Configuration
		wantHook []string
	}{
		{
			name: "clean, diff, edit",
			cfg: &settings.Configuration{
				CleanMenu: true,
				DiffMenu:  true,
				EditMenu:  true,
			},
			wantHook: []string{"clean", "diff", "edit"},
		},
		{
			name: "clean, edit",
			cfg: &settings.Configuration{
				CleanMenu: true,
				DiffMenu:  false,
				EditMenu:  true,
			},
			wantHook: []string{"clean", "edit"},
		},
		{
			name: "clean, diff",
			cfg: &settings.Configuration{
				CleanMenu: true,
				DiffMenu:  true,
				EditMenu:  false,
			},
			wantHook: []string{"clean", "diff"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			preper := NewPreparer(nil, nil, tc.cfg, newTestLogger())

			assert.Len(t, preper.hooks, len(tc.wantHook))

			got := make([]string, 0, len(preper.hooks))

			for _, hook := range preper.hooks {
				got = append(got, hook.Name)
			}

			assert.Equal(t, tc.wantHook, got)
		})
	}
}

func TestShouldCleanMakeDepsDownloadOnly(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		flag string
	}{
		{name: "normal install"},
		{name: "short option", flag: "w"},
		{name: "long option", flag: "downloadonly"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			preparer := NewPreparer(nil, nil, &settings.Configuration{RemoveMake: "yes"}, newTestLogger())
			preparer.makeDeps = []string{"library"}
			args := parser.MakeArguments()
			if tc.flag != "" {
				require.NoError(t, args.AddArg(tc.flag))
			}

			hook := preparer.ShouldCleanMakeDeps(nil, args)
			if tc.flag == "" {
				assert.NotNil(t, hook)
			} else {
				assert.Nil(t, hook)
			}
		})
	}
}

func TestPrepareWorkspaceLocalPKGBUILDNotMerged(t *testing.T) {
	t.Parallel()

	localDir := t.TempDir()
	cfg := &settings.Configuration{BuildDir: t.TempDir(), ReDownload: "no", MaxConcurrentDownloads: 1}

	runner := &exe.MockRunner{}
	builder := &exe.MockBuilder{Runner: runner}

	dbExe := &mock.DBExecutor{InstalledRemotePackageNamesFn: func() []string { return nil }}
	preper := NewPreparerWithoutHooks(dbExe, builder, cfg, newTestLogger(), true)

	run := &runtime.Runtime{Cfg: cfg, Logger: newTestLogger(), CmdBuilder: builder}

	dirs, err := preper.PrepareWorkspace(t.Context(), run, []map[string]*dep.InstallInfo{
		{"foo": {Source: dep.SrcInfo, AURBase: "foo", SrcinfoPath: localDir, Version: "1-1"}},
	})
	require.NoError(t, err)
	assert.Equal(t, localDir, dirs["foo"])

	for _, call := range runner.CaptureCalls {
		cmd := call.Args[0].(*exec.Cmd)
		assert.NotContains(t, cmd.Args, "reset")
		assert.NotContains(t, cmd.Args, "merge")
	}
}

func TestShouldCleanAURDirsSkipsLocalPKGBUILDs(t *testing.T) {
	t.Parallel()

	builder := &fakeWorkdirCmdBuilder{}
	run := &runtime.Runtime{Logger: newTestLogger(), CmdBuilder: builder}
	preparer := NewPreparer(nil, nil, &settings.Configuration{CleanAfter: true}, newTestLogger())

	local := map[string]*dep.InstallInfo{
		"local-pkg": {Source: dep.SrcInfo, AURBase: "local-pkg", SrcinfoPath: "/home/user/local-pkg"},
	}
	aur := map[string]*dep.InstallInfo{"aur-pkg": {Source: dep.AUR, AURBase: "aur-pkg"}}

	assert.Nil(t, preparer.ShouldCleanAURDirs(run,
		map[string]string{"local-pkg": "/home/user/local-pkg"}, []map[string]*dep.InstallInfo{local}))

	hook := preparer.ShouldCleanAURDirs(run, map[string]string{
		"aur-pkg":   "/cache/yay/aur-pkg",
		"local-pkg": "/home/user/local-pkg",
	}, []map[string]*dep.InstallInfo{local, aur})
	require.NotNil(t, hook)
	require.NoError(t, hook(t.Context()))

	// only the AUR clone is reset and cleaned
	assert.Len(t, builder.captureCalls, 1)
	assert.Len(t, builder.showCalls, 1)
}
