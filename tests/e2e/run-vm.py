#!/usr/bin/env python3
"""Boot an ephemeral KVM VM and run the system service E2E tests inside it."""

from __future__ import annotations

import argparse
import os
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

# Runs in the guest: waits for the boot to finish and for audio, then runs the tests.
GUEST_SCRIPT = r"""
export XDG_RUNTIME_DIR="/run/user/$(id -u)"
export DBUS_SESSION_BUS_ADDRESS="unix:path=$XDG_RUNTIME_DIR/bus"
# Reports "degraded" as a failure, which the tests do not care about.
timeout 180 systemctl is-system-running --wait

# The first calls start PipeWire. conf only selects wpctl once there is a default sink.
for _ in $(seq 60); do
    pactl info >/dev/null 2>&1 &&
        wpctl get-volume @DEFAULT_AUDIO_SINK@ >/dev/null 2>&1 && break
    sleep 1
done

CONF_BIN=/tmp/conf-e2e/conf CONF_E2E_VM=1 CONF_E2E_STRICT=1 \
    /tmp/conf-e2e/e2e.test -test.v -test.count=1
status=$?

if [ "$status" -ne 0 ]; then
    echo "=== Guest diagnostics ==="
    systemctl --failed --no-pager
    wpctl status
    sudo journalctl -b --no-pager -n 300
fi >&2
exit "$status"
"""


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Run the E2E tests inside an ephemeral headless KVM VM."
    )
    parser.add_argument(
        "base_qcow2",
        nargs="?",
        type=Path,
        default=REPO_ROOT / ".cache" / "e2e-vm" / "conf-e2e-vm.qcow2",
        help="Path to the golden base qcow2 image (built if missing)",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    install_signal_handlers()
    base_img: Path = parse_args(argv).base_qcow2

    check_host_requirements(REQUIRED_CMDS)

    if not base_img.is_file():
        print(
            f"=== Golden VM image {base_img} not found; building it now ===",
            flush=True,
        )
        subprocess.run(
            [str(SCRIPT_DIR / "vm" / "build-image.py"), str(base_img)],
            check=True,
        )

    base_img = base_img.resolve()
    work_dir = Path(tempfile.mkdtemp(prefix="conf-e2e-vm-"))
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

        print("=== Preparing ephemeral CoW overlay and cloud-init seed ===", flush=True)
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
        user_data.write_text(tester_user_cloud_config(pubkey), encoding="utf-8")

        meta_data = work_dir / "meta-data"
        meta_data.write_text(
            f"instance-id: conf-e2e-{os.getpid()}\nlocal-hostname: conf-e2e\n",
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
            f"=== Booting KVM VM (cpus={vm_cpus}, mem={vm_mem}, "
            f"ssh_port={ssh_port}) ===",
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

        print(f"VM SSH ready in {int(time.monotonic() - t_boot)}s", flush=True)

        subprocess.run(
            ["ssh", *ssh_opts, "tester@127.0.0.1", "mkdir -p /tmp/conf-e2e"],
            check=True,
        )
        subprocess.run(
            [
                "scp",
                *scp_opts,
                str(conf_bin),
                str(e2e_test_bin),
                "tester@127.0.0.1:/tmp/conf-e2e/",
            ],
            check=True,
        )

        return subprocess.run(
            ["ssh", *ssh_opts, "tester@127.0.0.1", "bash -s"],
            input=GUEST_SCRIPT.encode("utf-8"),
            check=False,
        ).returncode
    except subprocess.CalledProcessError as exc:
        return exc.returncode or 1
    finally:
        stop_process(qemu_proc)
        if qemu_log_fh is not None:
            qemu_log_fh.close()
        shutil.rmtree(work_dir, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
