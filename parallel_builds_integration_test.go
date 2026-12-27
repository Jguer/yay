//go:build integration

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Run the CLI in a subprocess so stdin, exit codes and the real command
// runner are exercised without replacing the test process's standard input.
func TestParallelBuildsCLI(t *testing.T) {
	if os.Getenv("YAY_TEST_BUILD_CLI") == "1" {
		os.Args = append([]string{"yay"}, flag.Args()...)
		main()
		return
	}
	if os.Geteuid() == 0 {
		t.Skip("run local package builds as an unprivileged user")
	}
	for _, tc := range []struct {
		name      string
		op        string
		limit     string
		flags     string
		extra     string
		wantError string
	}{
		{"invalid limit", "-B", "2,invalid", "", "", "single positive integer"},
		{"serial input", "-B", "1", "", "", ""},
		{"parallel EOF", "-B", "2", "--nocheck", "", ""},
		{"transaction flags", "-B", "2", "-si", "", "--parallelbuilds 1"},
		{"sync transaction flags", "-S", "2", "--install", "", "--parallelbuilds 1"},
		{"end of options", "-B", "2", "--nodeps --nosign --nocheck -f --", "", "--parallelbuilds 1"},
		{"missing option argument", "-B", "2", "--nosign --key", "", "--parallelbuilds 1"},
		{"save incompatible flags", "-B", "2", "-sir", "save", "--parallelbuilds 1"},
		{"failed metadata command", "-B", "2", "", "fail", "broken recipe"},
		{"output added by pkgver", "-B", "2", "", "new-output", "package outputs changed"},
		{"base changed at same version", "-B", "2", "", "new-base", "package outputs changed"},
		{"stale metadata", "-B", "2", "", "stale", ".SRCINFO"},
		{"shared split output", "-B", "2", "", "shared", "may both produce shared"},
		{"shared debug output", "-B", "2", "", "debug", "may both produce fixture-a-debug"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, content string, mode os.FileMode) {
				path := filepath.Join(dir, name)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				require.NoError(t, os.WriteFile(path, []byte(content), mode))
			}
			write("yay/completion.cache", "fixture\n", 0o600)
			write("makepkg", testMakepkg, 0o700)
			for _, base := range []string{"fixture-a", "fixture-b"} {
				info := fmt.Sprintf("pkgbase = %s\n\tpkgver = 1\n\tpkgrel = 1\n\tarch = any\npkgname = %s\n", base, base)
				write(base+"/.SRCINFO", info, 0o600)
				switch tc.extra {
				case "new-output", "new-base":
					if base == "fixture-b" {
						write(base+"/"+tc.extra, "", 0o600)
					}
				case "fail":
					if base == "fixture-b" {
						write(base+"/fail", "", 0o600)
					}
				case "shared":
					info += "pkgname = shared\n"
				case "debug":
					if base == "fixture-b" {
						info += "pkgname = fixture-a-debug\n"
					}
				case "stale":
					info = strings.Replace(info, "pkgbase = fixture-b", "pkgbase = fixture-a", 1)
				}
				write(base+"/PKGBUILD", info, 0o600)
			}

			bin, err := os.Executable()
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			args := []string{"-test.run=^TestParallelBuildsCLI$", "--", tc.op, "--parallelbuilds", tc.limit,
				"--noconfirm", "--aururl", "http://127.0.0.1:1", "--git", "/usr/bin/true",
				"--pacman", "/usr/bin/false", "--makepkg", filepath.Join(dir, "makepkg")}
			if tc.extra == "save" {
				args = append(args, "--save")
			}
			if tc.flags != "" {
				args = append(args, "--mflags="+tc.flags)
			}
			cmd := exec.CommandContext(ctx, bin, append(args, "fixture-a", "fixture-b")...)
			cmd.Dir = dir
			cmd.Env = []string{"YAY_TEST_BUILD_CLI=1", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_CACHE_HOME=" + dir,
				"PATH=/usr/bin:/bin", "PACMAN_AUTH=/usr/bin/false", "LC_ALL=C"}
			cmd.Stdin = strings.NewReader(strings.Repeat("input\n", 12))
			output, err := cmd.CombinedOutput()
			if tc.wantError != "" {
				require.Error(t, err)
				if tc.extra == "save" {
					require.NoFileExists(t, filepath.Join(dir, "yay", "config.json"))
				}
				require.Contains(t, string(output), tc.wantError)
				if tc.flags != "" {
					require.NoFileExists(t, filepath.Join(dir, "started"))
				}
				if tc.extra == "new-output" || tc.extra == "new-base" {
					require.NoFileExists(t, filepath.Join(dir, "fixture-b", "packaging"))
				} else if tc.extra == "fail" {
					require.FileExists(t, filepath.Join(dir, "fixture-a", "fixture-a-1-1-any.pkg.tar.zst"))
					require.NoFileExists(t, filepath.Join(dir, "fixture-b", "fixture-b-1-1-any.pkg.tar.zst"))
				} else {
					require.NoFileExists(t, filepath.Join(dir, "building"))
				}
				return
			}
			require.NoError(t, err, "%s", output)
			want := "EOF\n"
			if tc.limit == "1" {
				want = "input\n"
			}
			for _, base := range []string{"fixture-a", "fixture-b"} {
				data, err := os.ReadFile(filepath.Join(dir, base, "stdin"))
				require.NoError(t, err)
				require.Equal(t, strings.Repeat(want, 3), string(data))
				require.FileExists(t, filepath.Join(dir, base, base+"-1-1-any.pkg.tar.zst"))
			}
		})
	}
}

// The fixture's PKGBUILD contains the metadata makepkg would print.
const testMakepkg = `#!/bin/sh
set -eu
touch ../started
archive="$PWD/${PWD##*/}-1-1-any.pkg.tar.zst"
case " $* " in
 *" --printsrcinfo "*)
    if [ -e fail ]; then echo "broken recipe" >&2; exit 1; fi
    cat PKGBUILD; exit 0 ;;
 *" --packagelist "*)
    if [ -e new-output ]; then echo "$PWD/fixture-a-2-1-any.pkg.tar.zst"; fi
    echo "$archive"
    exit 0 ;;
 *" --nobuild "*)
    touch ../building
    if [ -e new-base ]; then sed -i 's/pkgbase = fixture-b/pkgbase = fixture-a/' PKGBUILD; fi ;;
 *" --holdver "*) touch packaging "$archive" ;;
esac
read -r answer || answer=EOF
echo "$answer" >> stdin
`
