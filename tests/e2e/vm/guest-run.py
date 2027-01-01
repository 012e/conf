#!/usr/bin/env python3
"""Wait for the live desktop session inside the guest VM and execute the E2E suite."""

from __future__ import annotations

import os
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time
from collections.abc import Callable
from pathlib import Path
from typing import NoReturn

from desktops import DESKTOPS

SESSION_ENV_ALLOWLIST = frozenset(
    {
        "DISPLAY",
        "WAYLAND_DISPLAY",
        "XAUTHORITY",
        "XDG_CURRENT_DESKTOP",
        "XDG_SESSION_TYPE",
        "XDG_SESSION_DESKTOP",
        "XDG_SESSION_ID",
        "XDG_SEAT",
        "XDG_VTNR",
        "DESKTOP_SESSION",
        "KDE_FULL_SESSION",
        "KDE_SESSION_VERSION",
        "QT_QPA_PLATFORM",
        "SWAYSOCK",
        "I3SOCK",
    }
)

ENV_PRINT_RE = re.compile(
    r"^(CONF_E2E_|DISPLAY|WAYLAND_DISPLAY|XAUTHORITY|XDG_|DESKTOP_SESSION|DBUS_SESSION_BUS_ADDRESS)"
)


def die(message: str, code: int = 1) -> NoReturn:
    print(f"error: {message}", file=sys.stderr, flush=True)
    raise SystemExit(code)


def run_capture(cmd: list[str]) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        cmd,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
        text=True,
        check=False,
    )


def run_best_effort(cmd: list[str]) -> None:
    try:
        subprocess.run(cmd, stdout=sys.stderr, stderr=sys.stderr, check=False)
    except OSError:
        pass


def seat0_session_id() -> str | None:
    res = run_capture(["loginctl", "list-sessions", "--no-legend"])
    if res.returncode != 0:
        return None
    for line in res.stdout.splitlines():
        fields = line.split()
        if len(fields) >= 4 and fields[2] == "tester" and fields[3] == "seat0":
            return fields[0]
    return None


def seat0_session_ready(expected_session: str) -> bool:
    sid = seat0_session_id()
    if not sid:
        return False
    stype = run_capture(
        ["loginctl", "show-session", sid, "-p", "Type", "--value"]
    ).stdout.strip()
    active = run_capture(
        ["loginctl", "show-session", sid, "-p", "Active", "--value"]
    ).stdout.strip()
    return stype == expected_session and active == "yes"


def is_socket(path: Path) -> bool:
    try:
        return stat.S_ISSOCK(path.stat().st_mode)
    except OSError:
        return False


def dbus_has_owner(name: str) -> bool:
    res = run_capture(
        [
            "dbus-send",
            "--session",
            "--dest=org.freedesktop.DBus",
            "--type=method_call",
            "--print-reply",
            "/org/freedesktop/DBus",
            "org.freedesktop.DBus.NameHasOwner",
            f"string:{name}",
        ]
    )
    return res.returncode == 0 and "boolean true" in res.stdout


def plasmashell_ready() -> bool:
    """Reports whether plasmashell has loaded its widgets and answers without delay.

    Right after login it is on the bus but can block for seconds, longer than conf waits.
    """
    # Provided by the notification widget, one of the last parts of the panel to load.
    if not dbus_has_owner("org.freedesktop.Notifications"):
        return False
    cmd = ["busctl", "--user", "call", "org.kde.plasmashell", "/PlasmaShell"]
    cmd += ["org.kde.PlasmaShell", "evaluateScript", "s", "print(desktops().length)"]
    for _ in range(4):
        start = time.monotonic()
        if not cmd_succeeds(cmd) or time.monotonic() - start > 0.5:
            return False
        time.sleep(0.5)
    return True


def light_session_ready(notification_daemon: str) -> bool:
    """The "light" image has two notification daemons: checks that the right one answers,
    and that XScreenSaver runs."""
    info = run_capture(
        [
            "busctl",
            "--user",
            "call",
            "org.freedesktop.Notifications",
            "/org/freedesktop/Notifications",
            "org.freedesktop.Notifications",
            "GetServerInformation",
        ]
    ).stdout
    return info.startswith(f'ssss "{notification_daemon}" ') and cmd_succeeds(
        ["pgrep", "-x", "xscreensaver"]
    )


def lxqt_ready() -> bool:
    return light_session_ready("lxqt-notificationd")


def lxde_ready() -> bool:
    # PCManFM has no bus name; conf finds it by its socket.
    sockets = Path(os.environ["XDG_RUNTIME_DIR"]).glob("pcmanfm-socket-*")
    return light_session_ready("dunst") and any(sockets)


def session_env_ready(expected_session: str) -> bool:
    res = run_capture(["systemctl", "--user", "show-environment"])
    if res.returncode != 0:
        return False
    prefix = "WAYLAND_DISPLAY=" if expected_session == "wayland" else "DISPLAY="
    return any(line.startswith(prefix) for line in res.stdout.splitlines())


def cmd_succeeds(cmd: list[str]) -> bool:
    res = subprocess.run(
        cmd,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
    )
    return res.returncode == 0


def wait_for(
    desc: str, attempts: int, predicate: Callable[[], bool], interval: float = 0.5
) -> None:
    for _ in range(attempts):
        if predicate():
            return
        time.sleep(interval)
    die(f"timed out waiting for {desc}")


# Readiness checks that desktops.py can name.
READY = {"lxde": lxde_ready, "lxqt": lxqt_ready, "plasmashell": plasmashell_ready}


def dump_diagnostics(de: str, session: str, log_dir: Path) -> None:
    print(f"=== Guest diagnostics ({de}/{session}) ===", file=sys.stderr, flush=True)
    run_best_effort(["loginctl", "list-sessions", "--no-pager"])
    sid = seat0_session_id()
    if sid:
        run_best_effort(
            [
                "loginctl",
                "show-session",
                sid,
                "-p",
                "Id",
                "-p",
                "Name",
                "-p",
                "Type",
                "-p",
                "Class",
                "-p",
                "Seat",
                "-p",
                "Active",
                "-p",
                "State",
                "-p",
                "Desktop",
            ]
        )
    print("--- systemctl --user show-environment ---", file=sys.stderr, flush=True)
    run_best_effort(["systemctl", "--user", "show-environment"])
    print("--- wpctl status ---", file=sys.stderr, flush=True)
    run_best_effort(["wpctl", "status"])
    print("--- pactl list short sinks ---", file=sys.stderr, flush=True)
    run_best_effort(["pactl", "list", "short", "sinks"])
    for log_file in sorted(log_dir.glob("*.log")):
        try:
            if log_file.stat().st_size > 0:
                print(f"--- {log_file} ---", file=sys.stderr, flush=True)
                sys.stderr.write(log_file.read_text(encoding="utf-8", errors="replace"))
                sys.stderr.flush()
        except OSError:
            pass
    print("--- journalctl (last 300 lines) ---", file=sys.stderr, flush=True)
    # Plasma's crash reporter retries all the time in SDDM's session and hides the rest.
    journal = (
        "journalctl -b --no-pager | grep -v drkonqi-coredump-launcher | tail -n 300"
    )
    run_best_effort(["sudo", "sh", "-c", journal])


def install_signal_handlers() -> None:
    def _handle(signum: int, _frame: object) -> None:
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, _handle)
    signal.signal(signal.SIGINT, _handle)


def main() -> int:
    install_signal_handlers()

    de = os.environ.get("CONF_E2E_DE", "")
    session = os.environ.get("CONF_E2E_SESSION", "")
    conf_bin = os.environ.get("CONF_BIN", "/tmp/conf-e2e/conf")
    test_bin = os.environ.get("CONF_E2E_TEST_BIN", "/tmp/conf-e2e/e2e.test")

    desktop = DESKTOPS.get(de)
    if desktop is None:
        die(f"unknown CONF_E2E_DE '{de}'", code=2)
    if session not in desktop.sessions:
        die(f"{de} has no CONF_E2E_SESSION '{session}'", code=2)

    xdg_runtime_dir = f"/run/user/{os.getuid()}"
    os.environ["XDG_RUNTIME_DIR"] = xdg_runtime_dir
    os.environ["DBUS_SESSION_BUS_ADDRESS"] = f"unix:path={xdg_runtime_dir}/bus"

    log_dir = Path(tempfile.mkdtemp(prefix="conf-e2e-guest-logs-"))
    exit_code = 1

    try:
        print(
            f"=== Waiting for real {de}/{session} graphical session on seat0 ===",
            flush=True,
        )
        dbus_socket = Path(xdg_runtime_dir) / "bus"
        wait_for(
            f"active seat0 {session} logind session",
            120,
            lambda: seat0_session_ready(session),
        )
        wait_for(
            f"session D-Bus socket ({dbus_socket})",
            60,
            lambda: is_socket(dbus_socket),
        )
        for name in desktop.dbus_names:
            wait_for(
                f"{name} on session D-Bus",
                120,
                lambda name=name: dbus_has_owner(name),
            )
        wait_for(
            "graphical session environment variables",
            40,
            lambda: session_env_ready(session),
        )

        if desktop.ready:
            wait_for(f"{desktop.ready} to finish loading", 120, READY[desktop.ready])

        # Import all relevant live session environment variables from systemd --user.
        env_out = run_capture(["systemctl", "--user", "show-environment"]).stdout
        for line in env_out.splitlines():
            if "=" not in line:
                continue
            key, val = line.split("=", 1)
            if key in SESSION_ENV_ALLOWLIST:
                os.environ[key] = val

        # Ensure XDG_SESSION_ID is exported from logind seat0 session if not already imported.
        if not os.environ.get("XDG_SESSION_ID"):
            sid = seat0_session_id()
            if sid:
                os.environ["XDG_SESSION_ID"] = sid

        print("=== Live desktop session environment ===", flush=True)
        for key in sorted(os.environ):
            if ENV_PRINT_RE.match(key):
                print(f"{key}={os.environ[key]}", flush=True)

        print(
            "=== Waiting for systemd PipeWire / WirePlumber / pipewire-pulse ===",
            flush=True,
        )
        wait_for(
            "pipewire-pulse (pactl info)", 60, lambda: cmd_succeeds(["pactl", "info"])
        )
        wait_for(
            "WirePlumber (wpctl status)", 60, lambda: cmd_succeeds(["wpctl", "status"])
        )

        # conf only selects wpctl once there is a default sink.
        wait_for(
            "wpctl @DEFAULT_AUDIO_SINK@",
            40,
            lambda: cmd_succeeds(["wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@"]),
        )

        print(f"=== Running E2E suite ({de}/{session}, real KVM VM) ===", flush=True)
        os.environ["CONF_BIN"] = conf_bin
        os.environ["CONF_E2E_DE"] = de
        os.environ["CONF_E2E_SESSION"] = session
        os.environ["CONF_E2E_SYSTEMD"] = "1"
        os.environ["CONF_E2E_VM"] = "1"
        os.environ["CONF_E2E_STRICT"] = "1"
        os.environ["CONF_E2E_SYSTEM"] = "1" if desktop.system_session == session else ""

        result = subprocess.run(
            [test_bin, "-test.v", "-test.count=1"],
            check=False,
        )
        exit_code = result.returncode
        return exit_code
    except SystemExit as exc:
        exit_code = exc.code if isinstance(exc.code, int) else 1
        raise
    except subprocess.CalledProcessError as exc:
        exit_code = exc.returncode or 1
        return exit_code
    finally:
        if exit_code != 0:
            dump_diagnostics(de, session, log_dir)
        shutil.rmtree(log_dir, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
