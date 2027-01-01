# AGENTS.md

`conf` is a Go (1.27) CLI for system services and shared Linux standards, using Cobra, Viper, Lipgloss, and a generic Factory + Registry backend pattern. It covers audio, Bluetooth, Wi-Fi (TUI only), brightness (logind and sysfs), battery, power profiles, default apps and XDG user directories.

## Scope

`conf` does not add settings that belong to a desktop environment or window manager (wallpaper, theme, cursor, monitor layout, idle and lock timeouts, notifications), and has no desktop-specific code. If a desktop overrides a setting itself, `conf` does not configure it.

## Structure

- `main.go` — CLI entrypoint (`app.Run`).
- `internal/app/` — composition root (`app.go` registers all backends explicitly; no `init()` side effects).
- `internal/domain/` — pure capability interfaces and types.
- `internal/registry/` — generic `Registry[T]` / `Factory[T]` (`--backend` > `config.toml` > highest-priority passing `Probe()`).
- `internal/backends/<domain>/` — backend implementations; run external commands via `execx.Runner` (not `os/exec`) so probes/commands stay testable and bounded by `execx.DefaultTimeout`.
- `internal/tools/busctl/`, `internal/dbusx/` — D-Bus access shared by backends.
- `internal/cli/<group>/` — Cobra command groups sharing helpers in `internal/cli/` (`Env`, `NewBoolSwitchCmd`, `AddBackendFlag`, `AllowNegativeArgs`, `MarkMutating`, `EmitJSON`, `NonNilSlice`).
- `internal/tui/` — interactive Bubble Tea shell (`tab.go`, `shell.go`, `tabs/<name>/`).
- `internal/audit/` — log of commands that change settings.
- `internal/pkghint/` — which package to install for a missing tool.
- `internal/config/`, `internal/term/`, `internal/execx/` — Viper config (`CONF_*` env overrides), TTY-aware Lipgloss palettes, command runner.
- `internal/dbusmock/`, `tests/testkit/` — fake D-Bus services and shared test helpers for binary execution, env isolation, JSON assertions, polling, and PTY/vt10x TUI tests.
- `tests/integration/` — hermetic binary/PTY/dbusmock integration tests (`just integration`).
- `tests/e2e/` — `//go:build e2e` tests, run on GitHub Actions only: in Docker (`Dockerfile.e2e`, `run.py`) and in one KVM system VM (`run-vm.py`, image built by `vm/build-image.py`). Tests of real system services (Wi-Fi, power profiles) call `requireSystemVM`; the rest run in Docker and call `skipInVM`.

## Conventions

- **Version control**: use the GitButler CLI (`but`) for all git write operations (commit, branch, push, pull, stash, etc.) instead of `git` write commands.
- **New backend**: implement the `internal/domain` interface in `internal/backends/<domain>/`, export a `registry.Factory` with `Priority` and `Probe()`, register it in `internal/app/app.go`, and add the package to `arch-go.yml` if creating a new package under `internal/backends/`.
- **New domain**: check it is in scope first. Also update `knownDomains` in `internal/config/config.go`, `Env` + `Registries()` in `internal/cli/env.go`, `NewRootCmd()` in `internal/app/app.go`, and `arch-go.yml` (for the new backend and CLI packages).
- **New TUI tab**: implement `tui.Tab` in `internal/tui/tabs/<name>/`, register it in `buildTUITabs` in `internal/app/tui_cmd.go`, and add the tab package to `arch-go.yml`.
- **CLI flags & output**:
  - Scope `--backend` to the command/subgroup owning the registry (e.g. `display brightness`, `power battery`).
  - Use `cli.AllowNegativeArgs` on commands accepting negative values like `-5%`.
  - Mark commands that change settings with `cli.MarkMutating`, so the audit log records them.
  - Support `--json` via `Env.EmitJSON`, wrap slices with `cli.NonNilSlice` (avoid `null`), and keep stdout clean in JSON mode.
  - Exit codes: `0` ok, `1` runtime error, `2` usage / unknown-backend error.

## Commands

- All checks: `just check` (unit tests, lint, ruff, tidy check)
- Unit tests: `just test` (`go test -race -count=1 ./...`)
- Architecture checks: `just arch` (`go tool arch-go`)
- Lint: `golangci-lint run` (CI uses v2.16) and `go mod tidy -diff`
- E2E tests: run on GitHub Actions only.
