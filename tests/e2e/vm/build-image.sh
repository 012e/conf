#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "usage: $0 <gnome|kde> <output-qcow2>" >&2
  exit 2
}

if (($# != 2)); then
  usage
fi

DE="$1"
OUT_IMG="$2"

case "$DE" in
  gnome|kde) ;;
  *)
    echo "error: invalid desktop environment '$DE' (expected gnome or kde)" >&2
    usage
    ;;
esac

for cmd in qemu-system-x86_64 qemu-img cloud-localds curl ssh ssh-keygen; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "error: required host command '$cmd' not found in PATH" >&2
    exit 1
  fi
done

if [[ ! -r /dev/kvm || ! -w /dev/kvm ]]; then
  echo "error: /dev/kvm is not readable/writable (KVM acceleration required)" >&2
  exit 1
fi

WORK_DIR="$(mktemp -d /tmp/conf-e2e-vm-build-XXXXXX)"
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

SSH_PORT="$(pick_free_port)"
BASE_URL="${CONF_E2E_DEBIAN_IMAGE_URL:-https://cloud.debian.org/images/cloud/trixie/latest/debian-13-generic-amd64.qcow2}"
BUILD_IMG="${WORK_DIR}/build.qcow2"

if [[ -n "${CONF_E2E_BASE_QCOW2:-}" && -f "${CONF_E2E_BASE_QCOW2}" ]]; then
  echo "=== Using local Debian base image ${CONF_E2E_BASE_QCOW2} ==="
  cp "${CONF_E2E_BASE_QCOW2}" "$BUILD_IMG"
else
  echo "=== Downloading Debian Trixie generic cloud image ==="
  T0=$(date +%s)
  curl -fSL --retry 3 -o "$BUILD_IMG" "$BASE_URL"
  echo "Downloaded in $(( $(date +%s) - T0 ))s"
fi

qemu-img resize "$BUILD_IMG" 16G >/dev/null

ssh-keygen -t ed25519 -N "" -f "${WORK_DIR}/id_ed25519" -q
PUBKEY="$(cat "${WORK_DIR}/id_ed25519.pub")"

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
EOF

cat > "${WORK_DIR}/meta-data" <<EOF
instance-id: conf-e2e-build-${DE}-$$
local-hostname: conf-e2e-${DE}
EOF

cloud-localds "${WORK_DIR}/seed.iso" "${WORK_DIR}/user-data" "${WORK_DIR}/meta-data"

VM_CPUS="${CONF_E2E_VM_CPUS:-$(nproc)}"
if ((VM_CPUS > 4)); then
  VM_CPUS=4
fi
VM_MEM="${CONF_E2E_VM_MEM:-4G}"

echo "=== Booting provisioning VM for ${DE} (cpus=${VM_CPUS}, mem=${VM_MEM}, ssh_port=${SSH_PORT}) ==="
qemu-system-x86_64 \
  -enable-kvm \
  -cpu host \
  -smp "$VM_CPUS" \
  -m "$VM_MEM" \
  -vga none \
  -device virtio-vga,max_outputs=2,xres=1920,yres=1080 \
  -drive file="$BUILD_IMG",format=qcow2,if=virtio,discard=unmap \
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

T_BOOT=$(date +%s)
READY=0
for _ in $(seq 1 90); do
  if ssh "${SSH_OPTS[@]}" tester@127.0.0.1 "true" 2>/dev/null; then
    READY=1
    break
  fi
  sleep 1
done

if ((READY != 1)); then
  echo "error: provisioning VM did not become SSH-ready" >&2
  tail -n 100 "${WORK_DIR}/serial.log" >&2 || true
  exit 1
fi
echo "Provisioning VM SSH ready in $(( $(date +%s) - T_BOOT ))s"

echo "=== Installing ${DE} desktop stack inside VM ==="
T_INST=$(date +%s)
ssh "${SSH_OPTS[@]}" tester@127.0.0.1 DE="$DE" bash -s <<'EOF'
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

sudo apt-get update -qq

COMMON_PKGS=(
  alsa-utils
  bluez
  dbus-user-session
  dconf-cli
  feh
  gsettings-desktop-schemas
  libasound2-plugins
  libegl-mesa0
  libgl1-mesa-dri
  libglib2.0-bin
  libnotify-bin
  pipewire
  pipewire-pulse
  power-profiles-daemon
  pulseaudio-utils
  upower
  wireplumber
  x11-xkb-utils
  x11-xserver-utils
  xdg-user-dirs
  xdg-utils
  xinput
  xkb-data
  xserver-xorg-core
  xserver-xorg-input-libinput
  xwallpaper
  xwayland
)

if [[ "$DE" == "gnome" ]]; then
  DE_PKGS=(
    gdm3
    gnome-session
    gnome-session-xsession
    gnome-settings-daemon
    gnome-shell
    mutter
  )
else
  DE_PKGS=(
    kscreen
    kwin-wayland
    kwin-x11
    plasma-workspace
    powerdevil
    qdbus-qt6
    sddm
  )
fi

sudo apt-get install -y -qq --no-install-recommends "${COMMON_PKGS[@]}" "${DE_PKGS[@]}"

# Load virtual hardware modules automatically on every boot.
sudo tee /etc/modules-load.d/conf-e2e.conf >/dev/null <<'MODS'
snd-dummy
hci_vhci
mac80211_hwsim
MODS

# Keep display manager disabled in the golden base image; per-run cloud-init
# configures x11 vs wayland autologin and starts the DM cleanly at boot.
if [[ "$DE" == "gnome" ]]; then
  sudo systemctl disable gdm3 gdm display-manager 2>/dev/null || true
else
  sudo systemctl disable sddm display-manager 2>/dev/null || true
fi

sudo systemctl enable upower.service power-profiles-daemon.service 2>/dev/null || true
sudo systemctl set-default graphical.target

# Route ALSA default ctl/pcm to the live systemd pipewire-pulse daemon.
cat > /home/tester/.asoundrc <<'ASOUND'
pcm.!default {
  type pulse
}
ctl.!default {
  type pulse
}
ASOUND
chown tester:tester /home/tester/.asoundrc

# Remove provisioning SSH keys & cloud-init state so each ephemeral clone runs cloud-init fresh,
# then trigger clean poweroff in this same SSH session.
sudo rm -f /home/tester/.ssh/authorized_keys /root/.ssh/authorized_keys
sudo apt-get clean
sudo rm -rf /var/lib/apt/lists/*
sudo cloud-init clean --logs --seed
sudo fstrim -av || true
sync
sudo systemd-run --on-active=1s --unit=conf-e2e-poweroff /bin/systemctl poweroff >/dev/null 2>&1 || sudo nohup systemctl poweroff >/dev/null 2>&1 &
EOF
echo "Installed ${DE} desktop stack in $(( $(date +%s) - T_INST ))s"

echo "=== Waiting for provisioning VM to power off cleanly ==="

for _ in $(seq 1 90); do
  if ! kill -0 "$QEMU_PID" 2>/dev/null; then
    break
  fi
  sleep 0.5
done

if kill -0 "$QEMU_PID" 2>/dev/null; then
  echo "error: provisioning VM did not power off cleanly" >&2
  exit 1
fi
QEMU_PID=""

mkdir -p "$(dirname "$OUT_IMG")"
TMP_OUT="${OUT_IMG}.tmp.$$"
echo "=== Repacking compact golden image ${OUT_IMG} ==="
qemu-img convert -O qcow2 "$BUILD_IMG" "$TMP_OUT"
mv -f "$TMP_OUT" "$OUT_IMG"
ls -lh "$OUT_IMG"
