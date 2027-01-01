#!/usr/bin/env python3
"""Build the golden Debian Trixie KVM image of the system VM."""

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

sys.path.insert(0, str(Path(__file__).resolve().parent))

from _common import (
    build_qemu_cmd,
    check_host_requirements,
    common_ssh_opts,
    die,
    get_vm_cpus,
    install_signal_handlers,
    pick_free_port,
    stop_process,
    tester_user_cloud_config,
    wait_for_ssh,
)

DEFAULT_BASE_URL = (
    "https://cloud.debian.org/images/cloud/trixie/latest/debian-13-generic-amd64.qcow2"
)
REQUIRED_CMDS = (
    "qemu-system-x86_64",
    "qemu-img",
    "cloud-localds",
    "curl",
    "ssh",
    "ssh-keygen",
)

# Installed without recommends, so every needed package must be listed.
PACKAGES = (
    "dbus-user-session",
    "dnsmasq-base",
    "hostapd",
    "iw",
    "iwd",
    "network-manager",
    "pipewire",
    "pipewire-pulse",
    "polkitd",
    "power-profiles-daemon",
    "pulseaudio-utils",
    "upower",
    "wireplumber",
    "wpasupplicant",
    "xdg-user-dirs",
    "xdg-utils",
)

PROVISION_SCRIPT = r"""set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

sudo apt-get update -qq

read -ra PKG_LIST <<<"$PKGS"
sudo apt-get install -y -qq --no-install-recommends "${PKG_LIST[@]}"

# Load virtual hardware modules automatically on every boot.
sudo tee /etc/modules-load.d/conf-e2e.conf >/dev/null <<'MODS'
snd-dummy
mac80211_hwsim
MODS

# Both are wanted by graphical.target.
sudo systemctl enable upower.service power-profiles-daemon.service
sudo systemctl set-default graphical.target

# NetworkManager may only manage the simulated radio, never the card that SSH uses.
sudo tee /etc/NetworkManager/conf.d/conf-e2e.conf >/dev/null <<'NM'
[keyfile]
unmanaged-devices=*,except:type:wifi
NM
# The tests start one Wi-Fi service at a time. iwd is masked too, because D-Bus would
# start it for `conf doctor`.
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

CLEANUP_SCRIPT = r"""
# Remove provisioning SSH keys & cloud-init state so each ephemeral clone runs cloud-init fresh,
# then trigger clean poweroff in this same SSH session.
sudo rm -f /home/tester/.ssh/authorized_keys /root/.ssh/authorized_keys
sudo apt-get clean
sudo rm -rf /var/lib/apt/lists/*
sudo cloud-init clean --logs --seed
sudo fstrim -av || true
sync
sudo systemd-run --on-active=1s --unit=conf-e2e-poweroff /bin/systemctl poweroff >/dev/null 2>&1 || sudo nohup systemctl poweroff >/dev/null 2>&1 &
"""


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Build the golden Debian Trixie KVM image for the E2E tests."
    )
    parser.add_argument("output_qcow2", type=Path, help="Output qcow2 image path")
    return parser.parse_args(argv)


def format_size(size_bytes: int) -> str:
    value = float(size_bytes)
    for unit in ("B", "K", "M", "G", "T"):
        if value < 1024 or unit == "T":
            return f"{int(value)}B" if unit == "B" else f"{value:.1f}{unit}"
        value /= 1024
    return f"{size_bytes}B"


def main(argv: list[str] | None = None) -> int:
    install_signal_handlers()
    args = parse_args(argv)
    out_img: Path = args.output_qcow2

    check_host_requirements(REQUIRED_CMDS)

    ssh_port = pick_free_port()
    base_url = os.environ.get("CONF_E2E_DEBIAN_IMAGE_URL") or DEFAULT_BASE_URL
    local_base = os.environ.get("CONF_E2E_BASE_QCOW2", "")
    vm_cpus = get_vm_cpus()
    vm_mem = os.environ.get("CONF_E2E_VM_MEM") or "4G"

    work_dir = Path(tempfile.mkdtemp(prefix="conf-e2e-vm-build-"))
    qemu_proc: subprocess.Popen[bytes] | None = None
    qemu_log_fh = None

    try:
        build_img = work_dir / "build.qcow2"
        if local_base and Path(local_base).is_file():
            print(f"=== Using local Debian base image {local_base} ===", flush=True)
            shutil.copy2(local_base, build_img)
        else:
            print("=== Downloading Debian Trixie generic cloud image ===", flush=True)
            t0 = time.monotonic()
            subprocess.run(
                ["curl", "-fSL", "--retry", "3", "-o", str(build_img), base_url],
                check=True,
            )
            print(f"Downloaded in {int(time.monotonic() - t0)}s", flush=True)

        subprocess.run(
            ["qemu-img", "resize", str(build_img), "16G"],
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
            f"instance-id: conf-e2e-build-{os.getpid()}\nlocal-hostname: conf-e2e\n",
            encoding="utf-8",
        )

        seed_iso = work_dir / "seed.iso"
        subprocess.run(
            ["cloud-localds", str(seed_iso), str(user_data), str(meta_data)],
            check=True,
        )

        serial_log = work_dir / "serial.log"
        qemu_log = work_dir / "qemu.log"
        print(
            "=== Booting provisioning VM "
            f"(cpus={vm_cpus}, mem={vm_mem}, ssh_port={ssh_port}) ===",
            flush=True,
        )
        qemu_log_fh = qemu_log.open("wb")
        qemu_proc = subprocess.Popen(
            build_qemu_cmd(
                disk_img=build_img,
                seed_iso=seed_iso,
                ssh_port=ssh_port,
                vm_cpus=vm_cpus,
                vm_mem=vm_mem,
                serial_log=serial_log,
                discard_unmap=True,
            ),
            stdin=subprocess.DEVNULL,
            stdout=qemu_log_fh,
            stderr=subprocess.STDOUT,
        )

        opts = [*common_ssh_opts(key_path), "-p", str(ssh_port)]
        t_boot = time.monotonic()
        if not wait_for_ssh(qemu_proc, opts, qemu_log, serial_log):
            return 1

        print(
            f"Provisioning VM SSH ready in {int(time.monotonic() - t_boot)}s",
            flush=True,
        )
        print("=== Installing packages inside VM ===", flush=True)
        t_inst = time.monotonic()
        script = PROVISION_SCRIPT + CLEANUP_SCRIPT
        remote_env = f"PKGS={shlex.quote(' '.join(PACKAGES))}"
        subprocess.run(
            ["ssh", *opts, "tester@127.0.0.1", f"{remote_env} bash -s"],
            input=script.encode("utf-8"),
            check=True,
        )
        print(f"Installed in {int(time.monotonic() - t_inst)}s", flush=True)

        print("=== Waiting for provisioning VM to power off cleanly ===", flush=True)
        try:
            qemu_proc.wait(timeout=45)
        except subprocess.TimeoutExpired:
            die("provisioning VM did not power off cleanly")
        qemu_proc = None

        out_img.parent.mkdir(parents=True, exist_ok=True)
        tmp_out = out_img.with_name(f"{out_img.name}.tmp.{os.getpid()}")
        print(f"=== Repacking compact golden image {out_img} ===", flush=True)
        try:
            subprocess.run(
                ["qemu-img", "convert", "-O", "qcow2", str(build_img), str(tmp_out)],
                check=True,
            )
            os.replace(tmp_out, out_img)
        except BaseException:
            tmp_out.unlink(missing_ok=True)
            raise

        size = format_size(out_img.stat().st_size)
        print(f"{out_img} ({size})", flush=True)
        return 0
    except subprocess.CalledProcessError as exc:
        return exc.returncode or 1
    finally:
        stop_process(qemu_proc)
        if qemu_log_fh is not None:
            qemu_log_fh.close()
        shutil.rmtree(work_dir, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
