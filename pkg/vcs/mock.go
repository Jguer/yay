package vcs

import (
	"context"
	"slices"

	alpm "github.com/Jguer/dyalpm"
	gosrc "github.com/Morganamilo/go-srcinfo"
)

type Mock struct {
	OriginsByPackage map[string]OriginInfoByURL
	ToUpgradeReturn  []string
	Updates          []string
}

func (m *Mock) ToUpgrade(ctx context.Context, pkgName string) bool {
	return slices.Contains(m.ToUpgradeReturn, pkgName)
}

func (m *Mock) Count() int {
	return len(m.OriginsByPackage)
}

func (m *Mock) Update(ctx context.Context, pkgName string, sources []gosrc.ArchString) {
	m.Updates = append(m.Updates, pkgName)
}

func (m *Mock) Save() error {
	return nil
}

func (m *Mock) RemovePackages(pkgs []string) {
}

func (m *Mock) Load() error {
	return nil
}

func (m *Mock) CleanOrphans(pkgs map[string]alpm.Package) {
}
