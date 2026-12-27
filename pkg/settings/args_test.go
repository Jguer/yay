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
