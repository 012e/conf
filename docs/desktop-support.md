# Desktop support

`conf` covers shared system services on any desktop, and has backends for the settings of each desktop listed here.
This page says what works where. For how each backend works, and its limits, see
[implementation notes](implementation-notes.md).

To see what `conf` detects on your machine, run `conf doctor` (add `-v` for every backend and why it was or wasn't chosen).

## Support tiers

| Tier | Desktops | What it means |
|---|---|---|
| **1. Supported** | GNOME, KDE Plasma 6, standalone X11 window managers (dwm, i3, bspwm, awesome, Openbox, ...) | Gaps in the matrix are bugs or planned work. Regressions block a release. |
| **2. Best effort** | Sway, Hyprland, niri, river, labwc, Wayfire, XFCE, Cinnamon, MATE, Budgie, LXQt, LXDE, COSMIC, Pantheon, Deepin, Unity, Enlightenment, KDE Plasma 5 | Has working backends. Some are tested weekly, and a failure does not block a release. |

CI runs the end-to-end suite in real virtual machines. Every pull request tests GNOME and KDE Plasma 6, each on X11 and
Wayland, and i3, which stands for the X11 window managers. A weekly run adds Sway, XFCE, Cinnamon, MATE, LXQt and LXDE.

**Tier 2 backends may not work on a live desktop yet.** They were written from each desktop's source code and are
covered by unit tests with simulated commands and services. The weekly tests are new, and the other Tier 2 desktops have
no test on the real desktop. Bug reports are welcome.

## Works on any desktop

These use system services, kernel interfaces or shared standards, so they do not depend on the desktop.

| Setting | Backends | Needs |
|---|---|---|
| Audio | `wpctl`, `pactl`, `amixer` | PipeWire, PulseAudio or ALSA |
| Bluetooth | BlueZ D-Bus, `bluetoothctl` | BlueZ |
| Wi-Fi (TUI only) | NetworkManager, iwd | One of those services |
| Brightness | logind, sysfs, `xrandr` | A backlight device; `xrandr` is X11 only |
| Battery | sysfs, UPower | A battery |
| Power profiles | `powerprofilesctl` | power-profiles-daemon or a compatible service |
| Default apps | `mimeapps.list`, `xdg-mime` | - |
| Default directories | `user-dirs.dirs`, `xdg-user-dirs` | - |

## Depends on the desktop

- ✅ A suitable backend exists.
- ⚠️ Works, but the change is partial, temporary or has no effect in some cases. See the notes.
- ❌ Not possible: the desktop offers no way to do it. See [what is not possible](#not-possible).
- – Does not exist on this desktop.

| Desktop | Tier | Display layout | Screen off | Sleep | Screensaver / auto-lock | Wallpaper | Cursor | Dark/light mode | Notifications |
|---|:-:|:-:|:-:|:-:|:-:|:-:|:-:|:-:|:-:|
| GNOME (X11) | 1 | ✅ [1] | ✅ | ✅ | ⚠️ [2] | ✅ | ✅ | ✅ | ✅ [3] |
| GNOME (Wayland) | 1 | ✅ [1] | ✅ | ✅ | – [2] | ✅ | ✅ | ✅ | ✅ [3] |
| KDE Plasma 6 | 1 | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ [3] |
| KDE Plasma 5 | 2 | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ [3] |
| dwm, i3, bspwm, awesome, Openbox | 1 | ✅ | ✅ | ✅ [4] | ✅ [4] | ✅ | ✅ | ⚠️ [5] | ✅ [6] |
| Sway, Hyprland, river | 2 | ✅ [7] | ✅ [4] | ✅ [4] | ✅ [4] | ✅ [8] | ✅ [9] | ⚠️ [5] | ✅ [6] |
| niri, labwc, Wayfire | 2 | ✅ [7] | ✅ [4] | ✅ [4] | ✅ [4] | ✅ [8] | ⚠️ [9] | ⚠️ [5] | ✅ [6] |
| XFCE | 2 | ⚠️ [10] | ✅ | ✅ | ✅ | ✅ | ✅ | ⚠️ [5] | ✅ |
| Cinnamon (X11) | 2 | ⚠️ [10] | ✅ | ✅ | ✅ | ✅ | ✅ | ⚠️ [5] | ✅ [3] |
| Cinnamon (Wayland) | 2 | ✅ [1] | ✅ | ✅ | ✅ | ✅ | ✅ | ⚠️ [5] | ✅ [3] |
| MATE | 2 | ⚠️ [10] | ✅ | ✅ | ✅ | ✅ | ✅ | ⚠️ [5] | ✅ [3] |
| Budgie | 2 | ⚠️ [10] | ✅ | ✅ | ⚠️ [2] | ✅ | ✅ [9] | ✅ | ✅ [3] |
| Pantheon | 2 | ⚠️ [10] | ✅ | ✅ | ⚠️ [2] | ✅ | ✅ | ✅ | ✅ [3] |
| Unity (X11) | 2 | ⚠️ [10] | ✅ | ✅ | ⚠️ [2] | ✅ | ✅ | ⚠️ [5] | ❌ |
| LXQt | 2 | ⚠️ [10] | ✅ [11] | ✅ [11] | ✅ [11] | ✅ | ⚠️ [9] | ❌ | ✅ [3] |
| LXDE (X11) | 2 | ⚠️ [10] | ✅ | ✅ [4] | ✅ | ⚠️ [12] | ✅ | ⚠️ [5] | ✅ [6] |
| COSMIC | 2 | ✅ [7] | ✅ | ✅ | ❌ | ✅ | ⚠️ [9] | ✅ | ✅ [3] |
| Deepin (X11) | 2 | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ [5] | ✅ |
| Enlightenment (X11) | 2 | ⚠️ [10] | ⚠️ [10] | ❌ | ⚠️ [10] | ⚠️ [12] | ⚠️ [9] | ⚠️ [5] | ❌ |

Rows marked X11 have less on Wayland: Enlightenment has only display layout (if it supports `wlr-output-management`),
cursor files and dark/light mode; Deepin lacks display layout unless it supports the same protocol.

### Notes

1. **Temporary layout.** Changes last until you log out or the monitors change, because the desktop asks for
   confirmation on screen before it keeps one. Save a profile to apply the layout again.
2. **Locking follows screen-off.** These desktops lock when the screen turns off, so use `conf session idle screen-off`.
   On X11, `conf session screensaver` still changes the X server's own timer, which the desktop may override.
3. **Pausing only.** `conf notify clear` returns an error, because no other program may clear all notifications.
4. **Needs an idle tool and a screen locker.** See [idle sleep on window managers](#idle-sleep-and-locking-on-window-managers).
5. **Dark/light mode limits.** See [below](#darklight-mode).
6. **Needs Dunst or SwayNotificationCenter** (or `xfce4-notifyd` on LXDE), running. mako is not supported: pausing it
   relies on a mode that you define in its config file, so `conf` could report success without any effect.
7. **Needs `wlr-randr`.** Wayland has no primary monitor there.
8. **Needs `awww`** (formerly `swww`) with its daemon running. It cannot tile an image or span it across monitors.
9. **Cursor.** Sway, Hyprland and river change at once, but go back to their config after a restart. niri, labwc and
   Wayfire read only their own config, so `conf` updates app settings and tells you which option to edit. Budgie on
   Wayland changes new apps only, LXQt changes at the next login, on COSMIC only the size can change
   (1.12 or newer), and Enlightenment draws its own pointer over the desktop.
10. **X11 tools under a full desktop.** `xrandr` and `xset` change the running X server. The desktop may restore its
    own value, and the change is lost at logout. On Wayland, display layout on XFCE, LXQt and Budgie uses `wlr-randr`,
    and on Pantheon the same interface as GNOME [1].
11. **LXQt has one idle action per power source.** Lock and sleep cannot both be set for the same one.
    Before LXQt 2.4, turning the screen off uses that action too, so only one of the three can be set.
12. **Wallpaper.** PCManFM on LXDE changes only the first monitor. Enlightenment cannot report its wallpaper, so `get`
    shows the last one that `conf` set.

### Not possible

| Desktop | Setting | Why |
|---|---|---|
| Unity | Notifications | `notify-osd` has no pause or clear |
| LXQt | Dark/light mode | There is no such setting, and its portal does not report one |
| COSMIC | Auto-lock timeout | It always locks just after turning the screen off |
| Enlightenment | Sleep, auto-lock | Its D-Bus interface can only lock and unlock at once; the timers are in a binary config file |
| Enlightenment | Notifications | The notification module has no outside control |

## Idle sleep and locking on window managers

Standalone window managers and compositors have no idle settings of their own. There, `conf` runs an idle tool as a
systemd user service that it owns:

| Setting | X11 | Wayland |
|---|---|---|
| Sleep | `xidlehook`, else `xautolock` | `swayidle` |
| Screen off | `xset` | `swayidle` with `swaymsg`, `hyprctl`, `niri` or `wlopm` |
| Auto-lock | `xset`, or `xss-lock` with `--backend xss-lock` | `swayidle` |

```sh
conf session idle sleep set 30m                          # lock, then suspend, after 30 minutes
conf session screensaver --backend xss-lock set 10m      # lock after 10 minutes on X11
```

Before it sleeps, the computer locks with the first of these that is installed:

- **X11:** `slock`, `xsecurelock`, `betterlockscreen`, `i3lock`, `xlock`, `physlock` (on i3, `i3lock` comes first)
- **Wayland:** `swaylock`, `waylock`, `gtklock`, `hyprlock` (on Hyprland, `hyprlock` comes first)

If the locker fails, the computer does not sleep. If none is installed, it sleeps **unlocked** and `conf` warns you.

If your window manager does not start `graphical-session.target`, `conf` prints one line to add to its startup file so
that the timeout survives a new login. [More details](implementation-notes.md#idle-services-on-window-managers).

## Display profiles

All display backends keep profiles in the same folder, but each profile works only with the kind of backend that
saved it. Profiles saved with `xrandr` (including autorandr's) are not listed by the other display backends unless you
pass `--backend xrandr`, and profiles saved on one desktop may not match the same monitors on another.

## Dark/light mode

`conf personalization color-scheme` sets the *preferred* color scheme (`dark`, `light` or `default`).
Apps decide whether to follow it.

| Desktop | How `conf` sets it | Support |
|---|---|---|
| GNOME, Budgie | `org.gnome.desktop.interface color-scheme` | Full |
| KDE Plasma 5 and 6 | `plasma-apply-colorscheme` with Breeze Dark or Breeze Light | Full, except `default` |
| Pantheon | Its own `prefers-color-scheme` key | Full |
| COSMIC | Its theme mode setting | Full, except `default` |
| Deepin 23 and newer | Dark or light variant of the global theme | Full; `default` means automatic day/night |
| Cinnamon | `org.x.apps.portal color-scheme` | Apps only |
| XFCE, MATE | GNOME and XApp keys | Apps only |
| LXDE, Unity, Enlightenment, window managers, compositors | GNOME key, with `xdg-desktop-portal-gtk` | Apps only |
| LXQt, Deepin 20 | - | Not possible |

"Apps only" means the panel, window borders and the GTK or window manager theme keep their configured colors.

Most apps read the preference from the desktop portal (`org.freedesktop.appearance color-scheme`). `conf` reads it
back through the portal and warns if the portal is missing or disagrees.

On KDE Plasma:

- `default` is an error, because Plasma has no "no preference" setting.
- A custom color scheme stays in place if it is already as dark or light as you asked for.
- Automatic day/night theme switching can replace the change later. `conf` warns when it is on, here and on COSMIC and
  Pantheon.

Some apps won't follow the preference. Many GTK 3 apps need a dark GTK theme, Qt apps can be overridden by
`qt5ct`, `qt6ct` or Kvantum, and terminals often use their own colors.

## Adding support

Prefer an interface that covers several desktops over a backend for a single one. Backends share wrappers for common
tools and settings files in `internal/tools`; use them instead of running those tools directly:

| Wrapper | Covers |
|---|---|
| `gsettings` | GNOME, Cinnamon, MATE, Budgie, Pantheon, Unity, and apps elsewhere |
| `kconfig` | KDE Plasma 5 and 6 |
| `xfconf` | XFCE |
| `busctl` | D-Bus services (Plasma, Deepin, Budgie, LXQt, Enlightenment, portals) |
| `dde` | Deepin's renamed services |
| `cosmicconfig` | COSMIC |
| `inifile`, `lxqtpower` | LXQt and LXDE settings files |
| `xscreensaver` | XScreenSaver on X11 |
| `idleservice`, `screenlock` | Idle tools and screen lockers on window managers |

A new desktop-specific backend should:

1. Use a stable interface (D-Bus, a Wayland protocol, a supported CLI or the desktop's own settings store), not edit
   files the user maintains by hand, such as compositor configs.
2. Return `registry.OtherDesktop` from `Probe()` on other desktops, and "not applicable" where it would have no effect.
3. Read the setting back after writing it, and return an error or warning if it did not change.
4. Add a capability, not a second way to do something an existing backend already does.
5. Update the matrix on this page and the [implementation notes](implementation-notes.md) in the same change.

A desktop moves to Tier 1 only when it has a desktop VM in CI and someone committed to fixing its regressions.
Of the standalone X11 window managers, only i3 has one; `conf` treats the others almost the same way.
