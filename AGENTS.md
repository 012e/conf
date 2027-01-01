# AGENTS.md

`conf` is a Go (1.27) desktop configuration CLI using Cobra, Viper, Lipgloss, and a generic Factory + Registry backend pattern.

## Structure

- `main.go` — CLI entrypoint (`app.Run`).
- `internal/app/` — composition root (`app.go` registers all backends explicitly; no `init()` side effects).
- `internal/domain/` — pure capability interfaces and types.
- `internal/registry/` — generic `Registry[T]` / `Factory[T]` (`--backend` > `config.toml` > highest-priority passing `Probe()`).
- `internal/backends/<domain>/` — backend implementations; run external commands via `execx.Runner` (not `os/exec`) so probes/commands stay testable and bounded by `execx.DefaultTimeout`.
- `internal/tools/<tool>/` — reusable wrappers for external CLIs used by several backends (`gsettings`, `kconfig`, `xfconf`, `busctl`, `cosmicconfig`, `dde`, `inifile`, `lxqtpower`, `xscreensaver`), plus `idleservice` and `screenlock`, which run idle tools and lockers as systemd user services on window managers. Use them instead of running those tools directly; add a wrapper when a second backend needs the same tool.
- `internal/desktop/` — session detection shared by `Probe()` functions (desktop name, Plasma version, compositor, X11, Wayland).
- `internal/fsx/` — atomic file writes.
- `docs/desktop-support.md`, `docs/implementation-notes.md` — what works on each desktop, and each backend's quirks. Update both when changing a desktop backend.
- `internal/cli/<group>/` — Cobra command groups sharing helpers in `internal/cli/` (`Env`, `NewBoolSwitchCmd`, `AddBackendFlag`, `AllowNegativeArgs`, `EmitJSON`, `NonNilSlice`).
- `internal/tui/` — interactive Bubble Tea shell (`tab.go`, `shell.go`, `layoutcanvas/`, `tabs/<name>/`).
- `internal/config/`, `internal/term/`, `internal/execx/` — Viper config (`CONF_*` env overrides), TTY-aware Lipgloss palettes, command runner.
- `tests/testkit/` — shared test helpers for binary execution, env isolation, JSON assertions, doctor lookups, polling, and PTY/vt10x TUI tests.
- `tests/integration/` — hermetic binary/PTY/dbusmock integration tests (`just integration`).
- `tests/e2e/` — `//go:build e2e` tests, run on GitHub Actions only: in Docker (`Dockerfile.e2e`, `run.py`) and in KVM desktop VMs (`run-desktop.py`). Tests that do not depend on the desktop run in Docker, or once on the system VM (`requireSystemVM`); the desktop VMs run the shared settings tests and each desktop's own.
- **New E2E desktop**: add its image and entry to `tests/e2e/vm/desktops.py` (CI builds its matrix from it), then a `tests/e2e/desktop_<name>_test.go` with its `desktopSpec` and one line in `desktopSpecs` (`desktops_test.go`).

## Conventions

- **Version control**: use the GitButler CLI (`but`) for all git write operations (commit, branch, push, pull, stash, etc.) instead of `git` write commands.
- **New backend**: implement the `internal/domain` interface in `internal/backends/<domain>/`, export a `registry.Factory` with `Priority` and `Probe()` (return `registry.OtherDesktop` on other desktops), register it in `internal/app/app.go`, and add the package to `arch-go.yml` if creating a new package under `internal/backends/`.
- **New domain**: also update `knownDomains` in `internal/config/config.go`, `Env` + `Registries()` in `internal/cli/env.go`, `NewRootCmd()` in `internal/app/app.go`, and `arch-go.yml` (for the new backend and CLI packages).
- **New TUI tab**: implement `tui.Tab` in `internal/tui/tabs/<name>/`, register it in `buildTUITabs` in `internal/app/tui_cmd.go`, and add the tab package to `arch-go.yml`.
- **CLI flags & output**:
  - Scope `--backend` to the command/subgroup owning the registry (e.g. `display brightness`, `power battery`).
  - Use `cli.AllowNegativeArgs` on commands accepting negative values like `-5%`.
  - Support `--json` via `Env.EmitJSON`, wrap slices with `cli.NonNilSlice` (avoid `null`), and keep stdout clean in JSON mode.
  - Exit codes: `0` ok, `1` runtime error, `2` usage / unknown-backend error.

## Commands

- All checks: `just check` (unit tests, lint, tidy check)
- Unit tests: `just test` (`go test -race -count=1 ./...`)
- Architecture checks: `just arch` (`go tool arch-go`)
- Lint: `golangci-lint run` (CI uses v2.16) and `go mod tidy -diff`
- E2E tests: `docker build -f Dockerfile.e2e -t conf-e2e . && docker run --rm conf-e2e`
