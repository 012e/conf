#!/usr/bin/env bash
set -euo pipefail

check_deps() {
  local missing_req=()
  local missing_opt=()
  local cmd

  local required_cmds=(
    mktemp
    dbus-run-session
    dbus-send
    go
    Xvfb
    xrandr
    xset
    xinput
    setxkbmap
    xkbcomp
    dunst
    dunstctl
    notify-send
    pulseaudio
    pactl
    amixer
    xdg-mime
    xdg-user-dir
    xdg-user-dirs-update
  )

  for cmd in "${required_cmds[@]}"; do
    if ! command -v "$cmd" >/dev/null 2>&1; then
      missing_req+=("command: $cmd")
    fi
  done

  if [[ ! -f /usr/share/X11/xkb/rules/evdev.xml && ! -f /usr/share/X11/xkb/rules/evdev.lst ]]; then
    missing_req+=("data: /usr/share/X11/xkb/rules/evdev.xml or evdev.lst")
  fi

  local pw_cmds=(pipewire wireplumber pw-cli pw-loopback wpctl)
  for cmd in "${pw_cmds[@]}"; do
    if ! command -v "$cmd" >/dev/null 2>&1; then
      if [[ "${CONF_E2E_STRICT:-0}" == "1" ]]; then
        missing_req+=("command: $cmd")
      else
        missing_opt+=("command: $cmd")
      fi
    fi
  done

  if ((${#missing_opt[@]} > 0)); then
    printf 'warning: optional PipeWire e2e dependencies missing:\n' >&2
    printf '  - %s\n' "${missing_opt[@]}" >&2
  fi

  if ((${#missing_req[@]} > 0)); then
    printf 'error: missing required e2e dependencies:\n' >&2
    printf '  - %s\n' "${missing_req[@]}" >&2
    return 1
  fi
  return 0
}

if [[ "${1:-}" == "--check-deps" ]]; then
  check_deps
  exit $?
fi

if [[ "${CONF_E2E_DEPS_CHECKED:-0}" != "1" ]]; then
  check_deps
  export CONF_E2E_DEPS_CHECKED=1
fi

export DISPLAY="${DISPLAY:-:99}"
export XDG_RUNTIME_DIR="$(mktemp -d /tmp/conf-e2e-runtime-XXXXXX)"
chmod 700 "$XDG_RUNTIME_DIR"

XVFB_PID=""
DUNST_PID=""
PA_PID=""
PW_PID=""
WP_PID=""
PW_LB_A_PID=""
PW_LB_B_PID=""
PA_RUNTIME=""
PW_RUNTIME=""

cleanup() {
  local rc=$?
  set +e
  [[ -n "$PW_LB_B_PID" ]] && kill "$PW_LB_B_PID" 2>/dev/null
  [[ -n "$PW_LB_A_PID" ]] && kill "$PW_LB_A_PID" 2>/dev/null
  [[ -n "$WP_PID" ]] && kill "$WP_PID" 2>/dev/null
  [[ -n "$PW_PID" ]] && kill "$PW_PID" 2>/dev/null
  [[ -n "$PA_PID" ]] && kill "$PA_PID" 2>/dev/null
  [[ -n "$DUNST_PID" ]] && kill "$DUNST_PID" 2>/dev/null
  [[ -n "$XVFB_PID" ]] && kill "$XVFB_PID" 2>/dev/null
  [[ -n "$PW_RUNTIME" ]] && rm -rf "$PW_RUNTIME"
  [[ -n "$PA_RUNTIME" ]] && rm -rf "$PA_RUNTIME"
  rm -rf "$XDG_RUNTIME_DIR"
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
    sleep 0.1
  done
  echo "timed out waiting for $desc" >&2
  if [[ -n "$logfile" && -f "$logfile" ]]; then
    echo "--- $logfile ---" >&2
    cat "$logfile" >&2
  fi
  return 1
}

# If we are not yet inside a D-Bus session, re-exec under dbus-run-session.
if [[ -z "${DBUS_SESSION_BUS_ADDRESS:-}" ]]; then
  exec dbus-run-session -- "$0" "$@"
fi

# 1. Start virtual X11 display with RANDR + XTEST extensions.
Xvfb "$DISPLAY" -screen 0 1920x1080x24 +extension RANDR +extension XTEST -noreset -nolisten tcp >/tmp/xvfb.log 2>&1 &
XVFB_PID=$!
wait_for "Xvfb ($DISPLAY)" /tmp/xvfb.log 50 xset q

# 2. Start dunst notification daemon on the virtual display + session D-Bus.
# Wait for NameHasOwner rather than calling dunstctl first, to avoid racing D-Bus auto-activation.
dunst >/tmp/dunst.log 2>&1 &
DUNST_PID=$!
wait_for "dunst" /tmp/dunst.log 50 bash -c '
  dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply \
    /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner \
    string:org.freedesktop.Notifications 2>/dev/null | grep -q "boolean true"
'

# 3. Start PulseAudio (-n skips host/udev/ALSA defaults) with two null sinks and two non-monitor remap sources.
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
  >/tmp/pulseaudio.log 2>&1 &
PA_PID=$!
wait_for "PulseAudio" /tmp/pulseaudio.log 50 pactl info
pactl set-default-sink e2e_speakers
pactl set-default-source e2e_mic_a

# Route real ALSA default ctl/pcm to the live PulseAudio daemon so amixer runs without mocks.
cat > "${HOME}/.asoundrc" <<'EOF'
pcm.!default {
  type pulse
}
ctl.!default {
  type pulse
}
EOF

# 4. Run full e2e suite (CLI, config, doctor, Xvfb display/session/pointer/keyboard, dunst, pactl, amixer).
echo "=== Running e2e suite (CLI, Xvfb, dunst, PulseAudio) ==="
go test -v -count=1 -tags=e2e ./tests/e2e/...

# 5. Stop PulseAudio and run wpctl e2e against headless PipeWire + WirePlumber (if available).
kill "$PA_PID" 2>/dev/null || true
wait "$PA_PID" 2>/dev/null || true
PA_PID=""
rm -rf "$PA_RUNTIME"
unset PULSE_SERVER

if command -v pipewire >/dev/null 2>&1 && command -v wireplumber >/dev/null 2>&1 && command -v wpctl >/dev/null 2>&1; then
  PW_RUNTIME="$(mktemp -d /tmp/conf-e2e-pw-XXXXXX)"
  chmod 700 "$PW_RUNTIME"
  XDG_RUNTIME_DIR="$PW_RUNTIME" pipewire >/tmp/pipewire.log 2>&1 &
  PW_PID=$!
  if wait_for "PipeWire" /tmp/pipewire.log 50 env XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli info 0; then
    XDG_RUNTIME_DIR="$PW_RUNTIME" wireplumber >/tmp/wireplumber.log 2>&1 &
    WP_PID=$!
    # Give WirePlumber a moment to register default-node policy before creating the virtual sink.
    sleep 0.3
    # Create two virtual null sinks and two virtual sources so wpctl exercises real listing and default switching.
    XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli create-node adapter \
      '{ factory.name=support.null-audio-sink node.name=e2e_pw_a node.description="E2E PW A" media.class=Audio/Sink object.linger=true audio.position=[FL FR] }' \
      >/tmp/pw-node.log 2>&1 || true
    XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli create-node adapter \
      '{ factory.name=support.null-audio-sink node.name=e2e_pw_b node.description="E2E PW B" media.class=Audio/Sink object.linger=true audio.position=[FL FR] }' \
      >>/tmp/pw-node.log 2>&1 || true
    XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli create-node adapter \
      '{ factory.name=support.null-audio-sink node.name=e2e_pw_mic_a node.description="E2E PW Mic A" media.class=Audio/Source object.linger=true audio.position=[FL FR] }' \
      >>/tmp/pw-node.log 2>&1 || true
    XDG_RUNTIME_DIR="$PW_RUNTIME" pw-cli create-node adapter \
      '{ factory.name=support.null-audio-sink node.name=e2e_pw_mic_b node.description="E2E PW Mic B" media.class=Audio/Source object.linger=true audio.position=[FL FR] }' \
      >>/tmp/pw-node.log 2>&1 || true

    if wait_for "PipeWire default sink" /tmp/wireplumber.log 50 env XDG_RUNTIME_DIR="$PW_RUNTIME" wpctl get-volume @DEFAULT_AUDIO_SINK@; then
      # Give WirePlumber a beat to register all four nodes, then ensure a default source is selected.
      sleep 0.3
      SRC_ID="$(XDG_RUNTIME_DIR="$PW_RUNTIME" wpctl status | awk '/Sources:/{flag=1; next} /Filters:|Streams:|Video/{flag=0} flag' | grep 'E2E PW Mic A' | grep -oE '[0-9]+' | head -n 1 || true)"
      if [[ -n "$SRC_ID" ]]; then
        XDG_RUNTIME_DIR="$PW_RUNTIME" wpctl set-default "$SRC_ID" >/dev/null 2>&1 || true
      fi
      echo "=== Running wpctl e2e against live PipeWire/WirePlumber ==="
      # Keep both null sinks active so PipeWire's audioadapter applies volume/mute Props immediately.
      XDG_RUNTIME_DIR="$PW_RUNTIME" pw-loopback \
        --capture-props='media.class=Stream/Input/Audio node.name=e2e_pw_ka_a_in' \
        --playback-props='node.name=e2e_pw_ka_a_out target.object=e2e_pw_a' \
        >/tmp/pw-lb-a.log 2>&1 &
      PW_LB_A_PID=$!
      XDG_RUNTIME_DIR="$PW_RUNTIME" pw-loopback \
        --capture-props='media.class=Stream/Input/Audio node.name=e2e_pw_ka_b_in' \
        --playback-props='node.name=e2e_pw_ka_b_out target.object=e2e_pw_b' \
        >/tmp/pw-lb-b.log 2>&1 &
      PW_LB_B_PID=$!
      sleep 0.3
      XDG_RUNTIME_DIR="$PW_RUNTIME" go test -v -count=1 -tags=e2e -run TestAudioWpctlIfAvailable ./tests/e2e/...
    else
      echo "note: PipeWire/WirePlumber did not expose @DEFAULT_AUDIO_SINK@ (skipping wpctl e2e)" >&2
      cat /tmp/pipewire.log /tmp/wireplumber.log /tmp/pw-node.log >&2 || true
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
fi
