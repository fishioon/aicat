#!/usr/bin/env python3
import hashlib
import http.client
import http.server
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import tempfile
import threading
import time


def wait_for(fn, seconds=8, step=0.025):
    end = time.monotonic() + seconds
    last = None
    while time.monotonic() < end:
        try:
            value = fn()
            if value:
                return value
        except (OSError, ValueError, AssertionError) as err:
            last = err
        time.sleep(step)
    raise AssertionError(f"condition timed out: {last}")


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def read_chunked(rfile, headers):
    if headers.get("Transfer-Encoding", "").lower() == "chunked":
        chunks = []
        while True:
            size = int(rfile.readline().split(b";", 1)[0], 16)
            if not size:
                while rfile.readline() not in (b"\r\n", b"\n", b""):
                    pass
                return b"".join(chunks)
            chunks.append(rfile.read(size))
            assert rfile.read(2) == b"\r\n"
    return rfile.read(int(headers.get("Content-Length", 0)))


def make_home(output, prefix, home_name="home"):
    Path("build").mkdir(exist_ok=True)
    root = Path(output).resolve() if output else Path(tempfile.mkdtemp(prefix=prefix, dir=Path("build").resolve()))
    root.mkdir(parents=True, exist_ok=True)
    if os.name != "nt":
        root.chmod(0o700)
    home = root / home_name
    assert not home.exists()
    home.mkdir(mode=0o700)
    return root, home


def start_cli(binary, home, log, env=None, extra_args=()):
    flags = subprocess.CREATE_NEW_PROCESS_GROUP if os.name == "nt" else 0
    return subprocess.Popen(
        [str(binary), "serve", "--home", str(home), *extra_args],
        env=env, stdout=log, stderr=log, creationflags=flags,
    )


def stop_proc(proc, timeout=12, check_zero=True):
    if proc is None or proc.poll() is not None:
        return None
    proc.send_signal(signal.CTRL_BREAK_EVENT if os.name == "nt" else signal.SIGTERM)
    try:
        rc = proc.wait(timeout=timeout)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait()
        if check_zero:
            raise
        return None
    if check_zero:
        assert rc == 0, f"process exited with {rc}"
    return rc


def http_req(host, port, target, method="GET", body=None, headers=None, timeout=8):
    conn = http.client.HTTPConnection(host, port, timeout=timeout)
    try:
        conn.request(method, target, body=body, headers=headers or {})
        res = conn.getresponse()
        return res.status, res.headers, res.read()
    finally:
        conn.close()


class Fixture(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    release = threading.Event()

    def log_message(self, *_):
        pass

    def body(self):
        return read_chunked(self.rfile, self.headers)

    def do_GET(self):
        self.do_POST()

    def do_POST(self):
        body = self.body()
        if self.path == "/events":
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Connection", "close")
            self.end_headers()
            self.wfile.write(b"data: first\n\n")
            self.wfile.flush()
            self.release.wait(12)
            self.wfile.write(b"data: last\n\n")
            self.wfile.flush()
            self.close_connection = True
            return
        if self.path == "/large-response":
            data, content_type = b"large-response-" * 100000, "application/octet-stream"
        elif self.path.startswith("/burst"):
            data, content_type = b"burst-payload-" * 160, "text/plain"
        else:
            value = {
                "id": "resp_prototype", "ok": True, "path": self.path,
                "input": body.decode("utf-8", errors="replace") if len(body) < 4096 else None,
                "length": len(body), "sha256": hashlib.sha256(body).hexdigest(),
                "trace": self.headers.get_all("X-Trace", []),
            }
            data, content_type = json.dumps(value, ensure_ascii=False).encode(), "application/json"
        self.send_response(200)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("X-Fixture", "aicat-e2e")
        self.end_headers()
        self.wfile.write(data)
