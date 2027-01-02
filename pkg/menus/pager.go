package menus

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/term"
)

// runPager pages content through a single pager process. Overridable in tests.
var runPager = pageThroughPager

// isStdoutTerminal reports whether stdout is a terminal. Overridable in tests.
var isStdoutTerminal = func() bool {
	return term.IsTerminal(int(os.Stdout.Fd()))
}

// resolvePager returns the pager command string.
// Priority: config pager → PAGER → less → cat.
func resolvePager(pagerConfig string) string {
	pager := pagerConfig
	if pager == "" {
		pager = os.Getenv("PAGER")
	}

	if pager == "" {
		if _, err := exec.LookPath("less"); err == nil {
			pager = "less"
		} else {
			return "cat"
		}
	}

	// A bare less gets -R on the command line: unlike $LESS, command-line
	// options also override a LESS definition in the user's lesskey file.
	if strings.TrimSpace(pager) == "less" {
		return "less -R"
	}

	// Kompare only reads a patch from stdin when asked to open a diff.
	if fields := strings.Fields(pager); len(fields) == 1 && isKompare(fields[0]) {
		return fields[0] + " -o -"
	}

	return pager
}

func isKompare(command string) bool {
	return filepath.Base(command) == "kompare"
}

// isKomparePager reports whether the configured pager runs Kompare, which
// parses its input as a plain unified patch.
func isKomparePager(pagerConfig string) bool {
	fields := strings.Fields(resolvePager(pagerConfig))

	return len(fields) > 0 && isKompare(fields[0])
}

// pageThroughPager runs the configured pager with content on stdin.
// The pager command is user-controlled (config / $PAGER), same model as $EDITOR.
func pageThroughPager(ctx context.Context, content, pagerConfig string) error {
	pager := resolvePager(pagerConfig)
	cmd := exec.CommandContext(ctx, "sh", "-c", pager)
	cmd.Stdin = strings.NewReader(content)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()

	if os.Getenv("LESS") == "" {
		// S: chop long lines; R: raw ANSI; X: no termcap init; F: quit if one screen
		cmd.Env = append(cmd.Env, "LESS=SRXF")
	}

	return cmd.Run()
}
