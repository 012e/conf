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
        provision=WIFI_PROVISION,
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
