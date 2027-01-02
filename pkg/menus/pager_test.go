//go:build !integration

package menus

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Jguer/yay/v13/pkg/text"
)

func TestResolvePager(t *testing.T) {
	// Not parallel: t.Setenv cannot be used after t.Parallel.
	tests := []struct {
		name        string
		pagerConfig string
		pager       string
		want        string
	}{
		{name: "config wins", pagerConfig: "delta", pager: "less", want: "delta"},
		{name: "PAGER when config empty", pagerConfig: "", pager: "most", want: "most"},
		{name: "bare less gets -R", pagerConfig: "less", pager: "most", want: "less -R"},
		{name: "PAGER bare less gets -R", pagerConfig: "", pager: "less", want: "less -R"},
		{name: "less with options untouched", pagerConfig: "less -FX", pager: "", want: "less -FX"},
		{name: "bare kompare reads stdin", pagerConfig: "kompare", pager: "", want: "kompare -o -"},
		{name: "PAGER kompare path reads stdin", pagerConfig: "", pager: "/usr/bin/kompare", want: "/usr/bin/kompare -o -"},
		{name: "kompare with options untouched", pagerConfig: "kompare -o -", pager: "", want: "kompare -o -"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PAGER", tt.pager)

			assert.Equal(t, tt.want, resolvePager(tt.pagerConfig))
		})
	}
}

func TestCollectPkgbuildDiffs(t *testing.T) {
	t.Parallel()

	var warnOut bytes.Buffer
	logger := text.NewLogger(&bytes.Buffer{}, &warnOut, strings.NewReader(""), false, "test")

	builder := &fakeMenusCmdBuilder{
		captureFn: func(cmd *exec.Cmd) (string, string, error) {
			joined := strings.Join(cmd.Args, " ")

			switch {
			case strings.Contains(joined, "--quiet --verify AUR_SEEN"):
				return "", "", nil
			case strings.Contains(joined, "rev-parse AUR_SEEN HEAD@{upstream}"):
				return "aaa\nbbb\n", "", nil
			case strings.Contains(joined, "rev-parse AUR_SEEN"):
				return "aaa\n", "", nil
			case strings.Contains(joined, "--no-pager diff"):
				require.Contains(t, joined, "--no-pager")
				pkg := "alpha"
				if strings.Contains(joined, "beta/") {
					pkg = "beta"
				}

				return "diff for " + pkg, "", nil
			default:
				t.Fatalf("unexpected git args: %s", joined)

				return "", "", nil
			}
		},
	}

	dirs := map[string]string{
		"alpha": "/tmp/alpha",
		"beta":  "/tmp/beta",
	}

	out, errs := collectPkgbuildDiffs(context.Background(), builder, logger, dirs, []string{"alpha", "beta"}, false)
	require.Empty(t, errs)
	require.Contains(t, out, "Showing diff for")
	require.Contains(t, out, "diff for alpha")
	require.Contains(t, out, "diff for beta")
	// Headers for both packages appear before their diffs in one buffer.
	alphaIdx := strings.Index(out, "diff for alpha")
	betaIdx := strings.Index(out, "diff for beta")
	require.Positive(t, alphaIdx)
	require.Greater(t, betaIdx, alphaIdx)
}

func TestShowPkgbuildDiffsPagesOnce(t *testing.T) {
	// Not parallel: swaps the package-level runPager/isStdoutTerminal stubs.

	var paged strings.Builder
	origRunPager := runPager
	origIsTTY := isStdoutTerminal
	t.Cleanup(func() {
		runPager = origRunPager
		isStdoutTerminal = origIsTTY
	})

	isStdoutTerminal = func() bool { return true }
	runPager = func(_ context.Context, content, _ string) error {
		paged.WriteString(content)

		return nil
	}

	logger := text.NewLogger(&bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader(""), false, "test")
	builder := &fakeMenusCmdBuilder{
		captureFn: func(cmd *exec.Cmd) (string, string, error) {
			joined := strings.Join(cmd.Args, " ")
			switch {
			case strings.Contains(joined, "--quiet --verify AUR_SEEN"):
				return "", "", exec.ErrNotFound // no AUR_SEEN → empty tree, always show
			case strings.Contains(joined, "--no-pager diff"):
				return "+++ changed", "", nil
			default:
				return "", "", nil
			}
		},
	}

	err := showPkgbuildDiffs(context.Background(), builder, logger,
		map[string]string{"pkg": "/tmp/pkg"}, []string{"pkg"}, "less")
	require.NoError(t, err)
	require.Contains(t, paged.String(), "+++ changed")
	require.Contains(t, paged.String(), "Showing diff for")
}

func TestShowPkgbuildDiffsKompareGetsPlainPatch(t *testing.T) {
	// Not parallel: swaps the package-level runPager/isStdoutTerminal stubs.

	var (
		paged     string
		diffArgs  []string
		pagerArgs string
	)
	origRunPager := runPager
	origIsTTY := isStdoutTerminal
	t.Cleanup(func() {
		runPager = origRunPager
		isStdoutTerminal = origIsTTY
	})

	isStdoutTerminal = func() bool { return true }
	runPager = func(_ context.Context, content, pagerConfig string) error {
		paged = content
		pagerArgs = pagerConfig

		return nil
	}

	logger := text.NewLogger(&bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader(""), false, "test")
	builder := &fakeMenusCmdBuilder{
		captureFn: func(cmd *exec.Cmd) (string, string, error) {
			joined := strings.Join(cmd.Args, " ")
			switch {
			case strings.Contains(joined, "--quiet --verify AUR_SEEN"):
				return "", "", exec.ErrNotFound
			case strings.Contains(joined, "--no-pager diff"):
				diffArgs = cmd.Args

				return "--- a/PKGBUILD\n+++ b/PKGBUILD\n@@ -1 +1 @@\n-old\n+new\n", "", nil
			default:
				return "", "", nil
			}
		},
	}

	err := showPkgbuildDiffs(context.Background(), builder, logger,
		map[string]string{"pkg": "/tmp/pkg"}, []string{"pkg"}, "kompare")
	require.NoError(t, err)
	require.Equal(t, "kompare", pagerArgs)
	require.Contains(t, diffArgs, "--color=never")
	require.NotContains(t, diffArgs, "--color=always")
	require.NotContains(t, paged, "Showing diff for")
	require.NotContains(t, paged, "\x1b[")
	require.Contains(t, paged, "--- a/PKGBUILD")
	require.Contains(t, paged, "+new")
}

func TestPageThroughPagerKompareReadsStdin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test")
	}

	tmp := t.TempDir()
	script := filepath.Join(tmp, "kompare")
	scriptBody := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$KOMPARE_ARGS\"\ncat > \"$KOMPARE_STDIN\"\n"
	//nolint:gosec // The fake pager script must be executable.
	require.NoError(t, os.WriteFile(script, []byte(scriptBody), 0o755))
	argsFile := filepath.Join(tmp, "args")
	stdinFile := filepath.Join(tmp, "stdin")
	t.Setenv("PATH", tmp+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KOMPARE_ARGS", argsFile)
	t.Setenv("KOMPARE_STDIN", stdinFile)

	err := pageThroughPager(context.Background(), "--- a/PKGBUILD\n+++ b/PKGBUILD\n", "kompare")
	require.NoError(t, err)

	args, err := os.ReadFile(argsFile)
	require.NoError(t, err)
	require.Equal(t, "-o\n-\n", string(args))

	stdin, err := os.ReadFile(stdinFile)
	require.NoError(t, err)
	require.Equal(t, "--- a/PKGBUILD\n+++ b/PKGBUILD\n", string(stdin))
}
