# conf

Centralized desktop configuration CLI in Go with extensible **Factory + Registry** backend auto-detection.

## Architecture

- `internal/registry` — generic `Registry[T]` and `Factory[T]{Name, Priority, Probe, New}` with `Detect(override)` and `Inspect(override)`.
- Resolution order: `--backend` flag > `[backends]` in `~/.config/conf/config.toml` > highest-priority factory whose `Probe()` returns `OK`.
- Explicit registration lives in `internal/app/app.go` (no hidden `init()` side effects).
- Zero external dependencies (pure Go stdlib).

## Usage

```sh
conf doctor                          # inspect all domains, priorities, and probe reasons
conf config init                     # create ~/.config/conf/config.toml template

conf audio status                    # default sink, volume, mute
conf audio vol +5%                   # adjust default sink volume
conf audio mute toggle               # toggle mute
conf audio sinks                     # list sinks with node names
conf audio set-sink headset          # switch by alias, node name, or substring

conf display status                  # outputs, profile, DPMS, brightness
conf display dpms toggle             # properly toggles xset +dpms / -dpms
conf display screensaver toggle      # toggles xset s on / off separately
conf display apply desk              # apply autorandr profile
conf display brightness get          # read sysfs backlight

conf input list                      # list xinput devices with dynamic IDs
conf input touchpad toggle           # resolves touchpad & "Device Enabled" by name
conf input device touchpad "Tapping Enabled" toggle
conf input keyboard status

conf power status                    # active power-profiles-daemon profile
conf net status                      # active NetworkManager connections
conf bt status                       # Bluetooth controller power state
conf notify paused toggle            # toggle dunst pause
```

Add `--json` to any command for script/`dwmbar` consumption, or `--backend <name>` to force a specific backend (e.g. `conf --backend pactl audio status`).

## Color output

`conf` automatically selects a color palette when writing to a TTY and falls back to plain text when piped or redirected (or when `NO_COLOR` is set or `TERM=dumb`/`""`):

- `truecolor` — `COLORTERM=truecolor|24bit` or `TERM=*-direct`
- `ansi256` — `TERM=*256color*`, `xterm-ghostty`, `xterm-kitty`, `wezterm`, `alacritty`, `foot`
- `ansi16` — other interactive terminals (`xterm`, `linux`, `screen`, `tmux`, ...)
- Override manually with `--color=auto|always|never` or `--no-color`.

## Adding a new backend

1. Implement the domain interface from `internal/domain` in `internal/backends/<domain>/<name>.go`.
2. Export a `<Name>Factory(r execx.Runner) registry.Factory[domain.<Domain>]` with a `Priority` and `Probe()` returning a clear `OK`/`Fail` reason.
3. Register it in `internal/app/app.go`. `conf doctor` picks it up automatically.
