package lua

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	glua "github.com/yuin/gopher-lua"
)

// providerQueryTimeout bounds the callbacks yay waits for before showing a menu.
const providerQueryTimeout = 30 * time.Second

// Lowercase and not a number, so the upgrade menu accepts it as a repo name.
var providerNameRe = regexp.MustCompile(`^[a-z][a-z0-9._-]*$`)

// Runner is the subset of exe.Runner behind yay.run and yay.capture.
type Runner interface {
	Capture(cmd *exec.Cmd) (stdout string, stderr string, err error)
	Show(cmd *exec.Cmd) error
}

// Provider is an external package manager registered with yay.register_provider.
type Provider struct {
	Name string

	engine   *Engine
	search   *glua.LFunction
	info     *glua.LFunction
	install  *glua.LFunction
	outdated *glua.LFunction
	update   *glua.LFunction
}

// ProviderPackage is a search result or a pending update. Name is what gets
// passed to install and update.
type ProviderPackage struct {
	Name         string
	Version      string
	LocalVersion string
	Description  string
}

func (e *Engine) SetRunner(runner Runner) {
	e.runner = runner
}

// Providers returns the registered providers in registration order.
func (e *Engine) Providers() []*Provider {
	if e == nil {
		return nil
	}

	return e.providers
}

// Provider returns the provider registered as name, or nil.
func (e *Engine) Provider(name string) *Provider {
	for _, provider := range e.Providers() {
		if provider.Name == name {
			return provider
		}
	}

	return nil
}

func (e *Engine) registerProvider(state *glua.LState) int {
	name := state.CheckString(1)
	callbacks := state.CheckTable(2)

	switch {
	case !providerNameRe.MatchString(name):
		state.ArgError(1, fmt.Sprintf("invalid provider name %q", name))
	case name == "aur":
		state.ArgError(1, `provider name "aur" is reserved`)
	case e.Provider(name) != nil:
		state.ArgError(1, fmt.Sprintf("duplicate provider name %q", name))
	}

	provider := &Provider{Name: name, engine: e}

	callbacks.ForEach(func(key, value glua.LValue) {
		fn, ok := value.(*glua.LFunction)
		if !ok {
			state.ArgError(2, fmt.Sprintf("%s must be a function", key))
		}

		switch key.String() {
		case "search":
			provider.search = fn
		case "info":
			provider.info = fn
		case "install":
			provider.install = fn
		case "outdated":
			provider.outdated = fn
		case "update":
			provider.update = fn
		default:
			state.ArgError(2, fmt.Sprintf("unknown provider key %q", key))
		}
	})

	if (provider.outdated == nil) != (provider.update == nil) {
		state.ArgError(2, "outdated and update must be set together")
	}

	if provider.install == nil && (provider.search != nil || provider.update == nil) {
		state.ArgError(2, "install is required unless the provider only updates")
	}

	e.providers = append(e.providers, provider)

	return 0
}

func (p *Provider) CanInstall() bool {
	return p.install != nil
}

// Search returns nothing when the provider has no search callback.
func (p *Provider) Search(ctx context.Context, terms []string) ([]ProviderPackage, error) {
	if p.search == nil {
		return nil, nil
	}

	return p.query(ctx, "search", p.search, p.engine.stringArray(terms))
}

func (p *Provider) CanInfo() bool {
	return p.info != nil
}

// Info prints package details to the terminal.
func (p *Provider) Info(ctx context.Context, names []string) error {
	_, err := p.call(ctx, p.info, p.engine.stringArray(names))

	return err
}

// CanUpdate reports whether the provider has outdated and update callbacks.
func (p *Provider) CanUpdate() bool {
	return p.update != nil
}

func (p *Provider) Outdated(ctx context.Context) ([]ProviderPackage, error) {
	return p.query(ctx, "outdated", p.outdated)
}

func (p *Provider) Install(ctx context.Context, names []string, noConfirm bool) error {
	_, err := p.call(ctx, p.install, p.engine.stringArray(names), p.engine.providerOpts(noConfirm))

	return err
}

func (p *Provider) Update(ctx context.Context, names []string, noConfirm bool) error {
	_, err := p.call(ctx, p.update, p.engine.stringArray(names), p.engine.providerOpts(noConfirm))

	return err
}

func (p *Provider) query(ctx context.Context, callback string,
	fn *glua.LFunction, args ...glua.LValue,
) ([]ProviderPackage, error) {
	ctx, cancel := context.WithTimeout(ctx, providerQueryTimeout)
	defer cancel()

	value, err := p.call(ctx, fn, args...)
	if err != nil {
		return nil, err
	}

	pkgs, err := parseProviderPackages(value)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", p.Name, callback, err)
	}

	return pkgs, nil
}

func (p *Provider) call(ctx context.Context, fn *glua.LFunction, args ...glua.LValue) (glua.LValue, error) {
	state := p.engine.L

	state.SetContext(ctx)
	defer state.RemoveContext()

	err := state.CallByParam(glua.P{Fn: fn, NRet: 1, Protect: true}, args...)
	// A callback can swallow the interruption with pcall, so check it regardless of err.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("%s: %w", p.Name, ctxErr)
	}

	if err != nil {
		return nil, fmt.Errorf("%s: %w", p.Name, wrapLuaErr(err))
	}

	value := state.Get(-1)
	state.Pop(1)

	return value, nil
}

func (e *Engine) providerOpts(noConfirm bool) *glua.LTable {
	opts := e.L.NewTable()
	opts.RawSetString("noconfirm", glua.LBool(noConfirm))

	return opts
}

func parseProviderPackages(value glua.LValue) ([]ProviderPackage, error) {
	if value == glua.LNil {
		return nil, nil
	}

	tbl, ok := value.(*glua.LTable)
	if !ok {
		return nil, fmt.Errorf("must return nil or a table, got %s", value.Type())
	}

	pkgs := make([]ProviderPackage, 0, tbl.Len())

	for i := 1; i <= tbl.Len(); i++ {
		entry, ok := tbl.RawGetInt(i).(*glua.LTable)
		if !ok {
			return nil, fmt.Errorf("result %d must be a table", i)
		}

		var pkg ProviderPackage

		for key, field := range map[string]*string{
			"name": &pkg.Name, "version": &pkg.Version,
			"local_version": &pkg.LocalVersion, "description": &pkg.Description,
		} {
			switch val := entry.RawGetString(key).(type) {
			case glua.LString:
				*field = string(val)
			case *glua.LNilType:
			default:
				return nil, fmt.Errorf("result %d: %s must be a string", i, key)
			}
		}

		// Names come from remote metadata and end up in a command's argv.
		if pkg.Name == "" || strings.HasPrefix(pkg.Name, "-") {
			return nil, fmt.Errorf("result %d: invalid name %q", i, pkg.Name)
		}

		pkgs = append(pkgs, pkg)
	}

	return pkgs, nil
}

// luaRun implements yay.run(argv): attached to the terminal, raises on failure.
func (e *Engine) luaRun(state *glua.LState) int {
	cmd := e.luaCommand(state)
	if err := e.runner.Show(cmd); err != nil {
		state.Error(abortError(fmt.Sprintf("%s: %s", cmd.Args[0], err)), 0)
	}

	return 0
}

// luaCapture implements yay.capture(argv): returns stdout and the exit code,
// and raises only when the command could not run to completion.
func (e *Engine) luaCapture(state *glua.LState) int {
	cmd := e.luaCommand(state)
	// Don't let a grandchild holding stdout outlive the query timeout.
	cmd.WaitDelay = time.Second

	exitCode := 0

	stdout, _, err := e.runner.Capture(cmd)
	if err != nil {
		exitErr := &exec.ExitError{}
		if !errors.As(err, &exitErr) || !exitErr.Exited() {
			state.Error(abortError(fmt.Sprintf("%s: %s", cmd.Args[0], err)), 0)
		}

		exitCode = exitErr.ExitCode()
	}

	state.Push(glua.LString(stdout))
	state.Push(glua.LNumber(exitCode))

	return 2
}

func (e *Engine) luaCommand(state *glua.LState) *exec.Cmd {
	tbl := state.CheckTable(1)
	if e.runner == nil {
		state.RaiseError("commands cannot run while init.lua is loading")
	}

	argv := make([]string, 0, tbl.Len())

	for i := 1; i <= tbl.Len(); i++ {
		arg, ok := tbl.RawGetInt(i).(glua.LString)
		if !ok {
			state.ArgError(1, "command arguments must be strings")
		}

		argv = append(argv, string(arg))
	}

	if len(argv) == 0 {
		state.ArgError(1, "command must not be empty")
	}

	ctx := state.Context()
	if ctx == nil { // called from an autocmd
		ctx = context.Background()
	}

	return exec.CommandContext(ctx, argv[0], argv[1:]...)
}
