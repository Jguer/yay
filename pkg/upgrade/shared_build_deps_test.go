//go:build !integration

package upgrade

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Jguer/aur"
	alpm "github.com/Jguer/dyalpm"
	"github.com/stretchr/testify/require"

	"github.com/Jguer/yay/v13/pkg/db"
	"github.com/Jguer/yay/v13/pkg/db/mock"
	"github.com/Jguer/yay/v13/pkg/dep"
	mockaur "github.com/Jguer/yay/v13/pkg/dep/mock"
	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/settings/parser"
	"github.com/Jguer/yay/v13/pkg/text"
	"github.com/Jguer/yay/v13/pkg/vcs"
)

func TestUpgradeSelectionSharedMakeDependencies(t *testing.T) {
	for _, tc := range []struct {
		name     string
		input    string
		keeps    []string
		excluded []string
		direct   bool
		repo     bool
	}{
		{name: "accept all", input: "\n", keeps: []string{"xviewer", "ausweisapp2", "meson", "ninja", "cmake"}},
		{name: "keep xviewer by number", input: "^1\n", keeps: []string{"xviewer", "meson"}, excluded: []string{"ausweisapp2"}},
		{name: "exclude ausweisapp2 by number", input: "2\n", keeps: []string{"xviewer", "meson"}, excluded: []string{"ausweisapp2"}},
		{name: "same dependency directly in graph", input: "^1\n", keeps: []string{"xviewer", "meson", "ninja"}, excluded: []string{"ausweisapp2"}, direct: true},
		{name: "retain explicit installed repo exclusion", input: "^1\n", keeps: []string{"xviewer", "meson"}, excluded: []string{"ausweisapp2", "old-editor"}, repo: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := mock.NewDB("extra")
			syncPkgs := map[string]mock.IPackage{
				"meson": &mock.Package{PName: "meson", PVersion: "1.4.1-1", PDB: repo,
					PDepends: mock.DependList{Depends: []alpm.Depend{{Name: "ninja"}}}},
				"ninja": &mock.Package{PName: "ninja", PVersion: "1.12.1-1", PDB: repo},
				"cmake": &mock.Package{PName: "cmake", PVersion: "3.29.6-1", PDB: repo},
			}
			localAUR := map[string]mock.IPackage{
				"xviewer":     &mock.Package{PName: "xviewer", PBase: "xviewer", PVersion: "3.4.4-1"},
				"ausweisapp2": &mock.Package{PName: "ausweisapp2", PBase: "ausweisapp2", PVersion: "1.22.6-1"},
			}
			repoUpgrades := make(map[string]db.SyncUpgrade)
			if tc.repo {
				repoUpgrades["old-editor"] = db.SyncUpgrade{
					Package:      &mock.Package{PName: "old-editor", PVersion: "2-1", PDB: repo},
					LocalVersion: "1-1", Reason: alpm.PkgReasonExplicit,
				}
			}
			dbExe := &mock.DBExecutor{
				InstalledRemotePackageNamesFn: func() []string { return []string{"xviewer", "ausweisapp2"} },
				InstalledRemotePackagesFn:     func() map[string]mock.IPackage { return localAUR },
				LocalSatisfierExistsFn:        func(string) bool { return false },
				SyncSatisfierFn:               func(name string) mock.IPackage { return syncPkgs[name] },
				SyncUpgradesFn:                func(bool) (map[string]db.SyncUpgrade, error) { return repoUpgrades, nil },
				ReposFn:                       func() []string { return []string{"extra"} },
			}
			xviewerMakeDeps := []string{"meson"}
			if tc.direct {
				xviewerMakeDeps = append(xviewerMakeDeps, "ninja")
			}
			aurClient := &mockaur.MockAUR{GetFn: func(_ context.Context, q *aur.Query) ([]aur.Pkg, error) {
				require.ElementsMatch(t, []string{"xviewer", "ausweisapp2"}, q.Needles)
				return []aur.Pkg{
					{Name: "xviewer", PackageBase: "xviewer", Version: "3.4.5-1", MakeDepends: xviewerMakeDeps, Maintainer: "fixture"},
					{Name: "ausweisapp2", PackageBase: "ausweisapp2", Version: "2.1.1-1", MakeDepends: []string{"ninja", "cmake"}, Maintainer: "fixture"},
				}, nil
			}}
			var transcript bytes.Buffer
			logger := text.NewLogger(&transcript, &transcript, strings.NewReader(tc.input), false, "fixture")
			grapher := dep.NewGrapher(dbExe, aurClient, false, false, false, false, false, logger)
			u := NewUpgradeService(grapher, aurClient, dbExe, &vcs.Mock{},
				&settings.Configuration{Mode: parser.ModeAny}, false, logger)
			graph, err := u.GraphUpgrades(t.Context(), nil, false, func(*Upgrade) bool { return true })
			require.NoError(t, err)
			require.True(t, graph.Exists("ninja"))
			require.Contains(t, graph.ImmediateDependents("xviewer"), "meson")
			require.Contains(t, graph.ImmediateDependents("ausweisapp2"), "ninja")
			require.Contains(t, graph.ImmediateDependents("ausweisapp2"), "cmake")
			excluded, err := u.UserExcludeUpgrades(graph)
			require.NoError(t, err)
			t.Logf("selection %q produced pacman ignore entries %q\n%s", strings.TrimSpace(tc.input), excluded, transcript.String())
			var nodes []string
			require.NoError(t, graph.ForEach(func(node string, _ *dep.InstallInfo) error {
				nodes = append(nodes, node)
				return nil
			}))
			require.ElementsMatch(t, tc.keeps, nodes)
			require.ElementsMatch(t, tc.excluded, excluded)
		})
	}
}
