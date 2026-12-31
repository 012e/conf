#!/usr/bin/env python3
"""Run the Docker E2E suite against virtual X11, dunst, PulseAudio, and PipeWire."""

from __future__ import annotations

import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
from collections.abc import Callable
from pathlib import Path
from typing import IO

REQUIRED_CMDS = (
    "dbus-run-session",
    "dbus-send",
    "go",
    "Xvfb",
    "xrandr",
    "xset",
    "dunst",
    "dunstctl",
    "notify-send",
    "pulseaudio",
    "pactl",
    "amixer",
    "xdg-mime",
    "xdg-user-dir",
    "xdg-user-dirs-update",
)

PW_CMDS = (
    "pipewire",
    "wireplumber",
    "pw-cli",
    "pw-loopback",
    "wpctl",
)

PW_NODES = (
    (
        "{ factory.name=support.null-audio-sink node.name=e2e_pw_a "
        'node.description="E2E PW A" media.class=Audio/Sink '
        "object.linger=true audio.position=[FL FR] }"
    ),
    (
        "{ factory.name=support.null-audio-sink node.name=e2e_pw_b "
        'node.description="E2E PW B" media.class=Audio/Sink '
        "object.linger=true audio.position=[FL FR] }"
    ),
    (
        "{ factory.name=support.null-audio-sink node.name=e2e_pw_mic_a "
        'node.description="E2E PW Mic A" media.class=Audio/Source '
        "object.linger=true audio.position=[FL FR] }"
    ),
    (
        "{ factory.name=support.null-audio-sink node.name=e2e_pw_mic_b "
        'node.description="E2E PW Mic B" media.class=Audio/Source '
        "object.linger=true audio.position=[FL FR] }"
    ),
)

SECTION_END_RE = re.compile(r"Filters:|Streams:|Video")
INT_RE = re.compile(r"\d+")


def check_deps() -> bool:
    strict = os.environ.get("CONF_E2E_STRICT", "0") == "1"
    missing_req = [
        f"command: {cmd}" for cmd in REQUIRED_CMDS if shutil.which(cmd) is None
    ]
    missing_opt: list[str] = []

    for cmd in PW_CMDS:
        if shutil.which(cmd) is None:
            if strict:
                missing_req.append(f"command: {cmd}")
            else:
                missing_opt.append(f"command: {cmd}")

    if missing_opt:
        print(
            "warning: optional PipeWire e2e dependencies missing:",
            file=sys.stderr,
            flush=True,
        )
        for item in missing_opt:
            print(f"  - {item}", file=sys.stderr, flush=True)

    if missing_req:
        print("error: missing required e2e dependencies:", file=sys.stderr, flush=True)
        for item in missing_req:
            print(f"  - {item}", file=sys.stderr, flush=True)
        return False

    return True


def cmd_succeeds(cmd: list[str], env: dict[str, str] | None = None) -> bool:
    res = subprocess.run(
        cmd,
        env=env,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
    )
    return res.returncode == 0


def dbus_has_owner(name: str) -> bool:
    res = subprocess.run(
        [
            "dbus-send",
            "--session",
            "--dest=org.freedesktop.DBus",
            "--type=method_call",
            "--print-reply",
            "/org/freedesktop/DBus",
            "org.freedesktop.DBus.NameHasOwner",
            f"string:{name}",
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
        text=True,
        check=False,
    )
    return res.returncode == 0 and "boolean true" in res.stdout


def dump_log(path: Path | None) -> None:
    if path is None or not path.is_file():
        return
    try:
        print(f"--- {path} ---", file=sys.stderr, flush=True)
        sys.stderr.write(path.read_text(encoding="utf-8", errors="replace"))
        sys.stderr.flush()
    except OSError:
        pass


def wait_for(
    desc: str,
    logfile: Path | None,
    attempts: int,
    predicate: Callable[[], bool],
    interval: float = 0.1,
) -> bool:
    for _ in range(attempts):
        if predicate():
            return True
        time.sleep(interval)
    print(f"timed out waiting for {desc}", file=sys.stderr, flush=True)
    dump_log(logfile)
    return False


def start_daemon(
    cmd: list[str], log_path: Path, env: dict[str, str] | None = None
) -> tuple[subprocess.Popen[bytes], IO[bytes]]:
    fh = log_path.open("wb")
    proc = subprocess.Popen(
        cmd,
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=fh,
        stderr=subprocess.STDOUT,
    )
    return proc, fh


def stop_process(proc: subprocess.Popen[bytes] | None) -> None:
    if proc is None or proc.poll() is not None:
        return
    proc.terminate()
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        proc.kill()
        try:
            proc.wait(timeout=2)
        except subprocess.TimeoutExpired:
            pass


def find_wpctl_source_id(wpctl_output: str, label: str) -> str | None:
    in_sources = False
    for line in wpctl_output.splitlines():
        if "Sources:" in line:
            in_sources = True
            continue
        if in_sources and SECTION_END_RE.search(line):
            in_sources = False
            continue
        if in_sources and label in line:
            match = INT_RE.search(line)
            if match:
                return match.group(0)
    return None


def install_signal_handlers() -> None:
    def _handle(signum: int, _frame: object) -> None:
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, _handle)
    signal.signal(signal.SIGINT, _handle)


def main(argv: list[str] | None = None) -> int:
    install_signal_handlers()
    args = sys.argv[1:] if argv is None else argv

    if args and args[0] == "--check-deps":
        return 0 if check_deps() else 1

    if os.environ.get("CONF_E2E_DEPS_CHECKED", "0") != "1":
        if not check_deps():
            return 1
        os.environ["CONF_E2E_DEPS_CHECKED"] = "1"

    # If we are not yet inside a D-Bus session, re-exec under dbus-run-session.
    if not os.environ.get("DBUS_SESSION_BUS_ADDRESS"):
        script_path = str(Path(__file__).resolve())
        os.execvp(
            "dbus-run-session",
            ["dbus-run-session", "--", sys.executable, script_path, *args],
        )

    display = os.environ.get("DISPLAY") or ":99"
    os.environ["DISPLAY"] = display
    xdg_runtime_dir = Path(tempfile.mkdtemp(prefix="conf-e2e-runtime-"))
    xdg_runtime_dir.chmod(0o700)
    os.environ["XDG_RUNTIME_DIR"] = str(xdg_runtime_dir)

    strict = os.environ.get("CONF_E2E_STRICT", "0") == "1"
    log_dir = Path(tempfile.mkdtemp(prefix="conf-e2e-logs-"))
    asoundrc = Path.home() / ".asoundrc"
    asoundrc_backup: bytes | None = None
    asoundrc_touched = False
    pa_runtime: Path | None = None
    pw_runtime: Path | None = None

    xvfb_proc: subprocess.Popen[bytes] | None = None
    dunst_proc: subprocess.Popen[bytes] | None = None
    pa_proc: subprocess.Popen[bytes] | None = None
    pw_proc: subprocess.Popen[bytes] | None = None
    wp_proc: subprocess.Popen[bytes] | None = None
    pw_lb_a_proc: subprocess.Popen[bytes] | None = None
    pw_lb_b_proc: subprocess.Popen[bytes] | None = None
    log_handles: list[IO[bytes]] = []

    try:
        # 1. Start virtual X11 display with RANDR + XTEST extensions.
        xvfb_log = log_dir / "xvfb.log"
        xvfb_proc, fh = start_daemon(
            [
                "Xvfb",
                display,
                "-screen",
                "0",
                "1920x1080x24",
                "+extension",
                "RANDR",
                "+extension",
                "XTEST",
                "-noreset",
                "-nolisten",
                "tcp",
            ],
            xvfb_log,
        )
        log_handles.append(fh)
        if not wait_for(
            f"Xvfb ({display})", xvfb_log, 50, lambda: cmd_succeeds(["xset", "q"])
        ):
            return 1

        # 2. Start dunst notification daemon on the virtual display + session D-Bus.
        # Wait for NameHasOwner rather than calling dunstctl first, to avoid racing D-Bus auto-activation.
        dunst_log = log_dir / "dunst.log"
        dunst_proc, fh = start_daemon(["dunst"], dunst_log)
        log_handles.append(fh)
        if not wait_for(
            "dunst",
            dunst_log,
            50,
            lambda: dbus_has_owner("org.freedesktop.Notifications"),
        ):
            return 1

        # 3. Start PulseAudio (-n skips host/udev/ALSA defaults) with two null sinks and two non-monitor remap sources.
        pa_runtime = Path(tempfile.mkdtemp(prefix="conf-e2e-pa-"))
        pa_runtime.chmod(0o700)
        os.environ["PULSE_SERVER"] = f"unix:{pa_runtime}/native"
        pa_log = log_dir / "pulseaudio.log"
        pa_proc, fh = start_daemon(
            [
                "pulseaudio",
                "-n",
                "--daemonize=no",
                "--exit-idle-time=-1",
                "--disallow-exit=yes",
                f"--load=module-native-protocol-unix auth-anonymous=1 socket={pa_runtime}/native",
                "--load=module-null-sink sink_name=e2e_speakers sink_properties=device.description=E2E_Speakers",
                "--load=module-null-sink sink_name=e2e_headphones sink_properties=device.description=E2E_Headphones",
                "--load=module-remap-source master=e2e_speakers.monitor source_name=e2e_mic_a source_properties=device.description=E2E_Mic_A",
                "--load=module-remap-source master=e2e_headphones.monitor source_name=e2e_mic_b source_properties=device.description=E2E_Mic_B",
            ],
            pa_log,
        )
        log_handles.append(fh)
        if not wait_for(
            "PulseAudio", pa_log, 50, lambda: cmd_succeeds(["pactl", "info"])
        ):
            return 1

        subprocess.run(["pactl", "set-default-sink", "e2e_speakers"], check=True)
        subprocess.run(["pactl", "set-default-source", "e2e_mic_a"], check=True)

        # Route real ALSA default ctl/pcm to the live PulseAudio daemon so amixer runs without mocks.
        if asoundrc.exists():
            asoundrc_backup = asoundrc.read_bytes()
        asoundrc_touched = True
        asoundrc.write_text(
            "pcm.!default {\n  type pulse\n}\nctl.!default {\n  type pulse\n}\n",
            encoding="utf-8",
        )

        # 4. Run full e2e suite (CLI, config, doctor, Xvfb display/session, dunst, pactl, amixer).
        print("=== Running e2e suite (CLI, Xvfb, dunst, PulseAudio) ===", flush=True)
        subprocess.run(
            [
                "go",
                "test",
                "-race",
                "-v",
                "-count=1",
                "-tags=e2e",
                "-skip",
                "^TestAudioWpctlIfAvailable$",
                "./tests/e2e/...",
            ],
            check=True,
        )

        # 5. Stop PulseAudio and run wpctl e2e against headless PipeWire + WirePlumber (if available).
        stop_process(pa_proc)
        pa_proc = None
        shutil.rmtree(pa_runtime, ignore_errors=True)
        pa_runtime = None
        os.environ.pop("PULSE_SERVER", None)

        if all(shutil.which(cmd) is not None for cmd in PW_CMDS):
            pw_runtime = Path(tempfile.mkdtemp(prefix="conf-e2e-pw-"))
            pw_runtime.chmod(0o700)
            pw_env = os.environ.copy()
            pw_env["XDG_RUNTIME_DIR"] = str(pw_runtime)

            def wpctl_status() -> str:
                res = subprocess.run(
                    ["wpctl", "status"],
                    env=pw_env,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.DEVNULL,
                    text=True,
                    check=False,
                )
                return res.stdout if res.returncode == 0 else ""

            pw_log = log_dir / "pipewire.log"
            pw_proc, fh = start_daemon(["pipewire"], pw_log, env=pw_env)
            log_handles.append(fh)

            if wait_for(
                "PipeWire",
                pw_log,
                50,
                lambda: cmd_succeeds(["pw-cli", "info", "0"], env=pw_env),
            ):
                wp_log = log_dir / "wireplumber.log"
                wp_proc, fh = start_daemon(["wireplumber"], wp_log, env=pw_env)
                log_handles.append(fh)

                # Wait for WirePlumber to register with PipeWire before creating virtual nodes.
                if not wait_for(
                    "WirePlumber",
                    wp_log,
                    50,
                    lambda: cmd_succeeds(["wpctl", "status"], env=pw_env),
                ):
                    print(
                        "note: WirePlumber did not become ready (skipping wpctl e2e)",
                        file=sys.stderr,
                        flush=True,
                    )
                    if strict:
                        return 1
                else:
                    # Create two virtual null sinks and two virtual sources so wpctl exercises real listing and default switching.
                    pw_node_log = log_dir / "pw-node.log"
                    with pw_node_log.open("wb") as node_fh:
                        for node_spec in PW_NODES:
                            subprocess.run(
                                ["pw-cli", "create-node", "adapter", node_spec],
                                env=pw_env,
                                stdout=node_fh,
                                stderr=subprocess.STDOUT,
                                check=True,
                            )

                    if wait_for(
                        "PipeWire default sink",
                        wp_log,
                        50,
                        lambda: cmd_succeeds(
                            ["wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@"], env=pw_env
                        ),
                    ):
                        # Wait for WirePlumber to register the virtual sources, then ensure a default source is selected.
                        src_id: str | None = None

                        def _find_mic_a() -> bool:
                            nonlocal src_id
                            src_id = find_wpctl_source_id(
                                wpctl_status(), "E2E PW Mic A"
                            )
                            return src_id is not None

                        wait_for(
                            "PipeWire source E2E PW Mic A", wp_log, 50, _find_mic_a
                        )
                        if src_id:
                            subprocess.run(
                                ["wpctl", "set-default", src_id],
                                env=pw_env,
                                stdout=subprocess.DEVNULL,
                                stderr=subprocess.DEVNULL,
                                check=False,
                            )

                        print(
                            "=== Running wpctl e2e against live PipeWire/WirePlumber ===",
                            flush=True,
                        )
                        # Keep both null sinks active so PipeWire's audioadapter applies volume/mute Props immediately.
                        pw_lb_a_log = log_dir / "pw-lb-a.log"
                        pw_lb_a_proc, fh = start_daemon(
                            [
                                "pw-loopback",
                                "--capture-props=media.class=Stream/Input/Audio node.name=e2e_pw_ka_a_in",
                                "--playback-props=node.name=e2e_pw_ka_a_out target.object=e2e_pw_a",
                            ],
                            pw_lb_a_log,
                            env=pw_env,
                        )
                        log_handles.append(fh)
                        pw_lb_b_log = log_dir / "pw-lb-b.log"
                        pw_lb_b_proc, fh = start_daemon(
                            [
                                "pw-loopback",
                                "--capture-props=media.class=Stream/Input/Audio node.name=e2e_pw_ka_b_in",
                                "--playback-props=node.name=e2e_pw_ka_b_out target.object=e2e_pw_b",
                            ],
                            pw_lb_b_log,
                            env=pw_env,
                        )
                        log_handles.append(fh)
                        wait_for(
                            "pw-loopback keepalive streams",
                            pw_lb_a_log,
                            50,
                            lambda: (
                                pw_lb_a_proc is not None
                                and pw_lb_b_proc is not None
                                and pw_lb_a_proc.poll() is None
                                and pw_lb_b_proc.poll() is None
                                and cmd_succeeds(
                                    ["wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@"],
                                    env=pw_env,
                                )
                            ),
                        )

                        subprocess.run(
                            [
                                "go",
                                "test",
                                "-race",
                                "-v",
                                "-count=1",
                                "-tags=e2e",
                                "-run",
                                "^TestAudioWpctlIfAvailable$",
                                "./tests/e2e/...",
                            ],
                            env=pw_env,
                            check=True,
                        )
                    else:
                        print(
                            "note: PipeWire/WirePlumber did not expose @DEFAULT_AUDIO_SINK@ (skipping wpctl e2e)",
                            file=sys.stderr,
                            flush=True,
                        )
                        for path in (pw_log, wp_log, pw_node_log):
                            if path.is_file():
                                sys.stderr.write(
                                    path.read_text(encoding="utf-8", errors="replace")
                                )
                        sys.stderr.flush()
                        if strict:
                            return 1
            else:
                print(
                    "note: PipeWire daemon did not become ready (skipping wpctl e2e)",
                    file=sys.stderr,
                    flush=True,
                )
                if strict:
                    return 1

            stop_process(pw_lb_b_proc)
            stop_process(pw_lb_a_proc)
            stop_process(wp_proc)
            stop_process(pw_proc)
            pw_lb_b_proc = None
            pw_lb_a_proc = None
            wp_proc = None
            pw_proc = None
            shutil.rmtree(pw_runtime, ignore_errors=True)
            pw_runtime = None

        return 0
    except subprocess.CalledProcessError as exc:
        return exc.returncode or 1
    finally:
        for proc in (
            pw_lb_b_proc,
            pw_lb_a_proc,
            wp_proc,
            pw_proc,
            pa_proc,
            dunst_proc,
            xvfb_proc,
        ):
            stop_process(proc)
        for fh in log_handles:
            fh.close()
        if asoundrc_touched:
            try:
                if asoundrc_backup is not None:
                    asoundrc.write_bytes(asoundrc_backup)
                else:
                    asoundrc.unlink(missing_ok=True)
            except OSError:
                pass
        for runtime_dir in (pw_runtime, pa_runtime, xdg_runtime_dir, log_dir):
            if runtime_dir is not None:
                shutil.rmtree(runtime_dir, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
