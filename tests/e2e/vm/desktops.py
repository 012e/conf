#!/usr/bin/env python3
"""The VM images and desktops of the E2E suite, used on the host, in the guest and by CI."""

from __future__ import annotations

import hashlib
import json
import sys
from collections.abc import Mapping
from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True)
class Image:
    packages: tuple[str, ...]  # on top of COMMON_PACKAGES
    display_manager: str  # "gdm3", "sddm" or "lightdm"; list its packages too
    provision: str = ""  # extra shell run while building the image


@dataclass(frozen=True)
class Desktop:
    image: str
    tier: int
    # Session type to the name of its file in /usr/share/{x,wayland-}sessions, which may
    # be a glob. Empty for GDM, which picks the session itself.
    sessions: Mapping[str, str]
    dbus_names: tuple[str, ...]  # session bus names to wait for before testing
    ready: str | None = None  # name of an extra readiness check in guest-run.py
    system_session: str | None = None  # the session that also runs the system tests


# Installed without recommends, so every needed package must be listed.
# lightdm images also need xserver-xorg: lightdm starts /usr/bin/X.
COMMON_PACKAGES = (
    "alsa-utils",
    "bluez",
    "dbus-user-session",
    "dconf-cli",
    "gsettings-desktop-schemas",
    "libegl-mesa0",
    "libgl1-mesa-dri",
    "libglib2.0-bin",
    "libnotify-bin",
    "pipewire",
    "pipewire-pulse",
    "power-profiles-daemon",
    "pulseaudio-utils",
    "upower",
    "wireplumber",
    "x11-xserver-utils",
    "xdg-user-dirs",
    "xdg-utils",
    "xkb-data",
    "xserver-xorg-core",
    "xserver-xorg-input-libinput",
    "xwayland",
)

# xautolock is not in Debian 13, so take the Debian 12 package.
XAUTOLOCK_PROVISION = r"""
deb=/tmp/xautolock.deb
curl -fsSL --retry 3 -o "$deb" https://snapshot.debian.org/archive/debian/20221030T150419Z/pool/main/x/xautolock/xautolock_2.2-8_amd64.deb
echo "8501ba23325762516ade641a4a4485925d1ceec97d1ec1ea37f38f87747a9d76  $deb" | sha256sum -c -
sudo apt-get install -y -qq --no-install-recommends "$deb"
"""

# The power daemons of GNOME and Cinnamon ignore idle timeouts in a virtual machine. They
# ask systemd whether this is one, and take an error for "no".
HIDE_VM_PROVISION = r"""
sudo tee /etc/dbus-1/system.d/conf-e2e-hide-vm.conf >/dev/null <<'XML'
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-BUS Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <policy user="tester">
    <deny send_destination="org.freedesktop.systemd1" send_path="/org/freedesktop/systemd1"
          send_interface="org.freedesktop.DBus.Properties" send_member="Get"/>
  </policy>
</busconfig>
XML
"""

# Run while building the "wm" image. Both window managers get a minimal config, because
# Debian's own start a first-run wizard (i3) or a bar and a wallpaper.
WM_PROVISION = r"""
# Debian has no awww or swww. This is the last release that its Rust can build.
git clone -q --depth 1 -b v0.10.3 https://codeberg.org/LGFae/awww.git /tmp/swww
test "$(git -C /tmp/swww rev-parse HEAD)" = 44d3cdf82669c2bd7ea31cee3c158a838df1b5e4
(cd /tmp/swww && cargo build -q --release --locked -p swww -p swww-daemon)
sudo install -t /usr/local/bin /tmp/swww/target/release/swww /tmp/swww/target/release/swww-daemon
rm -rf /tmp/swww ~/.cargo

# Sway renders in software: the VM's graphics card has no 3D.
printf 'WLR_RENDERER=pixman\nWLR_NO_HARDWARE_CURSORS=1\n' | sudo tee -a /etc/environment >/dev/null

sudo tee /etc/i3/config >/dev/null <<'EOF'
# i3 config file (v4)
font pango:monospace 8
exec --no-startup-id /usr/local/bin/conf-e2e-session i3 XAUTHORITY I3SOCK
EOF

sudo tee /etc/sway/config >/dev/null <<'EOF'
seat * xcursor_theme Adwaita 24
exec swww-daemon
exec /usr/local/bin/conf-e2e-session sway WAYLAND_DISPLAY SWAYSOCK
EOF

sudo tee /usr/local/bin/conf-e2e-session >/dev/null <<'EOF'
#!/bin/sh
# Arguments: the window manager, then the session variables that only it has.
wm=$1
shift
if [ "$wm" = i3 ]; then
    # Xorg clones the second monitor onto the first.
    xrandr --output Virtual-2 --auto --right-of Virtual-1
    # The X server blanks the screen after 10 minutes, less than the test run.
    xset s off -dpms
    other=swaync
else
    other=dunst
fi
# systemd refuses to load two services with the same bus name.
systemctl --user mask --runtime "$other.service"
dbus-update-activation-environment --systemd DISPLAY XDG_CURRENT_DESKTOP \
    XDG_SESSION_ID XDG_SESSION_TYPE XDG_SEAT XDG_VTNR "$@"
systemctl --user start "conf-e2e-$wm.target"
EOF
sudo chmod 755 /usr/local/bin/conf-e2e-session

# Neither window manager starts graphical-session.target, which the portal and the idle
# services expect. Each target also starts one notification daemon: both are installed,
# and D-Bus activation could pick either.
for wm in i3:dunst sway:swaync; do
    printf '[Unit]\nBindsTo=graphical-session.target\nWants=%s.service\n' "${wm#*:}" |
        sudo tee "/etc/systemd/user/conf-e2e-${wm%:*}.target" >/dev/null
done

# i3 has no portal configuration of its own, unlike Sway.
sudo mkdir -p /etc/xdg-desktop-portal
printf '[preferred]\ndefault=gtk\n' | sudo tee /etc/xdg-desktop-portal/i3-portals.conf >/dev/null
"""

# Keeps the Wi-Fi tools from affecting the VM until a test starts them.
WIFI_PROVISION = r"""
# NetworkManager may only manage the simulated radio, never the card that SSH uses.
sudo tee /etc/NetworkManager/conf.d/conf-e2e.conf >/dev/null <<'NM'
[keyfile]
unmanaged-devices=*,except:type:wifi
NM
# The tests start one service at a time. iwd is masked too, because D-Bus would start
# it for `conf doctor`.
sudo systemctl disable --now NetworkManager.service NetworkManager-dispatcher.service \
  NetworkManager-wait-online.service
sudo systemctl mask --now iwd.service
# An SSH login is not a local session, so polkit would ask for an administrator.
sudo tee /etc/polkit-1/rules.d/50-conf-e2e.rules >/dev/null <<'RULES'
polkit.addRule(function(action, subject) {
    if (action.id.indexOf("org.freedesktop.NetworkManager.") == 0 && subject.user == "tester") {
        return polkit.Result.YES;
    }
});
RULES
"""

# Run while building the "light" image. LXQt and LXDE share it, so each session gets
# its own notification daemon.
LIGHT_PROVISION = r"""
# The window manager that LXQt would ask for at the first login.
sudo mkdir -p /etc/xdg/lxqt
printf '[General]\nwindow_manager=openbox\n' | sudo tee /etc/xdg/lxqt/session.conf >/dev/null

# What the power daemon's first run would save, without its popup. Both it and
# lxqt-notificationd only watch a settings file that exists when they start.
printf '[General]\nrunCheckLevel=1\nenableIdlenessWatcher=true\nenableBatteryWatcher=false\nenableLidWatcher=false\n' |
    sudo tee /etc/xdg/lxqt/lxqt-powermanagement.conf >/dev/null
mkdir -p ~/.config/lxqt
cp /etc/xdg/lxqt/lxqt-powermanagement.conf ~/.config/lxqt/
printf '[General]\ndoNotDisturb=false\n' > ~/.config/lxqt/notifications.conf

# By default LXQt fits one wallpaper across all monitors together.
mkdir -p ~/.config/pcmanfm-qt/lxqt
printf '[Desktop]\nPerScreenWallpaper=true\n' > ~/.config/pcmanfm-qt/lxqt/settings.conf

# Blank long after the test run, not after 10 minutes. "mode: off" would make conf
# refuse to set screen-off. Without "lock" it would only blank the screen.
printf 'timeout:\t2:00:00\nmode:\tblank\nlock:\tTrue\ndpmsEnabled:\tFalse\nsplash:\tFalse\n' > ~/.xscreensaver

# D-Bus activation would let dunst take over notifications in LXQt. LXDE starts it.
sudo rm /usr/share/dbus-1/services/org.knopwob.dunst.service
printf '[Desktop Entry]\nType=Application\nName=Dunst\nExec=dunst\nOnlyShowIn=LXDE;\n' |
    sudo tee /etc/xdg/autostart/conf-e2e-dunst.desktop >/dev/null

# Neither session tells systemd about its display, which the tests and the portal need.
printf '[Desktop Entry]\nType=Application\nName=Session environment\nExec=dbus-update-activation-environment --systemd --all\n' |
    sudo tee /etc/xdg/autostart/conf-e2e-environment.desktop >/dev/null

sudo mkdir -p /etc/xdg-desktop-portal
printf '[preferred]\ndefault=gtk\n' | sudo tee /etc/xdg-desktop-portal/lxde-portals.conf >/dev/null
"""

# Run while building the "gtk" image, which XFCE, Cinnamon and MATE share.
GTK_PROVISION = r"""
# D-Bus activation could start either notification daemon in any of the desktops. XFCE
# autostarts its own and Cinnamon has one built in, so only MATE's file stays: its daemon
# exits when idle and needs D-Bus to start it again. The autostart entry makes it own the
# name from the start.
sudo rm /usr/share/dbus-1/services/org.xfce.xfce4-notifyd.Notifications.service
printf '[Desktop Entry]\nType=Application\nName=Notifications\nExec=/usr/libexec/mate-notification-daemon/mate-notification-daemon\nOnlyShowIn=MATE;\n' |
    sudo tee /etc/xdg/autostart/conf-e2e-mate-notifications.desktop >/dev/null

# Without 3D acceleration Cinnamon shows a warning that stays until dismissed.
main=/usr/share/cinnamon/js/ui/main.js
grep -q 'software_rendering && !cinnamon_2d && !live' "$main"
sudo sed -i 's/software_rendering && !cinnamon_2d && !live/false/' "$main"

# The XFCE panel asks at the first login how to set it up, unless it has a configuration.
xfconf=/etc/xdg/xfce4/xfconf/xfce-perchannel-xml
sudo install -D -m 644 /etc/xdg/xfce4/panel/default.xml "$xfconf/xfce4-panel.xml"

# `conf notify clear` clears XFCE's notification log, which is off by default.
printf '<?xml version="1.0" encoding="UTF-8"?>\n<channel name="xfce4-notifyd" version="1.0">\n  <property name="notification-log" type="bool" value="true"/>\n</channel>\n' |
    sudo tee "$xfconf/xfce4-notifyd.xml" >/dev/null
"""

IMAGES = {
    "gnome": Image(
        packages=(
            "gdm3",
            "gnome-session",
            "gnome-session-xsession",
            "gnome-settings-daemon",
            "gnome-shell",
            "mutter",
            "xdg-desktop-portal-gnome",
            # The Wi-Fi tests of the system VM.
            "dnsmasq-base",
            "hostapd",
            "iw",
            "iwd",
            "network-manager",
            "polkitd",
            "wpasupplicant",
        ),
        display_manager="gdm3",
        provision=WIFI_PROVISION + HIDE_VM_PROVISION,
    ),
    "kde": Image(
        packages=(
            "breeze-cursor-theme",
            "kde-style-breeze-data",
            "kscreen",
            "kwin-wayland",
            "kwin-x11",
            "plasma-desktop",
            "plasma-workspace",
            "powerdevil",
            "qdbus-qt6",
            "sddm",
            "xdg-desktop-portal",
            "xdg-desktop-portal-kde",
        ),
        display_manager="sddm",
    ),
    "wm": Image(
        packages=(
            "adwaita-icon-theme",
            "cargo",  # for swww, like the other build tools here
            "curl",
            "dconf-gsettings-backend",
            "dunst",
            "feh",
            "fonts-dejavu-core",
            "gcc",
            "git",
            "i3-wm",
            "i3lock",
            "libc6-dev",
            "liblz4-dev",
            "libwayland-dev",
            "lightdm",
            "pkg-config",
            "polkitd",
            "procps",
            "sway",
            "sway-notification-center",
            "swayidle",
            "swaylock",
            "wayland-protocols",
            "wlr-randr",
            "xdg-desktop-portal",
            "xdg-desktop-portal-gtk",
            "xserver-xorg",
            "xss-lock",
        ),
        display_manager="lightdm",
        provision=XAUTOLOCK_PROVISION + WM_PROVISION,
    ),
    "light": Image(
        packages=(
            "curl",
            "dunst",
            "fonts-dejavu-core",
            "lightdm",
            "lxpanel",
            "lxqt-config",
            "lxqt-notificationd",
            "lxqt-panel",
            "lxqt-policykit",
            "lxqt-powermanagement",
            "lxqt-qtplugin",
            "lxqt-session",
            "lxqt-themes",
            "lxsession",
            "openbox",
            "openbox-lxde-session",  # startlxde and the session file
            "pcmanfm",
            "pcmanfm-qt",
            "polkitd",
            "procps",
            "x11-utils",
            "xdg-desktop-portal",
            "xdg-desktop-portal-gtk",
            "xscreensaver",
            "xserver-xorg",
        ),
        display_manager="lightdm",
        provision=XAUTOLOCK_PROVISION + LIGHT_PROVISION,
    ),
    "gtk": Image(
        packages=(
            "adwaita-icon-theme",
            "dbus-x11",  # hands the session's environment to systemd
            "dconf-gsettings-backend",
            "fonts-dejavu-core",
            "librsvg2-common",
            "lightdm",
            "lightdm-gtk-greeter",
            "polkitd",
            "xdg-desktop-portal",
            "xdg-desktop-portal-gtk",
            "xdg-desktop-portal-xapp",
            "xserver-xorg",
            # XFCE
            "thunar",
            "xfce4-notifyd",
            "xfce4-panel",
            "xfce4-power-manager",
            "xfce4-screensaver",
            "xfce4-session",
            "xfce4-settings",
            "xfconf",
            "xfdesktop4",
            "xfwm4",
            # Cinnamon
            "cinnamon",
            "cinnamon-screensaver",
            "cinnamon-session",
            "cinnamon-settings-daemon",
            "muffin",
            "nemo",
            # MATE
            "caja",
            "debian-mate-default-settings",
            "marco",
            "mate-notification-daemon",
            "mate-panel",
            "mate-power-manager",
            "mate-screensaver",
            "mate-session-manager",
            "mate-settings-daemon",
        ),
        display_manager="lightdm",
        provision=GTK_PROVISION + HIDE_VM_PROVISION,
    ),
}

DESKTOPS = {
    "gnome": Desktop(
        image="gnome",
        tier=1,
        sessions={"x11": "", "wayland": ""},
        dbus_names=("org.gnome.Shell", "org.gnome.SettingsDaemon.Power"),
        system_session="x11",
    ),
    "kde": Desktop(
        image="kde",
        tier=1,
        sessions={"x11": "*plasma*", "wayland": "*plasma*"},
        dbus_names=("org.kde.KWin", "org.kde.Solid.PowerManagement"),
        ready="plasmashell",
    ),
    "i3": Desktop(
        image="wm",
        tier=1,
        sessions={"x11": "i3"},
        dbus_names=("org.freedesktop.Notifications",),
    ),
    "sway": Desktop(
        image="wm",
        tier=2,
        sessions={"wayland": "sway"},
        dbus_names=("org.erikreider.swaync.cc",),
    ),
    "lxqt": Desktop(
        image="light",
        tier=2,
        sessions={"x11": "lxqt"},
        dbus_names=(
            "org.freedesktop.Notifications",
            "org.lxqt.lxqt-powermanagement",
            "org.pcmanfm.PCManFM",
        ),
        ready="lxqt",
    ),
    "lxde": Desktop(
        image="light",
        tier=2,
        sessions={"x11": "LXDE"},
        dbus_names=("org.freedesktop.Notifications", "org.lxde.SessionManager"),
        ready="lxde",
    ),
    "xfce": Desktop(
        image="gtk",
        tier=2,
        sessions={"x11": "xfce"},
        dbus_names=(
            "org.xfce.SessionManager",
            "org.xfce.SettingsDaemon",
            "org.xfce.xfdesktop",
            "org.xfce.PowerManager",
            "org.xfce.ScreenSaver",
            "org.freedesktop.Notifications",
        ),
    ),
    "cinnamon": Desktop(
        image="gtk",
        tier=2,
        sessions={"x11": "cinnamon"},
        dbus_names=(
            "org.Cinnamon",
            "org.cinnamon.SettingsDaemon.Power",
            "org.cinnamon.ScreenSaver",
            "org.freedesktop.Notifications",
        ),
    ),
    "mate": Desktop(
        image="gtk",
        tier=2,
        sessions={"x11": "mate"},
        dbus_names=(
            "org.mate.SettingsDaemon",
            "org.mate.PowerManager",
            "org.mate.ScreenSaver",
            "org.freedesktop.Notifications",
        ),
    ),
}


def packages(image: str) -> tuple[str, ...]:
    return (*COMMON_PACKAGES, *IMAGES[image].packages)


def cache_key(image: str) -> str:
    """Changes only when this image would be built differently."""
    spec = IMAGES[image]
    digest = hashlib.sha256(
        json.dumps([packages(image), spec.display_manager, spec.provision]).encode()
    )
    for name in ("build-image.py", "_common.py"):
        digest.update((Path(__file__).parent / name).read_bytes())
    return f"e2e-vm-{image}-v1-{digest.hexdigest()}"


def matrix(tier: int) -> dict[str, list[dict[str, str]]]:
    jobs = [
        {
            "desktop": name,
            "session": session,
            "image": desktop.image,
            "key": cache_key(desktop.image),
        }
        for name, desktop in DESKTOPS.items()
        if desktop.tier == tier
        for session in desktop.sessions
    ]
    images = {job["image"]: job["key"] for job in jobs}
    return {
        "jobs": jobs,
        "images": [{"image": image, "key": key} for image, key in images.items()],
    }


def main(argv: list[str]) -> int:
    if len(argv) != 1 or not argv[0].isdigit():
        print("usage: desktops.py TIER (prints the CI matrix)", file=sys.stderr)
        return 2
    print(json.dumps(matrix(int(argv[0]))))
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
