// Package pkgbuildrepo scans user-configured PKGBUILD repositories and indexes
// the packages they provide so they can mask AUR packages during resolution.
package pkgbuildrepo

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Scan returns the sorted directories holding a regular PKGBUILD, at most depth
// levels below root, skipping hidden directories.
func Scan(root string, depth int) ([]string, error) {
	var dirs []string

	// WalkDir does not follow a symlinked root.
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if !d.IsDir() {
			if d.Name() == "PKGBUILD" && d.Type().IsRegular() {
				dirs = append(dirs, filepath.Dir(path))
			}

			return nil
		}

		level := dirLevel(root, path)
		if level > depth || (level > 0 && strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	slices.Sort(dirs)

	return dirs, nil
}

func dirLevel(root, path string) int {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return 0
	}

	return strings.Count(rel, string(os.PathSeparator)) + 1
}
