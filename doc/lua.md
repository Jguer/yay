# Lua configuration (`init.lua`)

yay can optionally load a Lua configuration file, `init.lua`. `init.lua` overlays whatever is in `config.json`, and any command-line flag you pass still wins over `init.lua`.

yay uses the [Lua 5.1 interpreter](https://www.lua.org/manual/5.1/) to run `init.lua`. The Lua standard library is available.

## Location

`init.lua` is looked up, in order:

1. `$XDG_CONFIG_HOME/yay/init.lua`
2. `$HOME/.config/yay/init.lua`

[Example init.lua](./init.lua)

## Editor support

<p class="api-since">Available from yay v13.1.0</p>

yay ships a [lua-language-server](https://luals.github.io/) type definition file
at [`meta/yay.d.lua`](../meta/yay.d.lua). It declares the `yay` global,
every `yay.opt` field, and all autocmd event payloads so your editor can provide
completion, hover documentation, and catch typos such as unknown option names or
misspelled event fields.

### Setup

Point lua-language-server at the `meta/` directory via `workspace.library` in
your [configuration file](https://luals.github.io/wiki/configuration/).
With a `.luarc.json` in your project root, next to `init.lua`:

```json
{
  "runtime": { "version": "Lua 5.1" },
  "workspace": {
    "library": ["/usr/share/yay/meta"]
  }
}
```

Replace `/usr/share/yay/meta` with the path to the `meta/` directory in your
local yay checkout or installation. The runtime version should be `Lua 5.1`
because yay runs `init.lua` through the [gopher-lua](https://github.com/yuin/gopher-lua) Lua 5.1 interpreter.

lua-language-server is available for [VS Code](https://marketplace.visualstudio.com/items?itemName=sumneko.lua), [Neovim](https://luals.github.io/#neovim-install), [JetBrains](https://plugins.jetbrains.com/plugin/22315-sumnekolua), and [other editors](https://luals.github.io/#other-install) that support the Language Server Protocol.

## Setting options with `yay.opt`

<p class="api-since">Available from yay v13.0.0</p>

Assign to keys on the `yay.opt` table using the exact option names shown
below.

```lua
yay.opt.bottom_up = false
yay.opt.clean_after = true
yay.opt.sort_by = "votes"
yay.opt.request_split_n = 150
yay.opt.editor = os.getenv("EDITOR") or "vi"
```

Unknown keys and values of the wrong type are treated as errors. yay aborts
startup and reports the offending keys/values so misconfigurations fail fast.

### Available options

**Strings**

`aururl`, `aurrpcurl`, `build_dir`, `editor`, `editor_flags`, `pager`, `makepkg_bin`,
`makepkg_conf`, `pacman_bin`, `pacman_conf`, `redownload`, `rebuild`, `git_bin`,
`gpg_bin`, `gpg_flags`, `mflags`, `sort_by`, `search_by`, `git_flags`,
`remove_make`, `sudo_bin`, `sudo_flags`

**Strings (Available from yay v13.0.1)**

`answer_clean`, `answer_diff`, `answer_edit`

**Integers**

`request_split_n`, `completion_refresh_time`, `max_concurrent_downloads`

**Booleans**

`bottom_up`, `sudo_loop`, `devel`, `clean_after`, `keep_src`, `provides`,
`pgp_fetch`, `clean_menu`, `diff_menu`, `edit_menu`, `combined_upgrade`,
`use_ask`, `batch_install`, `single_line_results`, `separate_sources`, `debug`,
`rpc`, `double_confirm`

A ready-to-copy example
lives at [`doc/init.lua`](init.lua).

## PKGBUILD repositories with `yay.opt.pkgbuild_repos`

A PKGBUILD repository is a directory of PKGBUILDs, local or served over git.
Packages found in one **take priority over the AUR**, both as targets and as
dependencies, so a repository can mask an AUR package with a custom build.
Installed packages owned by a repository are upgraded from it on `yay -Syu`
(or `yay -Sua`), and `yay -Si` shows them. Use `repo/pkg`, for example
`yay -S yay-pkgbuild/foo`, to name a repository explicitly. Earlier
repositories (by name) mask later ones. PKGBUILD repositories are configured
only through `init.lua`.

Assign a table keyed by repository name. Each entry has a `url` and an optional
`depth`:

```lua
yay.opt.pkgbuild_repos = {
  ["yay-pkgbuild"] = {
    url = "https://github.com/Jguer/yay-PKGBUILD",
    depth = 3,
  },
  -- A local git repository:
  ["local-git"] = { url = "git+file:///srv/pkgbuild-repo" },
  -- A plain local directory, used in place with no clone or refresh:
  ["scratch"] = { url = "file:///home/user/pkgbuilds" },
}
```

### `url`

The repository location, following the makepkg source convention. The scheme
decides how yay treats it:

- `https://`, `ssh://`, scp-style `user@host:path`, `git+file:///…`, and
  absolute paths ending in `.git` are cloned into `<BuildDir>/.pkgbuild-repos`.
  The clone is created on first use and pulled on `yay -Sy`, so routine
  installs work offline. If the pull fails, yay warns and keeps using the
  existing clone. If a repository's `url` changes, the clone is repointed on
  the next refresh.
- `file:///…` and other absolute paths are scanned in place, with no clone and
  no refresh.

`http://` and `git://` are rejected because they are unauthenticated, and a
repository's PKGBUILDs run at build time. Relative paths are rejected so a
repository never depends on the directory yay is run from.

### `depth`

How many directory levels below the repository root yay scans for PKGBUILDs.
Defaults to `3`. Hidden directories are skipped. Each package directory needs a
`PKGBUILD` and a committed `.SRCINFO`. yay never generates `.SRCINFO` while
indexing, because that would execute the PKGBUILD. A directory whose `.SRCINFO`
is missing or unparseable is skipped with a warning.

### Build directories

Packages build in place in the repository's package directories, so `makepkg`
writes `src/`, `pkg/` and the built packages there. These directories are left
out of the clean and diff menus and `CleanAfter`, because they may be your own
checkout and those run `git reset --hard` and `git clean`. Clean them through
the repository's own workflow.

## Package providers with `yay.register_provider`

<p class="api-since">Available from yay v13.1.0</p>

A provider plugs another package manager, such as flatpak or Homebrew, into
yay's search, info, install and upgrade commands. yay ships none by default.

```lua
yay.register_provider("brew", {
  -- Optional. terms is the list of search words. Return a list of results.
  search = function(terms)
    return {
      { name = "firefox", version = "128.0", description = "Web browser" },
    }
  end,

  -- Optional. Print package details; yay shows the output as is.
  info = function(names)
    yay.run({ "brew", "info", unpack(names) })
  end,

  -- names are result names, or what the user typed after "brew/".
  install = function(names, opts)
    yay.run({ "brew", "install", unpack(names) })
  end,

  -- Optional, together with update. Return the pending updates.
  outdated = function()
    return {
      { name = "firefox", local_version = "127.0", version = "128.0" },
    }
  end,

  -- names are the updates left after exclusions. It is never empty.
  update = function(names, opts)
    yay.run({ "brew", "upgrade", unpack(names) })
  end,
})
```

`opts.noconfirm` is `true` when yay runs with `--noconfirm`. `install` may be
left out only by a provider that has nothing but `outdated` and `update`, with or without `info`.

In both result lists, `name` is required and must be the identifier `info`,
`install` and `update` expect. The other fields are optional strings.

Provider names start with a lowercase letter, followed by lowercase letters,
digits, `.`, `_` or `-`. They cannot be `aur` or match a pacman or PKGBUILD
repository.

### What each command does

| Command | Providers |
|---|---|
| `yay foo`, `yay -Ss foo` | Searched. Results are listed after the repositories and the AUR, in registration order. |
| `yay -Si foo brew/bar` | Shows `foo` natively, then `bar` with `brew`. An error does not hide the other packages. |
| `yay -S brew/foo` | Installs `foo` with `brew` only. |
| `yay -S foo brew/bar` | Installs `foo` natively, then `bar` with `brew`. Stops at the first error. |
| `yay`, `yay -Syu`, `yay -Su` | Lists `outdated` packages in the upgrade menu, runs the native upgrade, then each `update`. |

Providers are skipped with `--aur`, `--repo` and `--downloadonly`, and by
`yay -Ssq`, whose bare names could not be traced back to a provider.

Provider updates are at the top of the upgrade menu and can be excluded by
number or by provider name. The package manager may still update an excluded
package if one you kept depends on it. If `outdated` fails, that provider is not
updated.

Upgrades are not a single transaction. A failing `update` does not stop the
next provider, and neither do AUR packages that fail to build. If the native
upgrade stops for any other reason, including you declining it, no provider
runs. yay exits with an error if anything failed.

A failed search is reported and the other results are still shown. Each
`search` and `outdated` is stopped after 30 seconds.

`-R` and `-Q` (including `-Qu`) do not know about providers. Use the package
manager's own commands for those. `yay -Si foo` without a prefix also only looks
in the repositories and the AUR.

### Running commands

Both functions take a list of strings and do not use a shell, so search terms
need no quoting. They are available in provider callbacks and hooks, but not
while `init.lua` is loading.

- `yay.run(argv)` runs a command attached to the terminal and raises an error if
  it fails.
- `yay.capture(argv)` returns the command's trimmed standard output and its exit
  code. It raises an error only if the command cannot be run.

## Logging with `yay.log`

<p class="api-since">Available from yay v13.0.0</p>

Lua config and hooks can write through yay's normal logger:

```lua
yay.log.debug("build dir:", yay.opt.build_dir)
yay.log.info("loaded init.lua")
yay.log.warn("skipping", "pkgname")
yay.log.error("policy check failed")
```

`debug` only prints when debug logging is enabled. `error` logs an error-level
message and does not stop execution; use `yay.abort("message")` for controlled
hook stops.

## Requiring modules with `require()`

<p class="api-since">Available from yay v13.0.1</p>

`init.lua` can pull in other Lua files with the standard `require()`
function. yay prepends the directory that contains `init.lua` to
`package.path`, so modules resolve relative to your yay config directory
rather than the directory you run yay from.

Given this layout:

```
$XDG_CONFIG_HOME/yay/
  init.lua
  hooks/
    maintainer_change.lua
```

`init.lua` can do:

```lua
require("hooks.maintainer_change")
```

`require("name")` looks up, in order:

1. `<config_dir>/name.lua`
2. `<config_dir>/name/init.lua`

Dotted module names map onto the filesystem, so
`require("hooks.maintainer_change")` loads
`<config_dir>/hooks/maintainer_change.lua`. This lets you split hooks and
helpers across multiple files and keep `init.lua` small.

Required modules run in the same Lua state as `init.lua`, so anything they
register through `yay.create_autocmd` or assign to `yay.opt` takes effect just
as if it were written inline.

## Upgrade selection hooks

<p class="api-since">Available from yay v13.0.0</p>

`UpgradeSelect` runs during `yay -Syu` after yay has built and sorted the
upgrade graph, and before the native "Packages to exclude" menu is printed.
The hook can return package names to exclude. By default, yay still shows the
native menu after applying hook exclusions.

```lua
yay.create_autocmd("UpgradeSelect", {
  desc = "skip recently modified AUR upgrades",
  callback = function(event)
    local exclude = {}
    local recent_cutoff = os.time() - (3 * 24 * 60 * 60)
    for _, pkg in ipairs(event.data.upgrades) do
      if pkg.repository == "aur" and pkg.last_modified >= recent_cutoff then
        yay.log.debug("pre-excluding recently modified AUR package:", pkg.name)
        table.insert(exclude, pkg.name)
      end
    end

    return { exclude = exclude, skip_menu = false }
  end,
})
```

Multiple `UpgradeSelect` hooks run in registration order. Their `exclude`
lists are unioned. If any hook returns `skip_menu = true`, yay applies all hook
exclusions and skips the native menu. With `skip_menu = false` or no return
value, hook exclusions are applied first and then the native menu is shown.

More examples: [`doc/examples/recently_modified.lua`](https://github.com/Jguer/yay/blob/next/doc/examples/recently_modified.lua)
(pre-exclude recently modified AUR upgrades) and
[`doc/examples/maintainer_change.lua`](https://github.com/Jguer/yay/blob/next/doc/examples/maintainer_change.lua) (warn on
AUR maintainer changes).

Returned exclusions must name packages from `event.data.upgrades`. Unknown
names are treated as hook errors so typos do not silently upgrade the wrong
package. Pulled dependencies are visible in `event.data.pulled_dependencies`,
but they are removed only when pruning an excluded upgrade candidate requires
it. Provider packages have the provider name as `repository`; exclude them as
`"repository/name"`, for example `"brew/firefox"`.

### UpgradeSelect event

The callback receives this table:

```lua
{
  event = "UpgradeSelect",
  data = {
    upgrades = {
      {
        id = 3,
        name = "pkgname",
        base = "pkgbase",
        repository = "aur",
        local_version = "1.2.3-3",
        remote_version = "1.2.3-4",
        reason = "explicit",
        last_modified = 1700000000,
        maintainer = "username",
      },
    },
    pulled_dependencies = {
      {
        id = 0,
        name = "depname",
        base = "",
        repository = "core",
        local_version = "",
        remote_version = "1.0-1",
        reason = "dependency",
        last_modified = 0,
        maintainer = "",
      },
    },
  },
}
```

For selectable `data.upgrades` entries, `id` matches the number shown in the
native menu. `pulled_dependencies` entries are shown separately by yay and use
`id = 0` because they are not directly selectable.

## AUR pre-install hooks

<p class="api-since">Available from yay v13.0.0</p>

`init.lua` can register hooks with a small autocmd API:

```lua
yay.create_autocmd("AURPreInstall", {
  desc = "inspect or modify AUR package files",
  callback = function(event)
    -- event.match is the package base.
    -- event.data has package metadata and local file paths.
  end,
})
```

`AURPreInstall` runs once per AUR package base, in sorted package-base order,
after the AUR PKGBUILD repositories are downloaded and merged. It runs before
the clean, diff, and edit menus, and before source downloads or builds.

Use `yay.abort("message")` for controlled policy stops without a Lua
traceback. If a callback raises a Lua error, yay aborts the install before
build work starts and includes the Lua traceback for debugging.

Changing fields in the Lua `event` table does not change yay's internal
package state. Hooks can still edit files through Lua's normal `io` and `os`
libraries; later menus and build steps will see those file changes.

### AURPreInstall event

The callback receives this table:

```lua
{
  event = "AURPreInstall",
  match = "pkgbase",
  data = {
    base = "pkgbase",
    dir = "/path/to/build/pkgbase",
    pkgbuild_path = "/path/to/build/pkgbase/PKGBUILD",
    srcinfo_path = "/path/to/build/pkgbase/.SRCINFO",
    pkgbuild = "...PKGBUILD contents...",
    version = "1:1.2.3-4",
    last_modified = 1700000000,
    installed = true,
    packages = {
      {
        name = "pkgname",
        version = "1:1.2.3-4",
        local_version = "1:1.2.3-3",
        reason = "explicit",
        upgrade = true,
        devel = false,
      },
    },
    srcinfo = {
      pkgbase = "pkgbase",
      pkgver = "1.2.3",
      pkgrel = "4",
      epoch = "1",
      version = "1:1.2.3-4",
      pkgdesc = "description",
      url = "https://example.invalid",
      arch = { "x86_64" },
      license = { "MIT" },
      depends = { "glibc" },
      makedepends = { "go" },
      checkdepends = { "bats" },
      optdepends = { "pkg: optional feature" },
      provides = { "virtual-pkg" },
      conflicts = { "old-pkg" },
      replaces = { "older-pkg" },
    },
  },
}
```

`data.packages` contains the target packages for that base. Split packages are
listed separately. `reason` is one of `explicit`, `dependency`,
`make_dependency`, `check_dependency`, or `unknown`.

### Example

```lua
yay.create_autocmd("AURPreInstall", {
  desc = "block forbidden sources and patch a PKGBUILD",
  callback = function(event)
    if event.data.pkgbuild:match("forbidden.example") then
      yay.log.warn(event.match .. ": forbidden source URL")
      yay.abort(event.match .. ": forbidden source URL")
    end

    if event.match == "demo-pkg" then
      local path = event.data.pkgbuild_path
      local f = assert(io.open(path, "r"))
      local body = f:read("*a")
      f:close()

      body = body:gsub("options=%('strip'%)", "options=('!strip')")

      f = assert(io.open(path, "w"))
      f:write(body)
      f:close()
    end
  end,
})
```

## AUR post-download hooks

<p class="api-since">Available from yay v13.0.0</p>

`AURPostDownload` runs once per AUR package base, in sorted package-base order,
after yay runs `makepkg --verifysource` for package sources and before
compatibility checks, PGP key import prompts, builds, or package installs.

Use `yay.abort("message")` to stop the operation without a Lua traceback.
`AURPostDownload` receives the same payload shape as `AURPreInstall`; only the
`event` value differs.

### AURPostDownload event

The callback receives this table:

```lua
{
  event = "AURPostDownload",
  match = "pkgbase",
  data = {
    base = "pkgbase",
    dir = "/path/to/build/pkgbase",
    pkgbuild_path = "/path/to/build/pkgbase/PKGBUILD",
    srcinfo_path = "/path/to/build/pkgbase/.SRCINFO",
    pkgbuild = "...PKGBUILD contents...",
    version = "1:1.2.3-4",
    last_modified = 1700000000,
    installed = true,
    packages = { ... },
    srcinfo = { ... },
  },
}
```

### Example

```lua
yay.create_autocmd("AURPostDownload", {
  desc = "block forbidden source URLs after download",
  callback = function(event)
    if event.data.pkgbuild:match("forbidden.example") then
      yay.abort(event.match .. ": forbidden source URL")
    end
  end,
})
```

## Post-install hooks

<p class="api-since">Available from yay v13.0.0</p>

`PostInstall` fires once after a successful install/upgrade transaction, before
yay exits. It is skipped when `--downloadonly` (`-w`) is used. Because the
installation is already complete when the callback runs, calling `yay.abort`
logs the message but cannot roll back anything.

### PostInstall event

```lua
{
  event = "PostInstall",
  data = {
    packages = {
      {
        name          = "pkgname",
        version       = "1.2.3-1",    -- resolved version
        local_version = "1.0.0-1",    -- previously installed ("" if not installed)
        source        = "aur",        -- "aur" | "sync" | "local" | "srcinfo" | "pkgbuild_repo" | "missing"
        reason        = "explicit",   -- "explicit" | "dependency" | "make_dependency" | "check_dependency" | "unknown"
      },
      -- one entry per package yay resolved; sorted alphabetically
    },
  },
}
```

The `packages` array covers every node yay resolved into the transaction (all
sources, all topo layers). Transitive repo dependencies pulled in by pacman
but not explicitly tracked by yay are **not** included. The callback is
fire-and-forget: no return value is read.

More examples: [`doc/examples/install_log.lua`](https://github.com/Jguer/yay/blob/next/doc/examples/install_log.lua)
(append every installed/upgraded package to a persistent log file).

### Example

```lua
yay.create_autocmd("PostInstall", {
  desc = "log every package yay installed",
  callback = function(event)
    for _, pkg in ipairs(event.data.packages) do
      yay.log.info(pkg.name .. " " .. pkg.version .. " (" .. pkg.source .. ")")
    end
  end,
})
```

## Search-filter hooks

`SearchFilter` runs during `yay -Ss` and the `yay -S` number menu, after
results are ranked and sorted but before they are displayed. The callback
receives the full ordered result list and may return a filtered or reordered
subset. Returning `nil` (or nothing) leaves the list unchanged.

Multiple `SearchFilter` hooks **chain**: each hook receives the output of the
previous hook. An unknown `(source, name)` pair in the return table is a hard
error; duplicate refs are deduplicated first-wins. Hook errors are logged and
the **unfiltered** results are shown rather than aborting the command.

### SearchFilter event

<p class="api-since">Available from yay v13.0.0</p>

```lua
{
  event = "SearchFilter",
  data = {
    results = {
      {
        source          = "aur",      -- "aur", the pacman DB name (e.g. "core", "extra") or a provider name
        name            = "pkgname",
        description     = "A useful package",
        base            = "pkgbase",  -- "" for provider results
        votes           = 123,        -- -1 unless from the AUR
        popularity      = 1.23,       -- -1 unless from the AUR
        first_submitted = 1700000000, -- -1 unless from the AUR
        last_modified   = 1700000001, -- -1 unless from the AUR
      },
      -- …
    },
  },
}
```

The callback must return `nil` or an array of `{source=, name=}` tables. Every
`(source, name)` pair must exist in the input; unknown pairs are an error.

More examples: [`doc/examples/hide_first_submitted.lua`](https://github.com/Jguer/yay/blob/next/doc/examples/hide_first_submitted.lua)
(hide AUR packages submitted in the last 14 days).

### Example

```lua
yay.create_autocmd("SearchFilter", {
  desc = "show only AUR results",
  callback = function(event)
    local out = {}
    for _, r in ipairs(event.data.results) do
      if r.source == "aur" then
        out[#out + 1] = { source = r.source, name = r.name }
      end
    end
    return out
  end,
})
```

## Render hooks

`RenderAUR` and `RenderSync` fire once per result row during `yay -Ss` and
the `yay <pkg>` number menu, after results are ranked, sorted, and (optionally)
filtered. The callback receives per-package metadata and may return a `string`
that fully replaces what yay would print for that row. Returning `nil` (or
nothing) falls back to yay's built-in formatting.

The menu number prefix (magenta index shown in the number menu) is always
prepended by yay itself; the callback controls only the package portion of the
line. `-q`/`--quiet` (minimal verbosity) is unaffected — name-only output
never calls these hooks. Hook errors are logged and that row falls back to
default rendering rather than aborting the command. Provider results
always use the default rendering.

Multiple hooks of the same event **run in registration order**; the **last**
hook that returns a non-`nil` string wins. A later hook returning `nil` does
not undo an earlier hook's string.

More examples: [`doc/examples/single_line.lua`](https://github.com/Jguer/yay/blob/next/doc/examples/single_line.lua)
(reproduces `yay.opt.single_line_results` with colored, single-line AUR and
sync results).

### RenderAUR event

<p class="api-since">Available from yay v13.1.0</p>

```lua
{
  event = "RenderAUR",
  data = {
    name            = "pkgname",
    version         = "1.0-1",
    description     = "A useful package",
    base            = "pkgbase",
    votes           = 42,
    popularity      = 1.23,
    maintainer      = "alice",
    out_of_date     = 0,        -- 0 if current; Unix timestamp if flagged
    first_submitted = 1700000000,
    last_modified   = 1700000001,
    local_version   = "",       -- installed version, or "" when not installed
  },
}
```

### RenderSync event

<p class="api-since">Available from yay v13.1.0</p>

```lua
{
  event = "RenderSync",
  data = {
    repository    = "extra",   -- pacman DB name (e.g. "core", "extra")
    name          = "pkgname",
    description   = "A useful package",
    version       = "2.0-1",
    groups        = {},        -- array of group strings, often empty
    local_version = "",        -- installed version, or "" when not installed
  },
}
```

### Example

```lua
yay.create_autocmd("RenderAUR", {
  desc = "compact AUR search lines",
  callback = function(event)
    local d = event.data
    local tag = d.local_version ~= "" and (" [installed: " .. d.local_version .. "]") or ""
    return string.format("aur/%s %s (+%d)%s\n    %s",
      d.name, d.version, d.votes, tag, d.description)
  end,
})

yay.create_autocmd("RenderSync", {
  desc = "compact sync search lines",
  callback = function(event)
    local d = event.data
    local tag = d.local_version ~= "" and (" [installed: " .. d.local_version .. "]") or ""
    return string.format("%s/%s %s%s\n    %s",
      d.repository, d.name, d.version, tag, d.description)
  end,
})
```
