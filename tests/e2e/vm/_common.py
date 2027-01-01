"""Shared helpers for ephemeral KVM desktop E2E VM scripts."""

from __future__ import annotations

import os
import shutil
import signal
import socket
import subprocess
import sys
import time
from collections import deque
from pathlib import Path
from typing import NoReturn


def die(message: str, code: int = 1) -> NoReturn:
    print(f"error: {message}", file=sys.stderr, flush=True)
    raise SystemExit(code)


def check_host_requirements(required_cmds: tuple[str, ...]) -> None:
    for cmd in required_cmds:
        if shutil.which(cmd) is None:
            die(f"required host command '{cmd}' not found in PATH")
    if not os.access("/dev/kvm", os.R_OK | os.W_OK):
        die("/dev/kvm is not readable/writable (KVM acceleration required)")


def pick_free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def get_vm_cpus() -> int:
    raw = os.environ.get("CONF_E2E_VM_CPUS")
    if raw:
        try:
            cpus = int(raw)
        except ValueError:
            die(f"CONF_E2E_VM_CPUS must be an integer (got '{raw}')", code=2)
    else:
        cpus = os.cpu_count() or 1
    if cpus < 1:
        die(f"CONF_E2E_VM_CPUS must be >= 1 (got '{cpus}')", code=2)
    return min(cpus, 4)


def common_ssh_opts(key_path: Path) -> list[str]:
    return [
        "-o",
        "StrictHostKeyChecking=no",
        "-o",
        "UserKnownHostsFile=/dev/null",
        "-o",
        "ConnectTimeout=3",
        "-o",
        "BatchMode=yes",
        "-o",
        "LogLevel=ERROR",
        "-i",
        str(key_path),
    ]


def tail_file(path: Path, lines: int = 100) -> None:
    try:
        with path.open("r", encoding="utf-8", errors="replace") as fh:
            for line in deque(fh, maxlen=lines):
                sys.stderr.write(line)
        sys.stderr.flush()
    except OSError:
        pass


def stop_process(proc: subprocess.Popen[bytes] | None) -> None:
    if proc is None or proc.poll() is not None:
        return
    proc.terminate()
    try:
        proc.wait(timeout=10)
    except subprocess.TimeoutExpired:
        proc.kill()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            pass


def install_signal_handlers() -> None:
    def _handle(signum: int, _frame: object) -> None:
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, _handle)
    signal.signal(signal.SIGINT, _handle)


def tester_user_cloud_config(pubkey: str) -> str:
    return (
        "#cloud-config\n"
        # Otherwise the user's groups become normal ones, and packages that need them as
        # system groups, such as network-manager, fail to install.
        "bootcmd:\n"
        "  - groupadd -f -r netdev\n"
        "  - groupadd -f -r bluetooth\n"
        "users:\n"
        "  - name: tester\n"
        '    uid: "1000"\n'
        "    sudo: ALL=(ALL) NOPASSWD:ALL\n"
        "    groups: sudo,video,audio,render,input,netdev,bluetooth\n"
        "    shell: /bin/bash\n"
        "    lock_passwd: false\n"
        "    plain_text_passwd: tester\n"
        "    ssh_authorized_keys:\n"
        f"      - {pubkey}\n"
    )


def build_qemu_cmd(
    *,
    disk_img: Path,
    seed_iso: Path,
    ssh_port: int,
    vm_cpus: int,
    vm_mem: str,
    serial_log: Path,
    discard_unmap: bool = False,
) -> list[str]:
    disk_drive = f"file={disk_img},format=qcow2,if=virtio"
    if discard_unmap:
        disk_drive += ",discard=unmap"
    return [
        "qemu-system-x86_64",
        "-enable-kvm",
        "-cpu",
        "host",
        "-smp",
        str(vm_cpus),
        "-m",
        vm_mem,
        "-vga",
        "none",
        "-device",
        "virtio-vga,id=video0,max_outputs=2,xres=1920,yres=1080",
        "-drive",
        disk_drive,
        "-drive",
        f"file={seed_iso},format=raw,if=virtio",
        "-netdev",
        f"user,id=net0,hostfwd=tcp:127.0.0.1:{ssh_port}-:22",
        "-device",
        "virtio-net-pci,netdev=net0",
        "-display",
        "none",
        "-serial",
        f"file:{serial_log}",
    ]


def wait_for_ssh(
    qemu_proc: subprocess.Popen[bytes],
    ssh_opts: list[str],
    qemu_log: Path,
    serial_log: Path,
    timeout_secs: int = 90,
) -> bool:
    for _ in range(timeout_secs):
        if qemu_proc.poll() is not None:
            print(
                "error: QEMU exited prematurely while booting",
                file=sys.stderr,
                flush=True,
            )
            tail_file(qemu_log)
            tail_file(serial_log)
            return False
        res = subprocess.run(
            ["ssh", *ssh_opts, "tester@127.0.0.1", "true"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        if res.returncode == 0:
            return True
        time.sleep(1)

    print("error: VM did not become SSH-ready", file=sys.stderr, flush=True)
    tail_file(serial_log)
    return False
