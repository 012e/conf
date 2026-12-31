#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "usage: $0 <gnome|kde> <x11|wayland> [base-qcow2]" >&2
  exit 2
}

if (($# < 2 || $# > 3)); then
  usage
fi

DE="$1"
SESSION="$2"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
BASE_IMG="${3:-${REPO_ROOT}/.cache/e2e-vm/conf-e2e-vm-${DE}.qcow2}"

case "$DE" in
  gnome|kde) ;;
  *)
    echo "error: invalid desktop environment '$DE' (expected gnome or kde)" >&2
    usage
    ;;
esac

case "$SESSION" in
  x11|wayland) ;;
  *)
    echo "error: invalid session type '$SESSION' (expected x11 or wayland)" >&2
    usage
    ;;
esac

for cmd in go qemu-system-x86_64 qemu-img cloud-localds ssh scp ssh-keygen; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "error: required host command '$cmd' not found in PATH" >&2
    exit 1
  fi
done

if [[ ! -r /dev/kvm || ! -w /dev/kvm ]]; then
  echo "error: /dev/kvm is not readable/writable (KVM acceleration required)" >&2
  exit 1
fi

if [[ ! -f "$BASE_IMG" ]]; then
  echo "=== Golden VM image ${BASE_IMG} not found; building it now ==="
  "${SCRIPT_DIR}/vm/build-image.sh" "$DE" "$BASE_IMG"
fi

BASE_IMG="$(realpath "$BASE_IMG")"

WORK_DIR="$(mktemp -d /tmp/conf-e2e-desktop-XXXXXX)"
QEMU_PID=""

cleanup() {
  local rc=$?
  set +e
  if [[ -n "$QEMU_PID" ]] && kill -0 "$QEMU_PID" 2>/dev/null; then
    kill "$QEMU_PID" 2>/dev/null || true
    wait "$QEMU_PID" 2>/dev/null || true
  fi
  rm -rf "$WORK_DIR"
  exit "$rc"
}
trap cleanup EXIT

pick_free_port() {
  python3 -c '
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
'
}

echo "=== Building static conf and E2E test binaries on host ==="
(
  cd "$REPO_ROOT"
  CGO_ENABLED=0 go build -o "${WORK_DIR}/conf" .
  CGO_ENABLED=0 go test -c -tags=e2e -o "${WORK_DIR}/e2e.test" ./tests/e2e
)

echo "=== Preparing ephemeral CoW overlay and cloud-init seed (${DE}/${SESSION}) ==="
OVERLAY_IMG="${WORK_DIR}/overlay.qcow2"
qemu-img create -f qcow2 -F qcow2 -b "$BASE_IMG" "$OVERLAY_IMG" >/dev/null

ssh-keygen -t ed25519 -N "" -f "${WORK_DIR}/id_ed25519" -q
PUBKEY="$(cat "${WORK_DIR}/id_ed25519.pub")"

if [[ "$DE" == "gnome" ]]; then
  WAYLAND_ENABLE="true"
  if [[ "$SESSION" == "x11" ]]; then
    WAYLAND_ENABLE="false"
  fi
  cat > "${WORK_DIR}/user-data" <<EOF
#cloud-config
users:
  - name: tester
    uid: "1000"
    sudo: ALL=(ALL) NOPASSWD:ALL
    groups: sudo,video,audio,render,input,netdev,bluetooth
    shell: /bin/bash
    lock_passwd: false
    plain_text_passwd: tester
    ssh_authorized_keys:
      - ${PUBKEY}
write_files:
  - path: /etc/gdm3/daemon.conf
    permissions: '0644'
    content: |
      [daemon]
      AutomaticLoginEnable=true
      AutomaticLogin=tester
      WaylandEnable=${WAYLAND_ENABLE}
runcmd:
  - systemctl start --no-block gdm3
EOF
else
  if [[ "$SESSION" == "wayland" ]]; then
    SDDM_SESSION_CMD='basename "$(ls /usr/share/wayland-sessions/*plasma*.desktop 2>/dev/null | head -n1)" .desktop'
  else
    SDDM_SESSION_CMD='basename "$(ls /usr/share/xsessions/*plasma*.desktop 2>/dev/null | head -n1)" .desktop'
  fi
  cat > "${WORK_DIR}/user-data" <<EOF
#cloud-config
users:
  - name: tester
    uid: "1000"
    sudo: ALL=(ALL) NOPASSWD:ALL
    groups: sudo,video,audio,render,input,netdev,bluetooth
    shell: /bin/bash
    lock_passwd: false
    plain_text_passwd: tester
    ssh_authorized_keys:
      - ${PUBKEY}
runcmd:
  - |
    mkdir -p /etc/sddm.conf.d
    SESS="\$($SDDM_SESSION_CMD)"
    printf '[Autologin]\nUser=tester\nSession=%s\n' "\${SESS}" > /etc/sddm.conf.d/autologin.conf
    systemctl start --no-block sddm
EOF
fi

cat > "${WORK_DIR}/meta-data" <<EOF
instance-id: conf-e2e-${DE}-${SESSION}-$$
local-hostname: conf-e2e-${DE}-${SESSION}
EOF

cloud-localds "${WORK_DIR}/seed.iso" "${WORK_DIR}/user-data" "${WORK_DIR}/meta-data"

SSH_PORT="$(pick_free_port)"
VM_CPUS="${CONF_E2E_VM_CPUS:-$(nproc)}"
if ((VM_CPUS > 4)); then
  VM_CPUS=4
fi
VM_MEM="${CONF_E2E_VM_MEM:-4G}"

echo "=== Booting KVM desktop VM (${DE}/${SESSION}, cpus=${VM_CPUS}, mem=${VM_MEM}, ssh_port=${SSH_PORT}) ==="
T_BOOT=$(date +%s)
qemu-system-x86_64 \
  -enable-kvm \
  -cpu host \
  -smp "$VM_CPUS" \
  -m "$VM_MEM" \
  -vga none \
  -device virtio-vga,max_outputs=2,xres=1920,yres=1080 \
  -drive file="$OVERLAY_IMG",format=qcow2,if=virtio \
  -drive file="${WORK_DIR}/seed.iso",format=raw,if=virtio \
  -netdev "user,id=net0,hostfwd=tcp:127.0.0.1:${SSH_PORT}-:22" \
  -device virtio-net-pci,netdev=net0 \
  -display none \
  -serial "file:${WORK_DIR}/serial.log" \
  -daemonize \
  -pidfile "${WORK_DIR}/qemu.pid"

QEMU_PID="$(cat "${WORK_DIR}/qemu.pid")"

SSH_OPTS=(
  -o StrictHostKeyChecking=no
  -o UserKnownHostsFile=/dev/null
  -o ConnectTimeout=3
  -o BatchMode=yes
  -o LogLevel=ERROR
  -i "${WORK_DIR}/id_ed25519"
  -p "$SSH_PORT"
)

SCP_OPTS=(
  -o StrictHostKeyChecking=no
  -o UserKnownHostsFile=/dev/null
  -o ConnectTimeout=3
  -o BatchMode=yes
  -o LogLevel=ERROR
  -i "${WORK_DIR}/id_ed25519"
  -P "$SSH_PORT"
)

READY=0
for _ in $(seq 1 90); do
  if ssh "${SSH_OPTS[@]}" tester@127.0.0.1 "true" 2>/dev/null; then
    READY=1
    break
  fi
  sleep 1
done

if ((READY != 1)); then
  echo "error: desktop VM did not become SSH-ready" >&2
  tail -n 100 "${WORK_DIR}/serial.log" >&2 || true
  exit 1
fi
echo "Desktop VM SSH ready in $(( $(date +%s) - T_BOOT ))s"

ssh "${SSH_OPTS[@]}" tester@127.0.0.1 "mkdir -p /tmp/conf-e2e"
scp "${SCP_OPTS[@]}" \
  "${WORK_DIR}/conf" \
  "${WORK_DIR}/e2e.test" \
  "${SCRIPT_DIR}/vm/guest-run.sh" \
  tester@127.0.0.1:/tmp/conf-e2e/

ssh "${SSH_OPTS[@]}" tester@127.0.0.1 \
  "chmod +x /tmp/conf-e2e/conf /tmp/conf-e2e/e2e.test /tmp/conf-e2e/guest-run.sh && \
   CONF_E2E_DE=${DE} \
   CONF_E2E_SESSION=${SESSION} \
   CONF_BIN=/tmp/conf-e2e/conf \
   CONF_E2E_TEST_BIN=/tmp/conf-e2e/e2e.test \
   /tmp/conf-e2e/guest-run.sh"
