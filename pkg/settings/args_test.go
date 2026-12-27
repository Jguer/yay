package settings

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Jguer/yay/v13/pkg/settings/parser"
)

func TestParallelBuildsOption(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig("test")
	require.Equal(t, 1, cfg.ParallelBuilds)
	for _, value := range []string{"0", "-1", "bad", ""} {
		args := parser.MakeArguments()
		args.CreateOrAppendOption("parallelbuilds", value)
		require.Error(t, cfg.extractYayOptions(args))
	}
	args := parser.MakeArguments()
	args.CreateOrAppendOption("parallelbuilds", "3")
	require.NoError(t, cfg.extractYayOptions(args))
	require.Equal(t, 3, cfg.ParallelBuilds)
	require.False(t, args.ExistsArg("parallelbuilds"))
}

func TestParallelBuildFlags(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig("test")
	for _, flag := range []string{
		"-i", "-s", "-r", "-si", "-Csr", "-sir", "--install", "--syncdeps", "--rmdeps",
		"--nocheck -i", "--in", "--sy", "--rm", "--dir=/tmp", "-D/tmp", "-fD /tmp",
		"--", "-f --", "--key", "--k", "--config", "--conf", "-p", "-fp",
	} {
		cfg.MFlags = flag
		cfg.ParallelBuilds = 2
		require.ErrorContains(t, cfg.ValidateBuildFlags(), "--parallelbuilds 1", flag)
		cfg.ParallelBuilds = 1
		require.NoError(t, cfg.ValidateBuildFlags(), flag)
	}
	cfg.ParallelBuilds = 2
	for _, flag := range []string{"", "-Cf --nocheck", "--ignorearch --sign", "--skipinteg", "-pPKGBUILD.custom", "-p PKGBUILD",
		"--key signing-key", "--key=signing-key", "--config my.conf", "--config=my.conf"} {
		cfg.MFlags = flag
		require.NoError(t, cfg.ValidateBuildFlags(), flag)
	}
}
