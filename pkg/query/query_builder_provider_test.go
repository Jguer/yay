//go:build !integration

package query

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Jguer/yay/v13/pkg/intrange"
	settingslua "github.com/Jguer/yay/v13/pkg/settings/lua"
	"github.com/Jguer/yay/v13/pkg/settings/parser"
	"github.com/Jguer/yay/v13/pkg/text"
)

const providerScript = `
	yay.register_provider("broken", { install = print, search = function() error("offline") end })
	yay.register_provider("brew", {
		install = print,
		search = function() return {
			{ name = "yay", version = "1.0", description = "exact match" },
			{ name = "tap/yay" },
		} end,
	})
	yay.register_provider("apt", { install = print, search = function() return {{ name = "yay" }} end })
`

func resultRefs(results []abstractResult) []string {
	refs := make([]string, 0, len(results))
	for i := range results {
		refs = append(refs, results[i].source+"/"+results[i].name)
	}

	return refs
}

func TestSourceQueryBuilderProviders(t *testing.T) {
	t.Parallel()

	for _, bottomUp := range []bool{true, false} {
		mockDB, mockAUR := newYayQueryBuilderMocks()
		stdout, stderr := &strings.Builder{}, &strings.Builder{}
		logger := text.NewLogger(stdout, stderr, strings.NewReader(""), false, "test")

		e := settingslua.New()
		defer e.Close()
		require.NoError(t, e.L.DoString(providerScript))

		// sort_by=votes compares sources by name, which must not affect providers.
		native := NewSourceQueryBuilder(mockAUR, logger, "votes", parser.ModeAny, "", bottomUp, false, true)
		native.Execute(t.Context(), mockDB, []string{"yay"})

		qb := NewSourceQueryBuilder(mockAUR, logger, "votes", parser.ModeAny, "", bottomUp, false, true)
		qb.SetLua(e)
		qb.Execute(t.Context(), mockDB, []string{"yay"})

		want := append(resultRefs(native.results), "brew/yay", "brew/tap/yay", "apt/yay")
		if bottomUp {
			want = append([]string{"apt/yay", "brew/tap/yay", "brew/yay"}, resultRefs(native.results)...)
		}
		assert.Equal(t, want, resultRefs(qb.results))
		assert.Contains(t, stderr.String(), "offline")

		first := native.Len() + 1
		include, exclude, _, otherExclude := intrange.ParseNumberMenu(fmt.Sprintf("%d-%d", first, first+1))
		targets, err := qb.GetTargets(include, exclude, otherExclude)
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"brew/yay", "brew/tap/yay"}, targets)

		stdout.Reset()
		require.NoError(t, qb.Results(mockDB, Detailed))
		assert.Contains(t, stdout.String(), "exact match")
	}
}

func TestSourceQueryBuilderSkipsProviders(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		mode  parser.TargetMode
		terms []string
		skip  bool
	}{
		"aur only":  {mode: parser.ModeAUR, terms: []string{"yay"}},
		"repo only": {mode: parser.ModeRepo, terms: []string{"yay"}},
		"no terms":  {mode: parser.ModeAny},
		"quiet":     {mode: parser.ModeAny, terms: []string{"yay"}, skip: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			e := settingslua.New()
			defer e.Close()
			require.NoError(t, e.L.DoString(providerScript))

			qb := &SourceQueryBuilder{
				lua: e, targetMode: tt.mode,
				logger: text.NewLogger(io.Discard, io.Discard, strings.NewReader(""), false, "test"),
			}
			if tt.skip {
				qb.SkipProviders()
			}

			assert.Empty(t, qb.addProviderResults(t.Context(), nil, tt.terms))
		})
	}
}
