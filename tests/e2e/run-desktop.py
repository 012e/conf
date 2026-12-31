#!/usr/bin/env python3
"""Boot an ephemeral KVM desktop VM and run the E2E suite for GNOME/KDE (X11/Wayland)."""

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
    parser.add_argument("de", choices=("gnome", "kde"), help="Desktop environment")
    parser.add_argument("session", choices=("x11", "wayland"), help="Session type")
    parser.add_argument(
        "base_qcow2",
        nargs="?",
        type=Path,
        help="Path to the golden base qcow2 image (built if missing)",
    )
    return parser.parse_args(argv)


def build_user_data(de: str, session: str, pubkey: str) -> str:
    common = tester_user_cloud_config(pubkey)
    if de == "gnome":
        wayland_enable = "false" if session == "x11" else "true"
        return (
            common
            + "write_files:\n"
            + "  - path: /etc/gdm3/daemon.conf\n"
            + "    permissions: '0644'\n"
            + "    content: |\n"
            + "      [daemon]\n"
            + "      AutomaticLoginEnable=true\n"
            + "      AutomaticLogin=tester\n"
            + f"      WaylandEnable={wayland_enable}\n"
            + "runcmd:\n"
            + "  - systemctl start --no-block gdm3\n"
        )

    sessions_dir = "wayland-sessions" if session == "wayland" else "xsessions"
    sddm_session_cmd = f'basename "$(ls /usr/share/{sessions_dir}/*plasma*.desktop 2>/dev/null | head -n1)" .desktop'
    return (
        common
        + "runcmd:\n"
        + "  - |\n"
        + "    mkdir -p /etc/sddm.conf.d\n"
        + f'    SESS="$({sddm_session_cmd})"\n'
        + "    printf '[Autologin]\\nUser=tester\\nSession=%s\\n' \"${SESS}\" > /etc/sddm.conf.d/autologin.conf\n"
        + "    systemctl start --no-block sddm\n"
    )


def main(argv: list[str] | None = None) -> int:
    install_signal_handlers()
    args = parse_args(argv)
    de: str = args.de
    session: str = args.session
    base_img: Path = args.base_qcow2 or (
        REPO_ROOT / ".cache" / "e2e-vm" / f"conf-e2e-vm-{de}.qcow2"
    )

    check_host_requirements(REQUIRED_CMDS)

    if not base_img.is_file():
        print(
            f"=== Golden VM image {base_img} not found; building it now ===",
            flush=True,
        )
        subprocess.run(
            [str(SCRIPT_DIR / "vm" / "build-image.py"), de, str(base_img)],
            check=True,
        )

    base_img = base_img.resolve()
    work_dir = Path(tempfile.mkdtemp(prefix="conf-e2e-desktop-"))
    qemu_proc: subprocess.Popen[bytes] | None = None
    qemu_log_fh = None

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
        t_boot = time.monotonic()
        qemu_log_fh = qemu_log.open("wb")
        qemu_proc = subprocess.Popen(
            build_qemu_cmd(
                disk_img=overlay_img,
                seed_iso=seed_iso,
                ssh_port=ssh_port,
                vm_cpus=vm_cpus,
                vm_mem=vm_mem,
                serial_log=serial_log,
            ),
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
            "/tmp/conf-e2e/guest-run.py"
        )
        result = subprocess.run(
            ["ssh", *ssh_opts, "tester@127.0.0.1", remote_cmd],
            check=False,
        )
        return result.returncode
    except subprocess.CalledProcessError as exc:
        return exc.returncode or 1
    finally:
        stop_process(qemu_proc)
        if qemu_log_fh is not None:
            qemu_log_fh.close()
        shutil.rmtree(work_dir, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
