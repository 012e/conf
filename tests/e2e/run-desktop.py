#!/usr/bin/env python3
"""Boot an ephemeral KVM desktop VM and run the E2E suite on one desktop and session."""

from __future__ import annotations

import argparse
import os
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

SCRIPT_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPT_DIR.parent.parent
sys.path.insert(0, str(SCRIPT_DIR / "vm"))

from _common import (
    build_qemu_cmd,
    check_host_requirements,
    common_ssh_opts,
    get_vm_cpus,
    install_signal_handlers,
    pick_free_port,
    stop_process,
    tester_user_cloud_config,
    wait_for_ssh,
)
from desktops import DESKTOPS, IMAGES, Desktop
from screen import ScreenServer

REQUIRED_CMDS = (
    "go",
    "qemu-system-x86_64",
    "qemu-img",
    "cloud-localds",
    "ssh",
    "scp",
    "ssh-keygen",
)


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Run the E2E suite inside an ephemeral headless KVM desktop VM."
    )
    parser.add_argument("de", choices=tuple(DESKTOPS), help="Desktop environment")
    parser.add_argument("session", help="Session type (x11 or wayland)")
    parser.add_argument(
        "base_qcow2",
        nargs="?",
        type=Path,
        help="Path to the golden base qcow2 image (built if missing)",
    )
    args = parser.parse_args(argv)
    if args.session not in DESKTOPS[args.de].sessions:
        parser.error(f"{args.de} has no {args.session} session")
    return args


def session_name_script(desktop: Desktop, session: str) -> str:
    """Sets SESS from the session file, whose name differs between releases."""
    directory = "wayland-sessions" if session == "wayland" else "xsessions"
    pattern = desktop.sessions[session]
    return (
        f'SESS="$(basename "$(ls /usr/share/{directory}/{pattern}.desktop'
        ' | head -n1)" .desktop)"\n'
    )


# Each autologin function returns the files to write and the shell that starts the
# display manager.
def gdm_autologin(desktop: Desktop, session: str) -> tuple[str, str]:
    wayland_enable = "false" if session == "x11" else "true"
    files = (
        "write_files:\n"
        "  - path: /etc/gdm3/daemon.conf\n"
        "    permissions: '0644'\n"
        "    content: |\n"
        "      [daemon]\n"
        "      AutomaticLoginEnable=true\n"
        "      AutomaticLogin=tester\n"
        f"      WaylandEnable={wayland_enable}\n"
    )
    return files, "systemctl start --no-block gdm3\n"


def sddm_autologin(desktop: Desktop, session: str) -> tuple[str, str]:
    return "", (
        "mkdir -p /etc/sddm.conf.d\n"
        + session_name_script(desktop, session)
        + "printf '[Autologin]\\nUser=tester\\nSession=%s\\n' \"${SESS}\""
        " > /etc/sddm.conf.d/autologin.conf\n"
        "systemctl start --no-block sddm\n"
    )


# Debian's lightdm-autologin PAM service lets any user in, so no group is needed.
def lightdm_autologin(desktop: Desktop, session: str) -> tuple[str, str]:
    return "", (
        "mkdir -p /etc/lightdm/lightdm.conf.d\n"
        + session_name_script(desktop, session)
        + "printf '[Seat:*]\\nautologin-user=tester\\nautologin-user-timeout=0\\n"
        'autologin-session=%s\\n\' "${SESS}"'
        " > /etc/lightdm/lightdm.conf.d/50-autologin.conf\n"
        "systemctl start --no-block lightdm\n"
    )


AUTOLOGIN = {
    "gdm3": gdm_autologin,
    "sddm": sddm_autologin,
    "lightdm": lightdm_autologin,
}

# QEMU reports the second virtio-vga output as unplugged without a display window.
# Forcing the connector on, before the desktop starts, gives the tests two monitors.
SECOND_MONITOR = (
    'for f in /sys/class/drm/card*-Virtual-2/status; do echo on > "$f"; done\n'
)


def build_user_data(de: str, session: str, pubkey: str) -> str:
    desktop = DESKTOPS[de]
    autologin = AUTOLOGIN[IMAGES[desktop.image].display_manager]
    files, start = autologin(desktop, session)
    script = "".join(f"    {line}\n" for line in (SECOND_MONITOR + start).splitlines())
    return tester_user_cloud_config(pubkey) + files + "runcmd:\n  - |\n" + script


def save_screenshot(screen: ScreenServer, name: str) -> None:
    """Keeps the screen of a failed run, if CONF_E2E_SCREENSHOT_DIR asks for it."""
    directory = os.environ.get("CONF_E2E_SCREENSHOT_DIR")
    if not directory:
        return
    try:
        path = Path(directory)
        path.mkdir(parents=True, exist_ok=True)
        (path / name).write_bytes(screen.screenshot())
    except (OSError, RuntimeError) as exc:
        print(f"error: no screenshot: {exc}", file=sys.stderr, flush=True)


def main(argv: list[str] | None = None) -> int:
    install_signal_handlers()
    args = parse_args(argv)
    de: str = args.de
    session: str = args.session
    image = DESKTOPS[de].image
    base_img: Path = args.base_qcow2 or (
        REPO_ROOT / ".cache" / "e2e-vm" / f"conf-e2e-vm-{image}.qcow2"
    )

    check_host_requirements(REQUIRED_CMDS)

    if not base_img.is_file():
        print(
            f"=== Golden VM image {base_img} not found; building it now ===",
            flush=True,
        )
        subprocess.run(
            [str(SCRIPT_DIR / "vm" / "build-image.py"), image, str(base_img)],
            check=True,
        )

    base_img = base_img.resolve()
    work_dir = Path(tempfile.mkdtemp(prefix="conf-e2e-desktop-"))
    qemu_proc: subprocess.Popen[bytes] | None = None
    qemu_log_fh = None
    screen: ScreenServer | None = None

    try:
        print("=== Building static conf and E2E test binaries on host ===", flush=True)
        build_env = os.environ.copy()
        build_env["CGO_ENABLED"] = "0"
        conf_bin = work_dir / "conf"
        e2e_test_bin = work_dir / "e2e.test"
        subprocess.run(
            ["go", "build", "-o", str(conf_bin), "."],
            cwd=REPO_ROOT,
            env=build_env,
            check=True,
        )
        subprocess.run(
            ["go", "test", "-c", "-tags=e2e", "-o", str(e2e_test_bin), "./tests/e2e"],
            cwd=REPO_ROOT,
            env=build_env,
            check=True,
        )

        print(
            f"=== Preparing ephemeral CoW overlay and cloud-init seed ({de}/{session}) ===",
            flush=True,
        )
        overlay_img = work_dir / "overlay.qcow2"
        subprocess.run(
            [
                "qemu-img",
                "create",
                "-f",
                "qcow2",
                "-F",
                "qcow2",
                "-b",
                str(base_img),
                str(overlay_img),
            ],
            stdout=subprocess.DEVNULL,
            check=True,
        )

        key_path = work_dir / "id_ed25519"
        subprocess.run(
            ["ssh-keygen", "-t", "ed25519", "-N", "", "-f", str(key_path), "-q"],
            check=True,
        )
        pubkey = (work_dir / "id_ed25519.pub").read_text(encoding="utf-8").strip()

        user_data = work_dir / "user-data"
        user_data.write_text(build_user_data(de, session, pubkey), encoding="utf-8")

        meta_data = work_dir / "meta-data"
        meta_data.write_text(
            f"instance-id: conf-e2e-{de}-{session}-{os.getpid()}\n"
            f"local-hostname: conf-e2e-{de}-{session}\n",
            encoding="utf-8",
        )

        seed_iso = work_dir / "seed.iso"
        subprocess.run(
            ["cloud-localds", str(seed_iso), str(user_data), str(meta_data)],
            check=True,
        )

        ssh_port = pick_free_port()
        vm_cpus = get_vm_cpus()
        vm_mem = os.environ.get("CONF_E2E_VM_MEM") or "4G"
        serial_log = work_dir / "serial.log"
        qemu_log = work_dir / "qemu.log"

        print(
            f"=== Booting KVM desktop VM ({de}/{session}, "
            f"cpus={vm_cpus}, mem={vm_mem}, ssh_port={ssh_port}) ===",
            flush=True,
        )
        # The tests see the screen and press keys through this server.
        qmp_socket = work_dir / "qmp.sock"
        screen = ScreenServer(qmp_socket, work_dir)

        t_boot = time.monotonic()
        qemu_log_fh = qemu_log.open("wb")
        qemu_proc = subprocess.Popen(
            [
                *build_qemu_cmd(
                    disk_img=overlay_img,
                    seed_iso=seed_iso,
                    ssh_port=ssh_port,
                    vm_cpus=vm_cpus,
                    vm_mem=vm_mem,
                    serial_log=serial_log,
                ),
                "-qmp",
                f"unix:{qmp_socket},server=on,wait=off",
            ],
            stdin=subprocess.DEVNULL,
            stdout=qemu_log_fh,
            stderr=subprocess.STDOUT,
        )

        base_opts = common_ssh_opts(key_path)
        ssh_opts = [*base_opts, "-p", str(ssh_port)]
        scp_opts = [*base_opts, "-P", str(ssh_port)]

        if not wait_for_ssh(qemu_proc, ssh_opts, qemu_log, serial_log):
            return 1

        print(f"Desktop VM SSH ready in {int(time.monotonic() - t_boot)}s", flush=True)

        subprocess.run(
            ["ssh", *ssh_opts, "tester@127.0.0.1", "mkdir -p /tmp/conf-e2e"],
            check=True,
        )
        guest_script = SCRIPT_DIR / "vm" / "guest-run.py"
        subprocess.run(
            [
                "scp",
                *scp_opts,
                str(conf_bin),
                str(e2e_test_bin),
                str(guest_script),
                str(SCRIPT_DIR / "vm" / "desktops.py"),
                "tester@127.0.0.1:/tmp/conf-e2e/",
            ],
            check=True,
        )

        remote_cmd = (
            "chmod +x /tmp/conf-e2e/conf /tmp/conf-e2e/e2e.test /tmp/conf-e2e/guest-run.py && "
            f"CONF_E2E_DE={shlex.quote(de)} "
            f"CONF_E2E_SESSION={shlex.quote(session)} "
            "CONF_BIN=/tmp/conf-e2e/conf "
            "CONF_E2E_TEST_BIN=/tmp/conf-e2e/e2e.test "
            f"CONF_E2E_SCREEN_URL=http://127.0.0.1:{screen.port} "
            "/tmp/conf-e2e/guest-run.py"
        )
        forward = f"127.0.0.1:{screen.port}:127.0.0.1:{screen.port}"
        result = subprocess.run(
            [
                "ssh",
                *ssh_opts,
                "-o",
                "ExitOnForwardFailure=yes",
                "-R",
                forward,
                "tester@127.0.0.1",
                remote_cmd,
            ],
            check=False,
        )
        if result.returncode != 0:
            save_screenshot(screen, f"screen-{de}-{session}.png")
        return result.returncode
    except subprocess.CalledProcessError as exc:
        return exc.returncode or 1
    finally:
        if screen is not None:
            screen.close()
        stop_process(qemu_proc)
        if qemu_log_fh is not None:
            qemu_log_fh.close()
        shutil.rmtree(work_dir, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
