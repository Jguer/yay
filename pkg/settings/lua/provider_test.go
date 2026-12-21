//go:build !integration

package lua

import (
	"context"
	"errors"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRunner struct {
	shown  [][]string
	stdout string
	err    error
}

func (r *fakeRunner) Show(cmd *exec.Cmd) error {
	r.shown = append(r.shown, cmd.Args)
	return r.err
}

func (r *fakeRunner) Capture(*exec.Cmd) (stdout, stderr string, err error) {
	return r.stdout, "", r.err
}

func newProviderEngine(t *testing.T, runner Runner, script string) *Engine {
	t.Helper()

	e := New()
	t.Cleanup(e.Close)
	require.NoError(t, e.L.DoString(script))
	e.SetRunner(runner)

	return e
}

func TestRegisterProviderRejectsInvalid(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct{ script, wantErr string }{
		"slash in name":           {`yay.register_provider("a/b", { outdated = print, update = print })`, "invalid provider name"},
		"reserved name":           {`yay.register_provider("aur", { outdated = print, update = print })`, "reserved"},
		"unknown key":             {`yay.register_provider("x", { outdated = print, update = print, upgrade = print })`, "unknown provider key"},
		"not a function":          {`yay.register_provider("x", { update = "x" })`, "must be a function"},
		"uppercase name":          {`yay.register_provider("Brew", { outdated = print, update = print })`, "invalid provider name"},
		"update without outdated": {`yay.register_provider("x", { install = print, update = print })`, "must be set together"},
		"outdated without update": {`yay.register_provider("x", { install = print, outdated = print })`, "must be set together"},
		"empty":                   {`yay.register_provider("x", {})`, "install is required"},
		"search without install":  {`yay.register_provider("x", { search = print, outdated = print, update = print })`, "install is required"},
		"duplicate": {
			`yay.register_provider("x", { outdated = print, update = print }) yay.register_provider("x", { outdated = print, update = print })`,
			"duplicate provider name",
		},
		"command while loading": {`yay.run({ "true" })`, "while init.lua is loading"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			e := New()
			defer e.Close()

			require.ErrorContains(t, e.L.DoString(tt.script), tt.wantErr)
		})
	}
}

func TestProviderSearch(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		body    string
		want    []ProviderPackage
		wantErr string
	}{
		"nil":   {body: `return nil`},
		"terms": {body: `return {{ name = table.concat(terms, "+") }}`, want: []ProviderPackage{{Name: "web+browser"}}},
		"all fields in order": {
			body: `return {{ name = "b", version = "1", description = "d" }, { name = "a" }}`,
			want: []ProviderPackage{{Name: "b", Version: "1", Description: "d"}, {Name: "a"}},
		},
		"not a table":      {body: `return "x"`, wantErr: "p: search: must return nil or a table"},
		"missing name":     {body: `return {{ version = "1" }}`, wantErr: "invalid name"},
		"option-like name": {body: `return {{ name = "--force" }}`, wantErr: "invalid name"},
		"wrong field type": {body: `return {{ name = "a", version = 1 }}`, wantErr: "version must be a string"},
		"lua error":        {body: `error("boom")`, wantErr: "boom"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			e := newProviderEngine(t, &fakeRunner{},
				`yay.register_provider("p", { install = print, search = function(terms) `+tt.body+` end })`)

			got, err := e.Provider("p").Search(t.Context(), []string{"web", "browser"})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, append([]ProviderPackage(nil), got...))
		})
	}
}

func TestProviderCommands(t *testing.T) {
	t.Parallel()

	const script = `yay.register_provider("p", {
		install = function(names, opts)
			yay.run({ "p", "install", opts.noconfirm and "-y" or "-i", unpack(names) })
		end,
		outdated = function() return {{ name = "a", local_version = "1", version = "2" }} end,
		update = function(names, opts) yay.run({ "p", "update", tostring(opts.noconfirm), unpack(names) }) end,
		search = function()
			local out, code = yay.capture({ "p", "search" })
			return {{ name = out, version = tostring(code) }}
		end,
	})`

	runner := &fakeRunner{stdout: "found"}
	provider := newProviderEngine(t, runner, script).Provider("p")

	require.NoError(t, provider.Install(t.Context(), []string{"a; b", "c"}, true))
	require.NoError(t, provider.Update(t.Context(), []string{"a", "b"}, false))
	assert.Equal(t, [][]string{{"p", "install", "-y", "a; b", "c"}, {"p", "update", "false", "a", "b"}}, runner.shown)

	outdated, err := provider.Outdated(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []ProviderPackage{{Name: "a", LocalVersion: "1", Version: "2"}}, outdated)

	// A non-zero exit is data for capture and a failure for run.
	runner.err = exec.CommandContext(t.Context(), "sh", "-c", "exit 3").Run()
	pkgs, err := provider.Search(t.Context(), []string{"x"})
	require.NoError(t, err)
	assert.Equal(t, []ProviderPackage{{Name: "found", Version: "3"}}, pkgs)
	require.EqualError(t, provider.Update(t.Context(), []string{"a", "b"}, false), "p: p: exit status 3")

	runner.err = errors.New("not installed")
	_, err = provider.Search(t.Context(), []string{"x"})
	require.EqualError(t, err, "p: p: not installed")
}

func TestProviderReportsInterruptSwallowedByPcall(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	runner := &fakeRunner{err: errors.New("killed")}
	e := newProviderEngine(t, runner, `yay.register_provider("p", {
		outdated = print,
		update = function() pcall(yay.run, { "p" }) end,
	})`)

	require.NoError(t, e.Provider("p").Update(ctx, nil, false))
	cancel()
	require.ErrorIs(t, e.Provider("p").Update(ctx, nil, false), context.Canceled)
}
