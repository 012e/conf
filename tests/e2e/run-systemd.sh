#!/usr/bin/env bash
set -euo pipefail

DE="${CONF_E2E_DE:-}"
SESSION="${CONF_E2E_SESSION:-}"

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

if [[ -z "${XDG_RUNTIME_DIR:-}" || -z "${DBUS_SESSION_BUS_ADDRESS:-}" ]]; then
  echo "error: XDG_RUNTIME_DIR and DBUS_SESSION_BUS_ADDRESS must be set (real systemd user session required)" >&2
  exit 1
fi

if [[ ! -S "${XDG_RUNTIME_DIR}/bus" ]]; then
  echo "error: expected session D-Bus socket at ${XDG_RUNTIME_DIR}/bus" >&2
  exit 1
fi

LOG_DIR="$(mktemp -d /tmp/conf-e2e-logs-XXXXXX)"
PA_RUNTIME=""
PW_RUNTIME=""
XVFB_PID=""
COMPOSITOR_PID=""
DUNST_PID=""
PA_PID=""
PW_PID=""
WP_PID=""
PW_LB_A_PID=""
PW_LB_B_PID=""

dump_logs() {
  local f
  shopt -s nullglob
  for f in "$LOG_DIR"/*.log; do
    if [[ -s "$f" ]]; then
      echo "--- $f ---" >&2
      cat "$f" >&2
    fi
  done
  shopt -u nullglob
}

cleanup() {
  local rc=$?
  set +e
  if ((rc != 0)); then
    dump_logs
  fi
  [[ -n "$PW_LB_B_PID" ]] && kill "$PW_LB_B_PID" 2>/dev/null
  [[ -n "$PW_LB_A_PID" ]] && kill "$PW_LB_A_PID" 2>/dev/null
  [[ -n "$WP_PID" ]] && kill "$WP_PID" 2>/dev/null
  [[ -n "$PW_PID" ]] && kill "$PW_PID" 2>/dev/null
  [[ -n "$PA_PID" ]] && kill "$PA_PID" 2>/dev/null
  [[ -n "$DUNST_PID" ]] && kill "$DUNST_PID" 2>/dev/null
  [[ -n "$COMPOSITOR_PID" ]] && kill "$COMPOSITOR_PID" 2>/dev/null
  [[ -n "$XVFB_PID" ]] && kill "$XVFB_PID" 2>/dev/null
  [[ -n "$PW_RUNTIME" ]] && rm -rf "$PW_RUNTIME"
  [[ -n "$PA_RUNTIME" ]] && rm -rf "$PA_RUNTIME"
  rm -rf "$LOG_DIR"
  exit "$rc"
}
trap cleanup EXIT

wait_for() {
  local desc="$1"
  local logfile="$2"
  local attempts="$3"
  shift 3
  for ((i = 1; i <= attempts; i++)); do
    if "$@" >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.2
  done
  echo "timed out waiting for $desc" >&2
  if [[ -n "$logfile" && -f "$logfile" ]]; then
    echo "--- $logfile ---" >&2
    cat "$logfile" >&2
  fi
  return 1
}

dbus_has_owner() {
  local name="$1"
  dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
    /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner \
    "string:${name}" 2>/dev/null | grep -q "boolean true"
}

find_wayland_socket() {
  local sock
  shopt -s nullglob
  for sock in "${XDG_RUNTIME_DIR}"/wayland-*; do
    if [[ -S "$sock" && "$sock" != *.lock ]]; then
      basename "$sock"
      shopt -u nullglob
      return 0
    fi
  done
  shopt -u nullglob
  return 1
}

wait_for_wayland_socket() {
  local desc="$1"
  local logfile="$2"
  local attempts="$3"
  local found=""
  for ((i = 1; i <= attempts; i++)); do
    if found="$(find_wayland_socket)"; then
      export WAYLAND_DISPLAY="$found"
      return 0
    fi
    sleep 0.2
  done
  echo "timed out waiting for $desc" >&2
  if [[ -n "$logfile" && -f "$logfile" ]]; then
    echo "--- $logfile ---" >&2
    cat "$logfile" >&2
  fi
  return 1
}

start_xvfb() {
  export DISPLAY="${DISPLAY:-:99}"
  Xvfb "$DISPLAY" -screen 0 1920x1080x24 +extension RANDR +extension XTEST -noreset -nolisten tcp \
    >"$LOG_DIR/xvfb.log" 2>&1 &
  XVFB_PID=$!
  wait_for "Xvfb ($DISPLAY)" "$LOG_DIR/xvfb.log" 50 xset q
}

# 1. Start headless compositor for the requested DE x session type.
echo "=== Starting ${DE}/${SESSION} compositor ==="
case "${DE}:${SESSION}" in
  gnome:x11)
    start_xvfb
    export XDG_SESSION_TYPE=x11
    export XDG_CURRENT_DESKTOP=GNOME
    export GDK_BACKEND=x11
    if command -v mutter >/dev/null 2>&1; then
      mutter --x11 >"$LOG_DIR/compositor.log" 2>&1 &
      COMPOSITOR_PID=$!
    else
      gnome-shell --x11 >"$LOG_DIR/compositor.log" 2>&1 &
      COMPOSITOR_PID=$!
    fi
    wait_for "GNOME X11 compositor on D-Bus" "$LOG_DIR/compositor.log" 100 bash -c '
      dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
        /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.gnome.Mutter.DisplayConfig 2>/dev/null | grep -q "boolean true" ||
      dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
        /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.gnome.Shell 2>/dev/null | grep -q "boolean true"
    '
    ;;

  gnome:wayland)
    export XDG_SESSION_TYPE=wayland
    export XDG_CURRENT_DESKTOP=GNOME
    export GDK_BACKEND=wayland
    export WAYLAND_DISPLAY=wayland-0
    if command -v gnome-shell >/dev/null 2>&1; then
      gnome-shell --headless --virtual-monitor 1920x1080 >"$LOG_DIR/compositor.log" 2>&1 &
      COMPOSITOR_PID=$!
    else
      mutter --headless --virtual-monitor 1920x1080 >"$LOG_DIR/compositor.log" 2>&1 &
      COMPOSITOR_PID=$!
    fi
    wait_for_wayland_socket "GNOME Wayland socket" "$LOG_DIR/compositor.log" 100
    wait_for "GNOME Wayland compositor on D-Bus" "$LOG_DIR/compositor.log" 100 bash -c '
      dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
        /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.gnome.Mutter.DisplayConfig 2>/dev/null | grep -q "boolean true" ||
      dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
        /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.gnome.Shell 2>/dev/null | grep -q "boolean true"
    '
    ;;

  kde:x11)
    start_xvfb
    export XDG_SESSION_TYPE=x11
    export XDG_CURRENT_DESKTOP=KDE
    export QT_QPA_PLATFORM=xcb
    kwin_x11 >"$LOG_DIR/compositor.log" 2>&1 &
    COMPOSITOR_PID=$!
    wait_for "kwin_x11 (org.kde.KWin)" "$LOG_DIR/compositor.log" 100 bash -c '
      dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
        /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.kde.KWin 2>/dev/null | grep -q "boolean true"
    '
    ;;

  kde:wayland)
    export XDG_SESSION_TYPE=wayland
    export XDG_CURRENT_DESKTOP=KDE
    export QT_QPA_PLATFORM=wayland
    export WAYLAND_DISPLAY=wayland-0
    kwin_wayland --virtual --xwayland --width 1920 --height 1080 --socket wayland-0 \
      >"$LOG_DIR/compositor.log" 2>&1 &
    COMPOSITOR_PID=$!
    wait_for "KDE Wayland socket (${WAYLAND_DISPLAY})" "$LOG_DIR/compositor.log" 100 test -S "${XDG_RUNTIME_DIR}/${WAYLAND_DISPLAY}"
    wait_for "kwin_wayland (org.kde.KWin)" "$LOG_DIR/compositor.log" 100 bash -c '
      dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
        /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.kde.KWin 2>/dev/null | grep -q "boolean true"
    '
    ;;
esac

# 2. Ensure dconf-service is reachable on GNOME via session D-Bus.
if [[ "$DE" == "gnome" ]]; then
  if command -v dconf >/dev/null 2>&1; then
    wait_for "dconf-service" "$LOG_DIR/compositor.log" 25 dconf list /
  fi
fi

# 3. Start dunst as fallback if the compositor did not claim org.freedesktop.Notifications.
if ! dbus_has_owner org.freedesktop.Notifications; then
  if command -v dunst >/dev/null 2>&1 && [[ -n "${DISPLAY:-}" ]]; then
    echo "=== org.freedesktop.Notifications not owned; starting dunst fallback ==="
    dunst >"$LOG_DIR/dunst.log" 2>&1 &
    DUNST_PID=$!
    wait_for "dunst" "$LOG_DIR/dunst.log" 50 bash -c '
      dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
        /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.freedesktop.Notifications 2>/dev/null | grep -q "boolean true"
    '
  fi
fi

# 4. Start PulseAudio (-n skips host/udev/ALSA defaults) without clobbering XDG_RUNTIME_DIR.
PA_RUNTIME="$(mktemp -d /tmp/conf-e2e-pa-XXXXXX)"
chmod 700 "$PA_RUNTIME"
export PULSE_SERVER="unix:${PA_RUNTIME}/native"
pulseaudio \
  -n \
  --daemonize=no \
  --exit-idle-time=-1 \
  --disallow-exit=yes \
  --load="module-native-protocol-unix auth-anonymous=1 socket=${PA_RUNTIME}/native" \
  --load="module-null-sink sink_name=e2e_speakers sink_properties=device.description=E2E_Speakers" \
  --load="module-null-sink sink_name=e2e_headphones sink_properties=device.description=E2E_Headphones" \
  --load="module-remap-source master=e2e_speakers.monitor source_name=e2e_mic_a source_properties=device.description=E2E_Mic_A" \
  --load="module-remap-source master=e2e_headphones.monitor source_name=e2e_mic_b source_properties=device.description=E2E_Mic_B" \
  >"$LOG_DIR/pulseaudio.log" 2>&1 &
PA_PID=$!
wait_for "PulseAudio" "$LOG_DIR/pulseaudio.log" 50 pactl info
pactl set-default-sink e2e_speakers
pactl set-default-source e2e_mic_a

cat > "${HOME}/.asoundrc" <<'EOF'
pcm.!default {
  type pulse
}
ctl.!default {
  type pulse
}
EOF

# 5. Run the E2E suite against the live systemd desktop session (PulseAudio phase).
# Skip TestAudioWpctlIfAvailable here because /run/user/1000 may carry systemd's dummy
# PipeWire auto_null sink without active keepalive streams; we test wpctl in phase 6 below.
echo "=== Running E2E suite (${DE}/${SESSION}, systemd user bus) ==="
cd /src
go test -v -count=1 -tags=e2e -skip TestAudioWpctlIfAvailable ./tests/e2e/...

# 6. Stop PulseAudio and run wpctl e2e against an isolated PipeWire + WirePlumber instance
# with virtual null sinks/sources and keepalive loopbacks (matching tests/e2e/run.sh).
kill "$PA_PID" 2>/dev/null || true
wait "$PA_PID" 2>/dev/null || true
PA_PID=""
rm -rf "$PA_RUNTIME"
PA_RUNTIME=""
unset PULSE_SERVER

if command -v pipewire >/dev/null 2>&1 && command -v wireplumber >/dev/null 2>&1 && command -v wpctl >/dev/null 2>&1; then
  PW_RUNTIME="$(mktemp -d /tmp/conf-e2e-pw-XXXXXX)"
  chmod 700 "$PW_RUNTIME"
  XDG_RUNTIME_DIR="$PW_RUNTIME" pipewire >"$LOG_DIR/pipewire.log" 2>&1 &
  PW_PID=$!
  if wait_for "PipeWire" "$LOG_DIR/pipewire.log" 50 env XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli info 0; then
    XDG_RUNTIME_DIR="$PW_RUNTIME" wireplumber >"$LOG_DIR/wireplumber.log" 2>&1 &
    WP_PID=$!
    sleep 0.3
    XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli create-node adapter \
      '{ factory.name=support.null-audio-sink node.name=e2e_pw_a node.description="E2E PW A" media.class=Audio/Sink object.linger=true audio.position=[FL FR] }' \
      >"$LOG_DIR/pw-node.log" 2>&1 || true
    XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli create-node adapter \
      '{ factory.name=support.null-audio-sink node.name=e2e_pw_b node.description="E2E PW B" media.class=Audio/Sink object.linger=true audio.position=[FL FR] }' \
      >>"$LOG_DIR/pw-node.log" 2>&1 || true
    XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli create-node adapter \
      '{ factory.name=support.null-audio-sink node.name=e2e_pw_mic_a node.description="E2E PW Mic A" media.class=Audio/Source object.linger=true audio.position=[FL FR] }' \
      >>"$LOG_DIR/pw-node.log" 2>&1 || true
    XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli create-node adapter \
      '{ factory.name=support.null-audio-sink node.name=e2e_pw_mic_b node.description="E2E PW Mic B" media.class=Audio/Source object.linger=true audio.position=[FL FR] }' \
      >>"$LOG_DIR/pw-node.log" 2>&1 || true

    if wait_for "PipeWire default sink" "$LOG_DIR/wireplumber.log" 50 env XDG_RUNTIME_DIR="$PW_RUNTIME" wpctl get-volume @DEFAULT_AUDIO_SINK@; then
      sleep 0.3
      SRC_ID="$(XDG_RUNTIME_DIR="$PW_RUNTIME" wpctl status | awk '/Sources:/{flag=1; next} /Filters:|Streams:|Video/{flag=0} flag' | grep 'E2E PW Mic A' | grep -oE '[0-9]+' | head -n 1 || true)"
      if [[ -n "$SRC_ID" ]]; then
        XDG_RUNTIME_DIR="$PW_RUNTIME" wpctl set-default "$SRC_ID" >/dev/null 2>&1 || true
      fi
      echo "=== Running wpctl e2e against live PipeWire/WirePlumber ==="
      XDG_RUNTIME_DIR="$PW_RUNTIME" pw-loopback \
        --capture-props='media.class=Stream/Input/Audio node.name=e2e_pw_ka_a_in' \
        --playback-props='node.name=e2e_pw_ka_a_out target.object=e2e_pw_a' \
        >"$LOG_DIR/pw-lb-a.log" 2>&1 &
      PW_LB_A_PID=$!
      XDG_RUNTIME_DIR="$PW_RUNTIME" pw-loopback \
        --capture-props='media.class=Stream/Input/Audio node.name=e2e_pw_ka_b_in' \
        --playback-props='node.name=e2e_pw_ka_b_out target.object=e2e_pw_b' \
        >"$LOG_DIR/pw-lb-b.log" 2>&1 &
      PW_LB_B_PID=$!
      sleep 0.3
      XDG_RUNTIME_DIR="$PW_RUNTIME" go test -v -count=1 -tags=e2e -run TestAudioWpctlIfAvailable ./tests/e2e/...
    else
      echo "note: PipeWire/WirePlumber did not expose @DEFAULT_AUDIO_SINK@ (skipping wpctl e2e)" >&2
      if [[ "${CONF_E2E_STRICT:-0}" == "1" ]]; then
        exit 1
      fi
    fi
  else
    echo "note: PipeWire daemon did not become ready (skipping wpctl e2e)" >&2
    if [[ "${CONF_E2E_STRICT:-0}" == "1" ]]; then
      exit 1
    fi
  fi

  [[ -n "$PW_LB_B_PID" ]] && kill "$PW_LB_B_PID" 2>/dev/null || true
  [[ -n "$PW_LB_A_PID" ]] && kill "$PW_LB_A_PID" 2>/dev/null || true
  [[ -n "$WP_PID" ]] && kill "$WP_PID" 2>/dev/null || true
  [[ -n "$PW_PID" ]] && kill "$PW_PID" 2>/dev/null || true
  PW_LB_B_PID=""
  PW_LB_A_PID=""
  WP_PID=""
  PW_PID=""
  rm -rf "$PW_RUNTIME"
  PW_RUNTIME=""
fi
