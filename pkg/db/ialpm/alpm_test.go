//go:build !integration

package ialpm

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	alpm "github.com/Jguer/dyalpm"
	"github.com/Morganamilo/go-pacmanconf"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Jguer/yay/v13/pkg/text"
)

func TestSyncSatisfierSelectsProvider(t *testing.T) {
	dir := t.TempDir()
	syncDir := filepath.Join(dir, "sync")
	require.NoError(t, os.Mkdir(syncDir, 0o755))
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	for _, name := range []string{"provider-a", "provider-b"} {
		desc := fmt.Sprintf("%%NAME%%\n%s\n\n%%VERSION%%\n1-1\n\n%%PROVIDES%%\nvirtual-pkg=1\n\n", name)
		require.NoError(t, writer.WriteHeader(&tar.Header{
			Name: name + "-1-1/desc",
			Mode: 0o644,
			Size: int64(len(desc)),
		}))
		_, err := io.WriteString(writer, desc)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	require.NoError(t, os.WriteFile(filepath.Join(syncDir, "test.db"), archive.Bytes(), 0o600))

	var output bytes.Buffer
	logger := text.NewLogger(&output, &output, strings.NewReader("2\n"), false, "test")
	executor, err := NewExecutor(&pacmanconf.Config{
		RootDir: dir,
		DBPath:  dir,
		GPGDir:  filepath.Join(dir, "gnupg"),
		LogFile: filepath.Join(dir, "pacman.log"),
		Repos:   []pacmanconf.Repository{{Name: "test"}},
	}, logger)
	require.NoError(t, err)
	t.Cleanup(executor.Cleanup)

	pkg := executor.SyncSatisfier("virtual-pkg>=1")
	require.NotNil(t, pkg)
	assert.Equal(t, "provider-b", pkg.Name())
	assert.Contains(t, output.String(), "2 providers available for virtual-pkg>=1")

	// Resolving the same dependency again reuses the answer without asking.
	for _, dep := range []string{"virtual-pkg>=1", "virtual-pkg"} {
		pkg = executor.SyncSatisfier(dep)
		require.NotNil(t, pkg)
		assert.Equal(t, "provider-b", pkg.Name())
	}
	assert.Equal(t, 1, strings.Count(output.String(), "providers available for"))
}

func TestAlpmExecutor(t *testing.T) {
	t.Parallel()
	pacmanConf := &pacmanconf.Config{
		RootDir:                "/",
		DBPath:                 "/var/lib/pacman/",
		CacheDir:               []string{"/cachedir/", "/another/"},
		HookDir:                []string{"/hookdir/"},
		GPGDir:                 "/gpgdir/",
		LogFile:                "/logfile",
		HoldPkg:                []string(nil),
		IgnorePkg:              []string{"ignore", "this", "package"},
		IgnoreGroup:            []string{"ignore", "this", "group"},
		Architecture:           []string{"8086"},
		XferCommand:            "",
		NoUpgrade:              []string{"noupgrade"},
		NoExtract:              []string{"noextract"},
		CleanMethod:            []string{"KeepInstalled"},
		SigLevel:               []string{"PackageOptional", "PackageTrustedOnly", "DatabaseOptional", "DatabaseTrustedOnly"},
		LocalFileSigLevel:      []string(nil),
		RemoteFileSigLevel:     []string(nil),
		UseSyslog:              false,
		Color:                  false,
		UseDelta:               0,
		TotalDownload:          true,
		CheckSpace:             true,
		VerbosePkgLists:        true,
		DisableDownloadTimeout: false,
		Repos: []pacmanconf.Repository{
			{Name: "repo1", Servers: []string{"repo1"}, SigLevel: []string(nil), Usage: []string{"All"}},
			{Name: "repo2", Servers: []string{"repo2"}, SigLevel: []string(nil), Usage: []string{"All"}},
		},
	}

	aExec, err := NewExecutor(pacmanConf, text.NewLogger(io.Discard, io.Discard, strings.NewReader(""), false, "test"))
	assert.NoError(t, err)

	assert.NotNil(t, aExec.conf)
	assert.EqualValues(t, pacmanConf, aExec.conf)

	assert.NotNil(t, aExec.localDB)
	assert.NotNil(t, aExec.syncDB)
	h := aExec.handle
	assert.NotNil(t, h)

	root := h.Root()
	assert.Nil(t, err)
	assert.Equal(t, "/", root)

	dbPath := h.DBPath()
	assert.Nil(t, err)
	assert.Equal(t, "/var/lib/pacman/", dbPath)

	cache, err := h.CacheDirs()
	assert.Nil(t, err)
	assert.Equal(t, []string{"/cachedir/", "/another/"}, cache)

	log := h.LogFile()
	assert.Nil(t, err)
	assert.Equal(t, "/logfile", log)

	gpg := h.GPGDir()
	assert.Nil(t, err)
	assert.Equal(t, "/gpgdir/", gpg)

	hook, err := h.HookDirs()
	assert.Nil(t, err)
	assert.Equal(t, []string{"/usr/share/libalpm/hooks/", "/hookdir/"}, hook)

	arch, err := alpmTestGetArch(h)
	assert.Nil(t, err)
	assert.Equal(t, []string{"8086"}, arch)

	ignorePkg, err := h.IgnorePkgs()
	assert.Nil(t, err)
	assert.Equal(t, []string{"ignore", "this", "package"}, ignorePkg)

	ignoreGroup, err := h.IgnoreGroups()
	assert.Nil(t, err)
	assert.Equal(t, []string{"ignore", "this", "group"}, ignoreGroup)

	noUp, err := h.NoUpgrades()
	assert.Nil(t, err)
	assert.Equal(t, []string{"noupgrade"}, noUp)

	noEx, err := h.NoExtracts()
	assert.Nil(t, err)
	assert.Equal(t, []string{"noextract"}, noEx)

	check := h.CheckSpace()
	assert.Nil(t, err)
	assert.Equal(t, true, check)
}

func alpmTestGetArch(h alpm.Handle) ([]string, error) {
	architectures, err := h.Architectures()

	return architectures, err
}
