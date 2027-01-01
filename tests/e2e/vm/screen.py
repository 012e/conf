"""Serve the VM's screen and keyboard to the tests in the guest, through QEMU's QMP socket.

The screen is read from outside the VM, which works the same on X11 and Wayland and
needs no tool or permission in the guest.
"""

from __future__ import annotations

import json
import socket
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from typing import Any
from urllib.parse import parse_qs, urlsplit

# The id of the display device in _common.build_qemu_cmd. screendump accepts a head
# number only together with it.
DISPLAY_DEVICE = "video0"


class QMP:
    """A QEMU Machine Protocol client for one command at a time."""

    def __init__(self, path: Path) -> None:
        self.path = path
        self.lock = threading.Lock()
        self.sock: socket.socket | None = None

    def execute(self, command: str, arguments: dict[str, Any] | None = None) -> Any:
        with self.lock:
            try:
                if self.sock is None:
                    self._connect()
                return self._call(command, arguments)
            except OSError:
                self.close()  # a late reply must not answer the next command
                raise

    def close(self) -> None:
        if self.sock is not None:
            self.reader.close()
            self.sock.close()
            self.sock = None

    def _connect(self) -> None:
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(20)
        self.sock.connect(str(self.path))
        self.reader = self.sock.makefile("rb")
        self._read()  # the greeting
        self._call("qmp_capabilities", None)

    def _read(self) -> dict[str, Any]:
        line = self.reader.readline()
        if not line:
            raise ConnectionError("QEMU closed the QMP connection")
        return json.loads(line)

    def _call(self, command: str, arguments: dict[str, Any] | None) -> Any:
        assert self.sock is not None
        request: dict[str, Any] = {"execute": command}
        if arguments:
            request["arguments"] = arguments
        self.sock.sendall(json.dumps(request).encode() + b"\n")
        while True:
            reply = self._read()
            if "error" in reply:
                raise RuntimeError(f"{command}: {reply['error'].get('desc')}")
            if "return" in reply:
                return reply["return"]
            # Anything else is an event, which can arrive at any time.


class ScreenServer:
    """GET /screen.png?head=N and POST /key?name=QCODE on a free port of 127.0.0.1."""

    def __init__(self, qmp_socket: Path, work_dir: Path) -> None:
        self.qmp = QMP(qmp_socket)
        self.shot = work_dir / "screen.png"
        self.shot_lock = threading.Lock()

        server = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self) -> None:
                url = urlsplit(self.path)
                if url.path != "/screen.png":
                    self.send_error(404)
                    return
                head = int(parse_qs(url.query).get("head", ["0"])[0])
                self.answer(lambda: server.screenshot(head), "image/png")

            def do_POST(self) -> None:
                url = urlsplit(self.path)
                name = parse_qs(url.query).get("name", [""])[0]
                if url.path != "/key" or not name:
                    self.send_error(404)
                    return
                self.answer(lambda: server.send_key(name), "text/plain")

            def answer(self, action, content_type: str) -> None:
                try:
                    body = action()
                except (OSError, RuntimeError) as exc:
                    self.send_error(500, explain=str(exc))
                    return
                self.send_response(200)
                self.send_header("Content-Type", content_type)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, format: str, *args: Any) -> None:
                pass  # the tests poll the screen, which would flood the CI log

        self.http = HTTPServer(("127.0.0.1", 0), Handler)
        self.port: int = self.http.server_address[1]
        threading.Thread(target=self.http.serve_forever, daemon=True).start()

    def screenshot(self, head: int = 0) -> bytes:
        with self.shot_lock:
            self.qmp.execute(
                "screendump",
                {
                    "filename": str(self.shot),
                    "format": "png",
                    "device": DISPLAY_DEVICE,
                    "head": head,
                },
            )
            return self.shot.read_bytes()

    def send_key(self, name: str) -> bytes:
        self.qmp.execute("send-key", {"keys": [{"type": "qcode", "data": name}]})
        return b""

    def close(self) -> None:
        self.http.shutdown()
        self.http.server_close()
        self.qmp.close()
