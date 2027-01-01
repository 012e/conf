# conf

Centralized desktop configuration CLI in Go with extensible **Factory + Registry** backend auto-detection.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/012e/conf/main/install.sh | sh
```

Optional environment variables:

```sh
VERSION=v0.2.0 INSTALL_DIR=~/.local/bin \
  curl -fsSL https://raw.githubusercontent.com/012e/conf/main/install.sh | sh
```

- `VERSION` — release tag to install (defaults to the latest GitHub release).
- `INSTALL_DIR` — destination directory (defaults to `/usr/local/bin` if writable, otherwise `~/.local/bin`).

## Desktop support

`conf` works on GNOME, KDE Plasma, XFCE, Cinnamon, MATE, Budgie, LXQt, LXDE, COSMIC, Pantheon, Deepin, Unity,
Enlightenment, standalone X11 window managers and wlroots compositors. See [what works on each](docs/desktop-support.md) and
the [implementation notes](docs/implementation-notes.md). Only GNOME and KDE Plasma 6 are tested on a real desktop.

## Architecture

- **Composition Root** (`internal/app`): wires registries, config, root Cobra command, `doctor`, `config`, and `version`. Explicit backend registration lives in `internal/app/app.go` (no hidden `init()` side effects).
- **CLI Command Groups** (`internal/cli/<group>`): one package per top-level command (`audio`, `display`, `session`, `power`, `bluetooth`, `notify`, `default-apps`, `default-dirs`, `personalization`) sharing `internal/cli` runtime helpers (`Env`, `NewBoolSwitchCmd`, scoped `--backend` flags, JSON/table output).
- **Domain Interfaces** (`internal/domain`): pure interfaces and types split per capability (`audio.go`, `display.go`, `backlight.go`, `session.go`, `idle.go`, `power.go`, `battery.go`, `bluetooth.go`, `notify.go`, `defaultapps.go`, `defaultdirs.go`, `background.go`, `cursor.go`, `colorscheme.go`).
- **Backends** (`internal/backends/<domain>`): one package per registry (`audio`, `display`, `backlight`, `session`, `idle` for both `screen-off` and `sleep`, `power`, `battery`, `bluetooth`, `notify`, `defaultapps`, `defaultdirs`, `background`, `cursor`, `colorscheme`).
- **CLI tool wrappers** (`internal/tools/<tool>`): shared clients for `gsettings`, KConfig, `xfconf-query`, `busctl` and other desktop settings stores, plus idle tools and screen lockers for window managers. `internal/desktop` detects the session for backend probes.
- **Generic Factory + Registry** (`internal/registry`): `Registry[T]` and `Factory[T]{Name, Priority, Probe, New}` with `Detect(override)` and `Inspect(override)`.
- Resolution order: scoped `--backend` flag > `[backends]` in `~/.config/conf/config.toml` > highest-priority factory whose `Probe()` returns `OK`.
- Built with:
  - [`spf13/cobra`](https://github.com/spf13/cobra) — command tree, flags, help, and shell completion (`conf completion bash|zsh|fish`).
  - [`spf13/viper`](https://github.com/spf13/viper) — TOML/YAML/JSON config loading and `CONF_*` environment variable overrides.
  - [`charmbracelet/lipgloss`](https://github.com/charmbracelet/lipgloss) + [`muesli/termenv`](https://github.com/muesli/termenv) — TTY-aware color profiles (`truecolor`, `ansi256`, `ansi16`, plain text).

## Usage

```sh
conf tui                             # open interactive desktop settings TUI
conf tui display                     # open the TUI directly on the display tab

conf doctor                          # show the tool conf uses for each domain
conf doctor -v                       # show every tool with its priority, status and details
conf doctor --backend audio=pactl    # inspect with a specific domain backend override
conf doctor --backend audio=pactl --backend display=xrandr  # repeatable overrides
conf config init                     # create ~/.config/conf/config.toml template (supports --force, --dry-run)
conf config show                     # show effective merged configuration
conf config show --raw               # show raw config file contents

conf audio volume get                # read volume
conf audio volume set 50%            # set volume
conf audio volume up 5%              # increase volume
conf audio volume down 5%            # decrease volume
conf audio mute toggle               # get/on/off/toggle mute
conf audio speaker list              # list speakers and headphones
conf audio speaker get               # show default speaker/headphone output
conf audio speaker set headset       # switch speaker/headphone output
conf audio mic list                  # list microphones
conf audio mic get                   # show default microphone input
conf audio mic set mic               # switch microphone input

conf display monitor list            # list monitors
conf display arrange                 # interactive monitor layout TUI (use --no-tui for static output)
conf display profile list            # list saved monitor profiles
conf display profile get             # show active monitor profile
conf display profile apply desk      # apply a saved monitor profile
conf display profile auto            # apply the matching monitor profile
conf display profile save desk       # save the current monitor layout
conf display profile remove desk     # remove a saved monitor profile (alias: rm)
conf display brightness get          # read screen brightness
conf display brightness set 50%      # set screen brightness
conf display brightness up 10%       # increase screen brightness
conf display brightness down 10%     # decrease screen brightness

conf session idle get                # show when the screen turns off and the computer sleeps
conf session idle screen-off set 10m # turn the screen off after 10m idle (or `never`)
conf session idle sleep set 30m      # go to sleep after 30m idle (or `never`)
conf session idle sleep set --ac never --battery 15m  # separate timeouts per power source
conf session screensaver toggle      # get/on/off/toggle screensaver
conf session screensaver set 10m     # set screensaver timeout (or `0`/`off`/`never`)

conf power profile list              # list available power profiles
conf power profile get               # active power profile (or `set <name>`)
conf power battery get               # show current battery level and status (or `get <name>`)
conf power battery list              # list detected system batteries
conf bluetooth toggle                # get/on/off/toggle Bluetooth
conf notify get                      # show notification pause state
conf notify pause                    # pause notifications
conf notify resume                   # resume notifications
conf notify toggle                   # toggle notification pause
conf notify clear                    # clear all active notifications

conf default-apps role list          # show default apps for built-in roles
conf default-apps role get browser   # get default for a built-in role
conf default-apps role set browser firefox # set default app for a role (with optional fallbacks)
conf default-apps role unset pdf     # remove role overrides from mimeapps.list
conf default-apps mime list          # show all configured MIME defaults
conf default-apps mime get .pdf      # get default for a MIME type, .ext, scheme:, or type/*
conf default-apps mime set text/html firefox # set default app for a MIME type (with optional fallbacks)
conf default-apps mime unset mailto: # remove MIME override from mimeapps.list

conf default-dirs list               # show XDG user directories
conf default-dirs get download       # print path for a user directory
conf default-dirs set download ~/dl --mkdir  # set user directory (creating if missing)
conf default-dirs unset download     # remove override from user-dirs.dirs

conf personalization background get                        # show current wallpaper / color / mode
conf personalization background set ~/Pictures/wall.png    # set wallpaper (--mode, --output, --bg-color, --no-save, --dry-run)
conf personalization background set --bg-color '#1e1e2e'   # set solid background color
conf personalization cursor list                           # list installed cursor themes
conf personalization cursor get                            # show active cursor theme, size, and target sync status
conf personalization cursor set Bibata-Modern-Classic --size 24  # change cursor theme and/or size (--force, --dry-run)
conf personalization color-scheme set dark                 # prefer dark or light apps (or `default`)
```

When a domain has no usable backend, the error output and `conf doctor` name the package to install, or the service to check, without printing install commands. `conf doctor -v` lists every backend, with those for other desktops on one line (use `--json` for all of them) and marks unusable tools as `missing`, `unreachable`, `n/a` (wrong session, desktop or hardware) or `unavailable`.

Add `--json` to any command for script/`dwmbar` consumption, or `--backend <name>` on the relevant command/subgroup to force a specific backend (e.g. `conf audio --backend pactl volume get`, `conf display brightness --backend sysfs get`, `conf power battery --backend upower get`, `conf personalization background --backend xwallpaper set ...`, `conf personalization cursor --backend xcursor list`). Note that `display`, `power`, and `personalization` put `--backend` on their subcommands (`display monitor`/`arrange`/`profile`/`brightness`, `power profile`/`battery`, `personalization background`/`cursor`/`color-scheme`).

## Color output

`conf` automatically selects a color palette when writing to a TTY and falls back to plain text when piped or redirected (or when `NO_COLOR` is set or `TERM=dumb`/`""`):

- `truecolor` — `COLORTERM=truecolor|24bit` or `TERM=*-direct`
- `ansi256` — `TERM=*256color*`, `xterm-ghostty`, `xterm-kitty`, `wezterm`, `alacritty`, `foot`
- `ansi16` — other interactive terminals (`xterm`, `linux`, `screen`, `tmux`, ...)
- Override manually with `--color=auto|always|never` (also accepts aliases `on`/`true`/`1` and `off`/`false`/`0`) or `--no-color`.

## Adding a new backend

1. Implement the domain interface from `internal/domain` in `internal/backends/<domain>/<name>.go`.
2. Export a `<Name>Factory(r execx.Runner) registry.Factory[domain.<Domain>]` with a `Priority` and `Probe()` returning a clear `OK`/`Fail` reason.
3. Register it in `internal/app/app.go`. `conf doctor` picks it up automatically.
