#!/usr/bin/env python3
"""Native Windows SCM service e2e with a real Coddy binary and no model.

Run from an elevated Windows console. The Windows CI job is elevated and runs
this after the Go suite. Unix jobs do not invoke this script.
"""

from __future__ import annotations

import argparse
import ctypes
import json
import os
import re
from pathlib import Path
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import time
import urllib.request

SERVICE = "Coddy"


def run(*args: str, timeout: int = 60, check: bool = True, env: dict[str, str] | None = None) -> subprocess.CompletedProcess[str]:
    result = subprocess.run(args, text=True, capture_output=True, timeout=timeout, check=False, env=env)
    if check and result.returncode != 0:
        raise AssertionError(
            f"command failed ({result.returncode}): {args!r}\nstdout: {result.stdout}\nstderr: {result.stderr}"
        )
    return result


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def wait_for(description: str, probe, timeout: int = 45) -> None:
    deadline = time.monotonic() + timeout
    last_error = None
    while time.monotonic() < deadline:
        try:
            if probe():
                return
        except Exception as err:  # The listener is expected to refuse while starting.
            last_error = err
        time.sleep(0.2)
    raise AssertionError(f"timed out waiting for {description}: {last_error}")


def http_ready(port: int) -> bool:
    with urllib.request.urlopen(f"http://127.0.0.1:{port}/v1/models", timeout=2) as response:
        return response.status == 200


def port_closed(port: int) -> bool:
    with socket.socket() as sock:
        sock.settimeout(1)
        return sock.connect_ex(("127.0.0.1", port)) != 0


def service_state(state: str) -> bool:
    result = run("sc.exe", "query", SERVICE, check=False)
    return result.returncode == 0 and state in result.stdout.upper()


def write_config(path: Path, home: Path, port: int) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    home.mkdir(parents=True, exist_ok=True)
    log = home / "service.log"
    path.write_text(
        "providers:\n"
        "  - name: dummy\n"
        "    type: openai\n"
        "    api_base: http://127.0.0.1:1\n"
        "    api_key: dummy\n"
        "models:\n"
        "  - model: dummy/model\n"
        "    max_tokens: 128\n"
        "agent:\n"
        "  model: dummy/model\n"
        "httpserver:\n"
        "  host: 127.0.0.1\n"
        f"  port: {port}\n"
        "scheduler:\n"
        "  enable: false\n"
        "logger:\n"
        "  outputs: [file]\n"
        f"  file: {json.dumps(str(log))}\n",
        encoding="utf-8",
    )


def visible_console() -> bool:
    if os.name != "nt":
        return False
    kernel = ctypes.windll.kernel32
    kernel.GetConsoleWindow.restype = ctypes.c_void_p
    hwnd = kernel.GetConsoleWindow()
    return bool(hwnd and ctypes.windll.user32.IsWindowVisible(ctypes.c_void_p(hwnd)))


def check_console(pid: int) -> None:
    # Run in a separate process so the runner keeps its own console.
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel.FreeConsole()
    if not kernel.AttachConsole(pid):
        if ctypes.get_last_error() == 6:  # ERROR_INVALID_HANDLE: no console
            return
        raise ctypes.WinError(ctypes.get_last_error())
    if visible_console():
        raise AssertionError(f"process {pid} has a visible console")


def check_windowless(binary: Path, gui: bool) -> None:
    if os.name == "nt":
        # Windows chooses the initial console before the launcher reads argv.
        with binary.open("rb") as stream:
            stream.seek(0x3C)
            pe_offset, = struct.unpack("<I", stream.read(4))
            stream.seek(pe_offset + 24 + 68)
            subsystem, = struct.unpack("<H", stream.read(2))
        if subsystem != (2 if gui else 3):  # WINDOWS_GUI / WINDOWS_CUI
            raise AssertionError(f"unexpected PE subsystem {subsystem}")

    coddy = str(binary)
    if "hide-terminal" not in run(coddy, "serve", "--help").stderr:
        raise AssertionError("the windowless binary lost redirected stderr")
    with tempfile.TemporaryDirectory(prefix="coddy-windowless-") as directory:
        home = Path(directory)
        config = home / "config.yaml"
        port = free_port()
        control = ("--home", directory)
        start = [coddy, "serve", "--hide-terminal", *control, "--config", str(config)]

        def running() -> tuple[int, int]:
            status = run(coddy, "serve", "status", *control).stdout
            ids = dict(re.findall(r"^  (pid|worker) +([0-9]+)$", status, re.MULTILINE))
            if "-hide-terminal=true" not in status or len(ids) != 2:
                raise AssertionError(f"unexpected windowless status: {status}")
            if os.name == "nt":
                for pid in ids.values():
                    run(sys.executable, __file__, "--check-console", pid)
            return int(ids["pid"]), int(ids["worker"])

        try:
            shared = visible_console()
            config.write_text("providers: [", encoding="utf-8")
            invalid = run(*start, check=False)
            if invalid.returncode == 0 or not invalid.stderr.strip():
                raise AssertionError("invalid config did not produce a startup error")
            write_config(config, home, port)
            if gui:
                subprocess.run(start, creationflags=subprocess.DETACHED_PROCESS, timeout=60, check=True)
            else:
                run(*start)
            if shared and not visible_console():
                raise AssertionError("launcher hid the calling shell")
            wait_for("windowless start", lambda: http_ready(port))
            before = running()
            run(coddy, "serve", "restart", *control)
            wait_for("windowless restart", lambda: http_ready(port))
            after = running()
            if before[0] == after[0] or before[1] == after[1]:
                raise AssertionError(f"restart did not replace both processes: {before} -> {after}")
        finally:
            run(coddy, "serve", "stop", *control)
            wait_for("windowless stop", lambda: port_closed(port))


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", default="build/coddy.exe")
    parser.add_argument("--windowless", action="store_true", help="test the dispatcher without installing a service")
    parser.add_argument("--gui", action="store_true", help="expect a Windows GUI binary")
    parser.add_argument("--check-console", type=int, help=argparse.SUPPRESS)
    args = parser.parse_args()
    if os.name != "nt" and (not args.windowless or args.gui):
        raise SystemExit("this e2e requires native Windows")
    if args.check_console:
        check_console(args.check_console)
        return 0
    if args.windowless:
        check_windowless(Path(args.binary).resolve(strict=True), args.gui)
        print("PASS windowless dispatcher")
        return 0
    if not ctypes.windll.shell32.IsUserAnAdmin():
        raise SystemExit("run this e2e from an elevated Windows console")
    binary_source = Path(args.binary).resolve()
    if not binary_source.is_file():
        raise SystemExit(f"Coddy binary not found: {binary_source}")
    if run("sc.exe", "query", SERVICE, check=False).returncode == 0:
        raise SystemExit(f"the {SERVICE} service already exists; refusing to replace it")

    with tempfile.TemporaryDirectory(prefix="coddy-service-e2e-") as temporary:
        root = Path(temporary)
        binary = root / "Program Files" / "Coddy" / "coddy.exe"
        binary.parent.mkdir(parents=True)
        shutil.copy2(binary_source, binary)
        coddy = str(binary)

        service_home = root / "service home"
        service_config = root / "external config" / "service.yaml"
        daemon_home = root / "daemon home"
        daemon_config = root / "daemon config" / "daemon.yaml"
        service_port = free_port()
        daemon_port = free_port()
        while daemon_port == service_port:
            daemon_port = free_port()
        write_config(service_config, service_home, service_port)
        write_config(daemon_config, daemon_home, daemon_port)
        service_args = ("--home", str(service_home), "--config", str(service_config))
        service_control_args = ("--home", str(service_home))
        daemon_args = ("--home", str(daemon_home), "--config", str(daemon_config))
        daemon_control_args = ("--home", str(daemon_home))
        session_meta = service_home / "sessions" / "scm-test" / "session.json"
        session_meta.parent.mkdir(parents=True)
        session_meta.write_text(json.dumps({"id": "scm-test", "pinned": True}), encoding="utf-8")
        try:
            run(coddy, "serve", "install", *service_args, timeout=75)
            wait_for("SCM Running and HTTP readiness", lambda: service_state("RUNNING") and http_ready(service_port))
            # Session mutations require the running runtime's authenticated IPC.
            run(coddy, "sessions", "update", "scm-test", "--title", "SCM pipe",
                env={**os.environ, "CODDY_HOME": str(service_home), "CODDY_CONFIG": str(service_config)})
            if json.loads(session_meta.read_text(encoding="utf-8"))["title"] != "SCM pipe":
                raise AssertionError("the SCM runtime did not update the session")
            status = run(coddy, "serve", "status", *service_control_args).stdout.lower()
            if "windows service" not in status or "running" not in status:
                raise AssertionError(f"unexpected service status: {status}")

            # A running service is stopped, reconfigured and started again.
            run(coddy, "serve", "install", *service_args, timeout=75)
            wait_for("reinstalled service", lambda: service_state("RUNNING") and http_ready(service_port))

            run(coddy, "serve", "stop", *service_control_args)
            wait_for("service stop", lambda: service_state("STOPPED") and port_closed(service_port))
            run(coddy, "serve", "restart", *service_control_args, timeout=75)
            wait_for("service restart", lambda: service_state("RUNNING") and http_ready(service_port))

            # An explicitly different home must control the daemon, not the
            # executable-matching SCM service.
            run(coddy, "serve", "--daemon", *daemon_args)
            wait_for("daemon readiness", lambda: http_ready(daemon_port))
            run(coddy, "serve", "stop", *daemon_control_args)
            wait_for("daemon stop", lambda: port_closed(daemon_port))
            if not service_state("RUNNING") or not http_ready(service_port):
                raise AssertionError("daemon control stopped or reconfigured the SCM service")

            run(coddy, "serve", "uninstall", *service_control_args)
            wait_for("service removal", lambda: run("sc.exe", "query", SERVICE, check=False).returncode != 0)
            wait_for("service process exit", lambda: port_closed(service_port))
        finally:
            run(coddy, "serve", "stop", *daemon_control_args, check=False)
            cleanup_errors = []
            if run("sc.exe", "query", SERVICE, check=False).returncode == 0:
                cleanup = run(coddy, "serve", "uninstall", *service_control_args, check=False)
                if cleanup.returncode != 0:
                    cleanup_errors.append(f"service uninstall failed: {cleanup.stdout}\n{cleanup.stderr}")
            if cleanup_errors:
                message = "\n".join(cleanup_errors)
                if sys.exc_info()[0] is None:
                    raise AssertionError(message)
                print(message, file=sys.stderr)
            events = run(
                "wevtutil.exe",
                "qe",
                "Application",
                "/q:*[System[Provider[@Name='Coddy']]]",
                "/f:text",
                "/c:5",
                "/rd:true",
                check=False,
            )
            if events.returncode == 0 and events.stdout.strip():
                print(f"\n--- Coddy Windows event log ---\n{events.stdout}")
            for log in (service_home / "service.log", daemon_home / "service.log"):
                if log.is_file():
                    print(f"\n--- {log} ---\n{log.read_text(encoding='utf-8', errors='replace')}")
    print("PASS native Windows SCM service e2e")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
