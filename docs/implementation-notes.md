# Implementation notes

How each backend works, where its limits come from, and what has not been checked.
For a summary of what works where, see [desktop support](desktop-support.md).

## What has been checked

- **GNOME, KDE Plasma 6 and i3** have desktop VM tests in CI on every pull request. **Sway, XFCE, Cinnamon, MATE, LXQt
  and LXDE** have them weekly.
- **Every other desktop** has unit tests with simulated commands, files and D-Bus services only. The behavior described
  here comes from reading each desktop's source code, listed under [sources](#sources).

Things that could not be confirmed this way are marked **Unverified**.

## Rules that all backends follow

- **Desktop backends win over generic ones.** A desktop's own backend has priority 110 or 120, XScreenSaver 105,
  generic tools 40 to 100. If the desktop's service is not running, the generic tool takes over where it can work.
- **Detection uses `XDG_CURRENT_DESKTOP`**, which can hold several names. Budgie and Unity sessions also carry a GNOME
  or Ubuntu name, so a GNOME check alone is not enough.
- **Read back after writing.** Many tools exit with success when nothing changed (`kscreen-doctor`, `xset`, `xfconf-query`
  on a locked key). Backends compare the result and return an error.
- **Do not start services by probing.** Calling a D-Bus name can launch its program. Use `busctl.HasOwner` first.
- **Settings files** are replaced atomically with `fsx.WriteAtomic`, which keeps permissions and follows symlinks.
  Unknown keys, comments and order are kept.
- **`--no-save`** has no effect for desktops that always store the wallpaper, which is all of them except plain window
  managers.
- **`conf notify clear`** returns an error when a desktop cannot do it, instead of reporting success.

## Idle services on window managers

Window managers have no place to store an idle timeout, so `conf` writes systemd user units and runs the idle tool from
them. This covers sleep, and on Wayland also screen-off and auto-lock.

### Units

- The files are `conf-idle-sleep.service`, `conf-idle-screen-off.service`, `conf-idle-lock.service` and
  `conf-idle.target` in `~/.config/systemd/user`.
- The timeout, tool and locker are stored in an `[X-Conf]` section, which systemd ignores. `get` reads them from there.
- `conf` refuses to change a unit with one of these names that it did not create, including a masked one.
- If the service does not stay running for 0.7 seconds, the previous unit is restored and the error includes its log.
- `never` removes the sleep and screen-off units. Turning auto-lock off keeps its unit, so that `on` can restore the
  timeout.
- The units do nothing if you log in to a full desktop later, because that desktop has its own timers.
- `KillMode=process` keeps a running screen locker alive when the timer stops. Killing it could unlock the screen.
- `swayidle` runs with an empty config, so your own `swayidle` config is neither used nor changed. `conf` warns if
  another idle tool that it does not manage is running.

### After login

Many window managers never start `graphical-session.target`, and then nothing starts the units. `conf` detects this and
prints the line to add to your startup file:

```sh
# X11, in .xinitrc or the window manager's autostart
systemctl --user import-environment DISPLAY XAUTHORITY XDG_SESSION_ID && systemctl --user restart conf-idle.target

# Sway
systemctl --user import-environment WAYLAND_DISPLAY DISPLAY XDG_CURRENT_DESKTOP SWAYSOCK && systemctl --user restart conf-idle.target
```

On Hyprland use `HYPRLAND_INSTANCE_SIGNATURE` instead of `SWAYSOCK`, and on niri `NIRI_SOCKET`.

### Idle tools

| Tool | Limits |
|---|---|
| `swayidle` | Needs a compositor with the idle-notify protocol |
| `xidlehook` | Preferred on X11. `--not-when-audio` and `--detect-sleep` are used if the build has them. Not packaged in Debian |
| `xautolock` | Whole minutes, 1 to 60. Does not change `xset` settings |
| `xss-lock` | Used only with `--backend xss-lock`. Sets the `xset s` timeout, which stays after you turn locking off |

- One timeout covers AC and battery, so `--ac` and `--battery` with different values are an error.
- Standalone X11 sessions keep using `xset` for screen-off and screensaver. `xset s` only blanks the screen; it locks
  only if something like `xss-lock` or `light-locker` is listening.
- Screen-off uses `swaymsg`, `hyprctl`, `niri msg`, or `wlopm` on other compositors. Hyprland 0.57 changed its command
  syntax, so the new form is tried first and then the old one.

### Screen lockers

The locker is chosen **when you set the timeout**. After installing another one, set the timeout again.

The screen must be locked before the computer suspends, or its content shows for a moment after waking. Lockers report
this in different ways:

| Locker | How `conf` knows that the screen is locked |
|---|---|
| `i3lock`, `swaylock`, `waylock`, `physlock` | The command returns once it has locked |
| `slock` 1.7 and older, `xsecurelock`, `gtklock` | They run a command once locked, and that command is `systemctl suspend` |
| `slock` built from current source, `hyprlock`, `xlock`, `betterlockscreen` | No signal. `conf` waits 2 seconds and checks that the locker is still running, which is not a guarantee |

- `slock` dropped support for running a command in its development version. `conf` reads the usage text to tell.
- If the locker fails, the computer does not suspend. If the screen is already locked, it suspends straight away.
- With no locker installed, it suspends unlocked, and `conf` prints a warning each time you set or read the timeout.
- `hyprlock` is skipped without a config file, because it exits at once. `physlock` must be installed setuid root.

**Unverified:** the units in a real session, and whether polkit allows `systemctl suspend` from a user service without
asking for a password.

## GNOME and related desktops

Wrapper: `internal/tools/gsettings`. It checks that a schema exists first, because `gsettings` aborts on a missing one.

### GNOME

- Layout changes use Mutter's temporary method. The persistent one opens a dialog and reverts unless someone clicks it.
- There is no screensaver setting. The screen locks when it turns off.

### Cinnamon

- **Screensaver:** Cinnamon ignores its own on/off key, so "off" sets the delay to 0 and the old delay is lost. "On" uses
  15 minutes. The screensaver also starts no later than screen-off.
- **Wallpaper:** a slideshow, if on, replaces the image later.
- **Display:** on Wayland, Muffin has the same D-Bus interface as Mutter under another name. Changes are temporary.
- **Dark/light mode:** changes `org.x.apps.portal`, which apps follow. The Cinnamon theme stays the same.

### MATE

- **Screen-off** happens slightly later than the value, by the dimming delay (10 seconds by default).
- **Sleep** counts from when the session becomes idle, so it happens later than the value. The screensaver delay is that
  idle time.
- **Screensaver** takes whole minutes only.
- **Wallpaper** is stored as a plain path, not a `file://` address.
- **Dark/light mode** sets the GNOME key, and the XApp key if it exists. Which one the portal reads depends on the
  distribution.
- **Unverified:** whether a new idle delay applies before the next login.

### Budgie

- Budgie 10.10 on Wayland runs `swayidle` itself from the GNOME keys. It needs `swaylock` or `gtklock`, and only
  `suspend` works, so a `hibernate` setting reads as off.
- GNOME's notification switch does nothing here. `conf` uses Budgie's D-Bus switch, which resets when Budgie restarts.
- Its Wayland compositor is labwc, so display layout goes through `wlr-randr`, not Mutter.
- **Unverified:** screen-off and sleep on Budgie 10.9.

### Unity

- Screen-off, wallpaper and cursor use GNOME keys. Sleep has its own schema,
  `com.canonical.unity.settings-daemon.plugins.power`.

### Pantheon

- Screen-off, sleep, wallpaper and cursor use GNOME keys. Dark style and notifications have their own.
- `conf` warns when the dark style schedule is on, because it can replace the color scheme.
- **Unverified:** whether the portal reports the new color scheme. `conf` warns if it does not.

## KDE Plasma

Wrapper: `internal/tools/kconfig`.

- `KDE_SESSION_VERSION` decides between the Plasma 5 and 6 tools. Without it, 5 is used only if `kreadconfig5` is
  installed and `kreadconfig6` is not.
- **Auto-lock** takes whole minutes.
- **Screen-off and sleep** need PowerDevil running. On Plasma 5 the values must be 0 or at least 6 seconds, screen-off is
  stored in seconds and sleep in milliseconds, and a missing section means off. The low-battery profile and
  per-activity overrides are not changed.
- **Change signals:** `conf` tells running apps about a change with `busctl`. `kwriteconfig6 --notify` sometimes exits
  before its signal is sent, so it is used only without `busctl`, and `kwriteconfig5` has no such option.
- **Cursor size** is saved by `conf`, because `plasma-apply-cursortheme --size` does not keep it, and Plasma 5.24 has no
  such option. Running apps may need a restart.
- **Pausing notifications** stores an end date one year ahead, because Plasma has no "forever" value.
- **Display:** Plasma 5.24 marks a primary monitor, later versions use priorities. Both are handled.
- **Unverified on Plasma 5:** size-only cursor changes, and setting the primary monitor on 5.24 Wayland.

## XFCE

Wrapper: `internal/tools/xfconf`. Error messages are translated, so the wrapper lists the properties to tell "unset" from
"failed".

- **Screen-off and sleep** take whole minutes, separately for AC and battery. Before version 4.19, 14 minutes meant
  "never" for sleep and the shortest real value was 15. `conf` checks the version.
- **Screensaver** needs `xfce4-screensaver` running. Otherwise XScreenSaver or `xset` is used.
- **Wallpaper** supports every mode, colors and single monitors, and is written to all workspaces. `--output` cannot be
  used with `span`. On Wayland, only monitors that `xfdesktop` has already saved are known.
- **Dark/light mode** sets the GNOME and XApp keys. GTK 3 apps follow the GTK theme instead, so `conf` warns if they
  disagree.
- **`conf notify clear`** clears the notification log, not popups on screen, and fails if logging is off.
- **Display:** the settings daemon has an internal channel for layouts, but it gives no result, so `xrandr` is used.

## LXQt

Wrappers: `internal/tools/lxqtpower` and `internal/tools/inifile`.

- **Screen-off** is 0 or 61 to 3599 seconds. **Sleep** and **auto-lock** are 0 or 60 to 3599 seconds.
- Each power source has one idle action, so `conf` refuses to replace sleep with lock or the other way round.
- **Screen-off before 2.4** is that same idle action, "Turn Off monitor(s)". The separate `monitorIdleness*Time` keys
  exist from 2.4 on and older versions ignore them. `conf` reads the version from `lxqt-powermanagement --version`, and
  on older ones refuses to replace lock or sleep with screen-off, or the other way round.
- **Auto-lock** needs a locker that `xdg-screensaver lock` can start.
- **Screen-off on Wayland** needs the turn-off command chosen in LXQt's power settings (2.3 or newer).
- **Wallpaper** is one image and mode for all monitors, without `span` or colors. Unless "individual
  wallpaper for each monitor" is on in PCManFM-Qt, X11 stretches it across all monitors together.
- **Cursor** is written to the usual X11 files and to `session.conf`, which would otherwise undo it at login.
- **Notifications:** the daemon watches its settings file only if it existed at startup. The first time, `conf` saves the
  setting and returns an error that asks you to log in again.

## LXDE

LXDE leaves idle handling to other tools, so it counts as a window manager for [idle sleep](#idle-services-on-window-managers).

- **Sleep** uses XFCE's power manager if it is running, otherwise `xidlehook` or `xautolock`.
- **Screen-off and screensaver** use XScreenSaver if it is running, otherwise `xset`.
- **Wallpaper** changes only PCManFM's first monitor. The active PCManFM profile cannot be queried, so `conf` tries
  `$DESKTOP_SESSION`, then `LXDE`, then `default`.
- **Cursor** is saved in LXSession's `desktop.conf`, which is then reloaded over D-Bus.
- **Notifications:** LXDE has no daemon of its own. Dunst and `xfce4-notifyd` both work.

### XScreenSaver

Wrapper: `internal/tools/xscreensaver`. Used in any X11 session where it runs, except on GNOME, Budgie
and KDE Plasma. A desktop's own backend still comes first.

- Screen-off is 0 or 10 to 65535 seconds, and cannot be set while the screensaver is disabled.
- The screensaver timeout is 0 or 60 seconds to 12 hours. It locks the screen only if locking is turned on in
  XScreenSaver's own settings, which `conf` does not change.
- While disabled, XScreenSaver still locks the screen after the timeout if locking is turned on. `off` therefore adds
  1000 hours to `lockTimeout`, and `on` takes them away again.
- XScreenSaver re-reads its file only if the modification time differs in whole seconds, so `conf` moves the time
  forward when it saves twice within a second.

## COSMIC

Wrapper: `internal/tools/cosmicconfig`. Settings are one file per key under `~/.config/cosmic/<component>/v1/`, in the RON
format. COSMIC watches them. Fields that `conf` does not know are kept.

- **Screen-off** has one value for AC and battery, and COSMIC locks the screen half a second later. That is why there is
  no separate auto-lock.
- **Wallpaper** supports fill, fit and stretch, single monitors and colors. A color around an image works only with `fit`.
  COSMIC 1.12 has separate dark and light wallpapers, and `conf` writes both.
- **Cursor:** only the size can be set, from 1.12 on. There is no version query, so `conf` looks for the separate dark and
  light wallpaper settings. The theme comes from `XCURSOR_THEME`.
- **Display** uses `wlr-randr`, and COSMIC saves the result. `cosmic-randr` moves other monitors when one changes, so it
  is used only to check the name given to `--output`.

## Deepin

Wrapper: `internal/tools/dde`. Version 23 renamed the services from `com.deepin.*` to `org.deepin.dde.*`; both are tried.

- **Display** works on X11 and is saved. Changing positions needs the "Extend" mode.
- **Auto-lock** has one timeout for AC and battery. Turning it on again restores 15 minutes on AC and 5 on battery.
- **Wallpaper** is fill only, for the current workspace, without colors.
- **Cursor:** Deepin may pick the nearest size that the theme has.
- **Dark/light mode** needs version 23 and switches the variant of the global theme, which can also change the wallpaper
  and icons. `default` means automatic day and night.
- **Pausing notifications** needs version 23, and turns off the do-not-disturb schedule and "only when locked".
  `conf notify clear` works only on releases that have that call.
- **Unverified:** the version 20 names, and version 23's notification service.

## Enlightenment

- **Wallpaper** is set over D-Bus on X11, as fill, for all monitors and desks. Desks added later keep the default.
- `get` reports the last wallpaper that `conf` set. **Never call `org.enlightenment.wm.Desktop.Background.List`**, in code
  or tests: upstream declares five fields and sends four, which could crash the window manager.
- **Screen-off and screensaver** use `xset`, and Enlightenment later restores its own values.
- **Display** uses `xrandr`. Enlightenment may apply its own saved layout again.
- Its other settings are in a binary file with no command or D-Bus call to change them.

## Wayland compositors

- **Cursor:** Sway, Hyprland and river are told about the change directly, until they restart or reload. Theme names with
  characters that could start another command are not sent. niri, labwc and Wayfire read only their own config, which
  `conf` does not edit. River's rewrite has no `riverctl`, so only config files change there.
- **Wallpaper:** `awww` is the new name of `swww`. Both are tried.
- **SwayNotificationCenter** starts when something calls its D-Bus name, so `conf` checks that it is running first.

**Unverified:** the Hyprland, niri and cursor commands against running compositors.

## Sources

| Desktop | Projects |
|---|---|
| GNOME | [mutter](https://gitlab.gnome.org/GNOME/mutter) |
| Cinnamon | [cinnamon-settings-daemon](https://github.com/linuxmint/cinnamon-settings-daemon), [cinnamon-screensaver](https://github.com/linuxmint/cinnamon-screensaver), [muffin](https://github.com/linuxmint/muffin), [xdg-desktop-portal-xapp](https://github.com/linuxmint/xdg-desktop-portal-xapp) |
| MATE | [mate-power-manager](https://github.com/mate-desktop/mate-power-manager), [mate-desktop](https://github.com/mate-desktop/mate-desktop), [mate-notification-daemon](https://github.com/mate-desktop/mate-notification-daemon), [mate-settings-daemon](https://github.com/mate-desktop/mate-settings-daemon) |
| Budgie | [budgie-desktop](https://github.com/BuddiesOfBudgie/budgie-desktop) |
| Unity | Ubuntu packages `unity-settings-daemon` and `unity-settings-daemon-schemas` |
| Pantheon | [settings-power](https://github.com/elementary/settings-power), [session-settings](https://github.com/elementary/session-settings), [notifications](https://github.com/elementary/notifications), [settings-daemon](https://github.com/elementary/settings-daemon) |
| KDE Plasma 5 | [invent.kde.org/plasma](https://invent.kde.org/plasma) at v5.24.7 and v5.27.11, [kconfig](https://invent.kde.org/frameworks/kconfig) at v5.92.0 and v5.115.0 |
| XFCE | [gitlab.xfce.org](https://gitlab.xfce.org/xfce), [xfce4-notifyd](https://gitlab.xfce.org/apps/xfce4-notifyd) |
| LXQt, LXDE | [github.com/lxqt](https://github.com/lxqt), [github.com/lxde](https://github.com/lxde), [xscreensaver](https://github.com/Zygo/xscreensaver) |
| COSMIC | [cosmic-idle](https://github.com/pop-os/cosmic-idle), [cosmic-bg](https://github.com/pop-os/cosmic-bg), [cosmic-comp](https://github.com/pop-os/cosmic-comp), [cosmic-notifications](https://github.com/pop-os/cosmic-notifications), [cosmic-settings-daemon](https://github.com/pop-os/cosmic-settings-daemon), [libcosmic](https://github.com/pop-os/libcosmic) |
| Deepin | [dde-appearance](https://github.com/linuxdeepin/dde-appearance), [dde-services](https://github.com/linuxdeepin/dde-services), [dde-daemon](https://github.com/linuxdeepin/dde-daemon), [dde-shell](https://github.com/linuxdeepin/dde-shell) |
| Enlightenment | [enlightenment](https://github.com/Enlightenment/enlightenment) |
| Idle tools | [swayidle](https://github.com/swaywm/swayidle), [xidlehook](https://gitlab.com/jD91mZM2/xidlehook), [xautolock](https://github.com/l0b0/xautolock), [xss-lock](https://github.com/xdbob/xss-lock), [wlopm](https://git.sr.ht/~leon_plickat/wlopm) |
| Lockers | [slock](https://git.suckless.org/slock/), [i3lock](https://github.com/i3/i3lock), [xsecurelock](https://github.com/google/xsecurelock), [swaylock](https://github.com/swaywm/swaylock), [waylock](https://codeberg.org/ifreund/waylock), [gtklock](https://github.com/jovanlanik/gtklock), [hyprlock](https://github.com/hyprwm/hyprlock) |
