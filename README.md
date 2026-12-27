# conf

Centralized desktop configuration CLI in Go with extensible **Factory + Registry** backend auto-detection.

## Architecture

- **Generic Factory + Registry** (`internal/registry`): `Registry[T]` and `Factory[T]{Name, Priority, Probe, New}` with `Detect(override)` and `Inspect(override)`.
- Resolution order: `--backend` flag > `[backends]` in `~/.config/conf/config.toml` > highest-priority factory whose `Probe()` returns `OK`.
- Built with standard Go CLI libraries:
  - [`spf13/cobra`](https://github.com/spf13/cobra) — command tree, flags, help, and shell completion (`conf completion bash|zsh|fish`).
  - [`spf13/viper`](https://github.com/spf13/viper) — TOML/YAML/JSON config loading and `CONF_*` environment variable overrides.
  - [`charmbracelet/lipgloss`](https://github.com/charmbracelet/lipgloss) + [`muesli/termenv`](https://github.com/muesli/termenv) — TTY-aware color profiles (`truecolor`, `ansi256`, `ansi16`, plain text).
- Explicit backend registration lives in `internal/app/app.go` (no hidden `init()` side effects).

## Usage

```sh
conf doctor                          # check which system tools conf detected
conf config init                     # create ~/.config/conf/config.toml template

conf audio status                    # current volume, mute, output device
conf audio volume get                # read volume (alias: vol)
conf audio volume set +5%            # adjust volume
conf audio mute toggle               # get/on/off/toggle mute
conf audio output list               # list speakers and headphones (alias: sink)
conf audio output get                # show default speaker/headphone output
conf audio output set headset        # switch speaker/headphone output
conf audio input list                # list microphones (alias: source)
conf audio input get                 # show default microphone input
conf audio input set mic             # switch microphone input

conf display status                  # monitors, profile, screen sleep, brightness
conf display monitor list            # list monitors (alias: output)
conf display profile list            # list saved monitor profiles
conf display profile apply desk      # apply a saved monitor profile
conf display sleep toggle            # get/on/off/toggle screen sleep (alias: dpms)
conf display screensaver toggle      # get/on/off/toggle screensaver
conf display brightness get          # read screen brightness
conf display brightness set +10%     # adjust screen brightness

conf input device list               # list input devices
conf input device get touchpad "Tapping Enabled"
conf input device set touchpad "Tapping Enabled" on
conf input device toggle touchpad "Tapping Enabled"
conf input touchpad toggle           # get/on/off/toggle touchpad
conf input keyboard status           # active layout, variant, and options (alias: get)
conf input keyboard layout set us    # set keyboard layout (or `get` to read)
conf input keyboard options set ctrl:nocaps

conf power status                    # active and available power profiles
conf power profile list              # list available power profiles
conf power profile get               # active power profile (or `set <name>`)
conf net status                      # active network connections (alias: network)
conf bluetooth power toggle          # get/on/off/toggle Bluetooth (alias: bt)
conf notify pause toggle             # get/on/off/toggle pause (aliases: paused, dnd)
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
