#!/usr/bin/env bash
set -euo pipefail

DE="${CONF_E2E_DE:-}"
SESSION="${CONF_E2E_SESSION:-}"
CONF_BIN="${CONF_BIN:-/tmp/conf-e2e/conf}"
TEST_BIN="${CONF_E2E_TEST_BIN:-/tmp/conf-e2e/e2e.test}"

case "$DE" in
  gnome|kde) ;;
  *)
    echo "error: CONF_E2E_DE must be 'gnome' or 'kde' (got '${DE}')" >&2
    exit 2
    ;;
esac

case "$SESSION" in
  x11|wayland) ;;
  *)
    echo "error: CONF_E2E_SESSION must be 'x11' or 'wayland' (got '${SESSION}')" >&2
    exit 2
    ;;
esac

export XDG_RUNTIME_DIR="/run/user/$(id -u)"
export DBUS_SESSION_BUS_ADDRESS="unix:path=${XDG_RUNTIME_DIR}/bus"

LOG_DIR="$(mktemp -d /tmp/conf-e2e-guest-logs-XXXXXX)"
PW_LB_PIDS=()

dump_diagnostics() {
  echo "=== Guest diagnostics (${DE}/${SESSION}) ===" >&2
  loginctl list-sessions --no-pager >&2 || true
  local sid
  sid="$(loginctl list-sessions --no-legend 2>/dev/null | awk '$3=="tester" && $4=="seat0"{print $1; exit}')"
  if [[ -n "$sid" ]]; then
    loginctl show-session "$sid" -p Id -p Name -p Type -p Class -p Seat -p Active -p State -p Desktop >&2 || true
  fi
  echo "--- systemctl --user show-environment ---" >&2
  systemctl --user show-environment >&2 || true
  echo "--- wpctl status ---" >&2
  wpctl status >&2 || true
  echo "--- pactl list short sinks ---" >&2
  pactl list short sinks >&2 || true
  local f
  shopt -s nullglob
  for f in "$LOG_DIR"/*.log; do
    if [[ -s "$f" ]]; then
      echo "--- $f ---" >&2
      cat "$f" >&2
    fi
  done
  shopt -u nullglob
  echo "--- journalctl (last 80 lines) ---" >&2
  sudo journalctl -b --no-pager -n 80 >&2 || true
}

cleanup() {
  local rc=$?
  set +e
  if ((rc != 0)); then
    dump_diagnostics
  fi
  local pid
  for pid in "${PW_LB_PIDS[@]}"; do
    [[ -n "$pid" ]] && kill "$pid" 2>/dev/null
  done
  rm -rf "$LOG_DIR"
  exit "$rc"
}
trap cleanup EXIT

dbus_has_owner() {
  local name="$1"
  dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
    /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner \
    "string:${name}" 2>/dev/null | grep -q "boolean true"
}

seat0_session_ready() {
  local sid stype active
  sid="$(loginctl list-sessions --no-legend 2>/dev/null | awk '$3=="tester" && $4=="seat0"{print $1; exit}')"
  [[ -n "$sid" ]] || return 1
  stype="$(loginctl show-session "$sid" -p Type --value 2>/dev/null || true)"
  active="$(loginctl show-session "$sid" -p Active --value 2>/dev/null || true)"
  [[ "$stype" == "$SESSION" && "$active" == "yes" ]]
}

wait_for() {
  local desc="$1"
  local attempts="$2"
  shift 2
  for _ in $(seq 1 "$attempts"); do
    if "$@" >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.5
  done
  echo "error: timed out waiting for $desc" >&2
  return 1
}

echo "=== Waiting for real ${DE}/${SESSION} graphical session on seat0 ==="
TARGET_DBUS="org.gnome.Shell"
POWER_DBUS="org.gnome.SettingsDaemon.Power"
if [[ "$DE" == "kde" ]]; then
  TARGET_DBUS="org.kde.KWin"
  POWER_DBUS="org.kde.Solid.PowerManagement"
fi

wait_for "active seat0 ${SESSION} logind session" 120 seat0_session_ready
wait_for "session D-Bus socket (${XDG_RUNTIME_DIR}/bus)" 60 test -S "${XDG_RUNTIME_DIR}/bus"
wait_for "${TARGET_DBUS} on session D-Bus" 120 dbus_has_owner "$TARGET_DBUS"
wait_for "${POWER_DBUS} on session D-Bus" 120 dbus_has_owner "$POWER_DBUS"

# Give session environment import a beat to settle (DISPLAY / WAYLAND_DISPLAY / XAUTHORITY).
wait_for "graphical session environment variables" 40 bash -c '
  env_out="$(systemctl --user show-environment 2>/dev/null)"
  if [[ "'"$SESSION"'" == "wayland" ]]; then
    grep -q "^WAYLAND_DISPLAY=" <<<"$env_out"
  else
    grep -q "^DISPLAY=" <<<"$env_out"
  fi
'

# Import all relevant live session environment variables from systemd --user.
while IFS='=' read -r k v; do
  case "$k" in
    DISPLAY|WAYLAND_DISPLAY|XAUTHORITY|XDG_CURRENT_DESKTOP|XDG_SESSION_TYPE|XDG_SESSION_DESKTOP|XDG_SESSION_ID|XDG_SEAT|XDG_VTNR|DESKTOP_SESSION|KDE_FULL_SESSION|KDE_SESSION_VERSION|QT_QPA_PLATFORM)
      export "${k}=${v}"
      ;;
  esac
done < <(systemctl --user show-environment)

# Ensure XDG_SESSION_ID is exported from logind seat0 session if not already imported.
if [[ -z "${XDG_SESSION_ID:-}" ]]; then
  XDG_SESSION_ID="$(loginctl list-sessions --no-legend 2>/dev/null | awk '$3=="tester" && $4=="seat0"{print $1; exit}')"
  export XDG_SESSION_ID
fi

echo "=== Live desktop session environment ==="
env | grep -E '^(CONF_E2E_|DISPLAY|WAYLAND_DISPLAY|XAUTHORITY|XDG_|DESKTOP_SESSION|DBUS_SESSION_BUS_ADDRESS)' | sort

echo "=== Waiting for systemd PipeWire / WirePlumber / pipewire-pulse ==="
wait_for "pipewire-pulse (pactl info)" 60 pactl info
wait_for "WirePlumber (wpctl status)" 60 wpctl status

# Provision two named PipeWire null sinks and two sources on the real systemd PipeWire
# instance (alongside the real snd-dummy ALSA hardware card) so audio switching, matching,
# and keepalive volume/mute tests exercise both pactl and wpctl natively in one pass.
pw-cli create-node adapter \
  '{ factory.name=support.null-audio-sink node.name=e2e_speakers node.description="E2E_Speakers" media.class=Audio/Sink object.linger=true audio.position=[FL FR] }' \
  >"$LOG_DIR/pw-nodes.log" 2>&1
pw-cli create-node adapter \
  '{ factory.name=support.null-audio-sink node.name=e2e_headphones node.description="E2E_Headphones" media.class=Audio/Sink object.linger=true audio.position=[FL FR] }' \
  >>"$LOG_DIR/pw-nodes.log" 2>&1
pw-cli create-node adapter \
  '{ factory.name=support.null-audio-sink node.name=e2e_mic_a node.description="E2E_Mic_A" media.class=Audio/Source object.linger=true audio.position=[FL FR] }' \
  >>"$LOG_DIR/pw-nodes.log" 2>&1
pw-cli create-node adapter \
  '{ factory.name=support.null-audio-sink node.name=e2e_mic_b node.description="E2E_Mic_B" media.class=Audio/Source object.linger=true audio.position=[FL FR] }' \
  >>"$LOG_DIR/pw-nodes.log" 2>&1

wait_for "e2e_speakers sink in pipewire-pulse" 40 bash -c 'pactl list short sinks | grep -q e2e_speakers'
wait_for "e2e_mic_a source in pipewire-pulse" 40 bash -c 'pactl list short sources | grep -q e2e_mic_a'

pactl set-default-sink e2e_speakers
pactl set-default-source e2e_mic_a

# Keep every PipeWire sink (including snd-dummy and both virtual null sinks) active
# so PipeWire's audioadapter applies wpctl volume/mute changes immediately on whichever
# sink a test selects.
ka_idx=0
while IFS= read -r sink_name; do
  [[ -n "$sink_name" ]] || continue
  ka_idx=$((ka_idx + 1))
  pw-loopback \
    --capture-props="media.class=Stream/Input/Audio node.name=e2e_pw_ka_${ka_idx}_in" \
    --playback-props="node.name=e2e_pw_ka_${ka_idx}_out target.object=${sink_name}" \
    >"$LOG_DIR/pw-lb-${ka_idx}.log" 2>&1 &
  PW_LB_PIDS+=("$!")
done < <(pactl list short sinks | awk '{print $2}')

wait_for "wpctl @DEFAULT_AUDIO_SINK@" 40 wpctl get-volume @DEFAULT_AUDIO_SINK@

echo "=== Running E2E suite (${DE}/${SESSION}, real KVM VM) ==="
export CONF_BIN
export CONF_E2E_DE="$DE"
export CONF_E2E_SESSION="$SESSION"
export CONF_E2E_SYSTEMD=1
export CONF_E2E_VM=1
export CONF_E2E_STRICT=1

"$TEST_BIN" -test.v -test.count=1
