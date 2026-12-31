#!/usr/bin/env python3
"""Swarm e2e: a ring of three relays, three agents, and one that only dials out.

Self-contained. It boots real processes - three ``coddy serve`` relays and two
``coddy serve`` agents - wires them into the topology below, and then acts as the
client would.

    client -> outer --+-> middle --+-> agent8   (reachable, dialled by middle)
                      |            |\\-> agent9   (likewise)
                      |            \\-> relay3
                      \\-> relay3 --+---> agent7 (dials out, no inbound port)
                                    \\---> outer  (the edge that closes the ring)

``relay3`` is reachable two ways *and* knows its way back to ``outer``, so this
is a real cycle rather than a diamond: a walk that did not keep track of where
it had been would go round it forever.

What it proves, in order:

1. an agent registers itself and appears in its relay's node list;
2. a client drives a node through a relay's mount;
3. a client drives an agent two relays away by writing the path out;
4. an agent with no advertised address is driven over the connection it opened;
5. sessions from every node arrive in one list, labelled by owner;
6. the same session id on two agents stays two sessions;
7. search reaches the work and the machine;
8. the ring is reported once, with the short route chosen and the long one kept;
9. the control plane is refused through a mount;
10. a long transcript is read page by page through a mount and a tunnel;
11. an agent's status document is its own, read through a mount and a tunnel;
12. portable session archives move directly, through one relay and through a
    multi-hop route, with credentials, attachment bytes and a follow-up turn;
13. an offline node fails as that node rather than falling back to local storage;
14. a node that goes away becomes a warning rather than an error.

Requires ``build/coddy`` built with ``-tags "http swarm"``. No external model is
called: sessions are seeded on disk, and follow-ups go to a loopback OpenAI stub.

Environment:

- ``CODDY_BIN`` - path to the binary (default ``<repo>/build/coddy``).
- ``SWARM_PORT_BASE`` - first of six loopback ports (default 19940).
"""

from __future__ import annotations

import base64
import io
import json
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any

R1_CLIENT = "outer-client-token"
R2_CLIENT = "middle-client-token"
R3_CLIENT = "inner-client-token"
PAIRING = "pairing-token"
AGENT7_TOKEN = "agent7-own-token"
AGENT8_TOKEN = "agent8-own-token"
AGENT9_TOKEN = "agent9-own-token"

STUB_MODEL = "stub/model"
TRANSFER_FACT = "lunar notebook"
PNG_BYTES = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
)


def agent_models(api_base: str) -> str:
    return f"""\
providers:
  - name: stub
    type: openai
    api_base: "{api_base}"
    api_key: "dummy-not-used"
models:
  - model: "{STUB_MODEL}"
    max_tokens: 256
    stream: false
agent:
  model: "{STUB_MODEL}"
"""


class OpenAIStub:
    """A blocking OpenAI-compatible endpoint that never leaves localhost."""

    def __init__(self) -> None:
        self.requests: list[bytes] = []
        self.lock = threading.Lock()
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, _format: str, *args: Any) -> None:
                return

            def do_POST(self) -> None:
                raw = self.rfile.read(int(self.headers.get("Content-Length", "0")))
                if not self.path.endswith("/chat/completions"):
                    self.send_error(404)
                    return
                with outer.lock:
                    outer.requests.append(raw)
                answer = f"stub continuation remembers {TRANSFER_FACT}"
                try:
                    streaming = bool(json.loads(raw or b"{}").get("stream"))
                except json.JSONDecodeError:
                    streaming = False
                if streaming:
                    self.send_response(200)
                    self.send_header("Content-Type", "text/event-stream")
                    self.end_headers()
                    chunk = {"choices": [{"index": 0, "delta": {"content": answer}, "finish_reason": None}]}
                    end = {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]}
                    self.wfile.write((f"data: {json.dumps(chunk)}\n\ndata: {json.dumps(end)}\n\ndata: [DONE]\n\n").encode())
                    return
                payload = {
                    "id": "chatcmpl-stub", "object": "chat.completion", "created": int(time.time()), "model": STUB_MODEL,
                    "choices": [{"index": 0, "message": {"role": "assistant", "content": answer}, "finish_reason": "stop"}],
                    "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
                }
                body = json.dumps(payload).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}/v1"

    def count(self) -> int:
        with self.lock:
            return len(self.requests)

    def saw_fact_since(self, index: int) -> bool:
        with self.lock:
            return any(TRANSFER_FACT.encode() in raw for raw in self.requests[index:])

    def close(self) -> None:
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)


llm_stub: OpenAIStub | None = None

procs: list[subprocess.Popen] = []
tmpdirs: list[Path] = []


def repo_root() -> Path:
    return Path(__file__).resolve().parents[2]


def fail(msg: str) -> None:
    print("FAIL:", msg, file=sys.stderr)
    cleanup()
    raise SystemExit(1)


def ok(msg: str) -> None:
    print("  ok:", msg)


def cleanup() -> None:
    global llm_stub
    for p in procs:
        if p.poll() is None:
            try:
                os.killpg(os.getpgid(p.pid), signal.SIGTERM)
            except (ProcessLookupError, PermissionError):
                p.terminate()
    for p in procs:
        try:
            p.wait(timeout=5)
        except subprocess.TimeoutExpired:
            p.kill()
    for d in tmpdirs:
        shutil.rmtree(d, ignore_errors=True)
    if llm_stub is not None:
        llm_stub.close()
        llm_stub = None


def call_raw(method: str, url: str, token: str | None, body: bytes | None = None,
             headers: dict[str, str] | None = None) -> tuple[int, Any, bytes]:
    req = urllib.request.Request(url, data=body, method=method)
    if token:
        req.add_header("Authorization", "Bearer " + token)
    for name, value in (headers or {}).items():
        req.add_header(name, value)
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            return resp.status, resp.headers, resp.read()
    except urllib.error.HTTPError as e:
        return e.code, e.headers, e.read()


def call_json(method: str, url: str, token: str | None, body: dict[str, Any]) -> tuple[int, Any, str]:
    data = json.dumps(body).encode("utf-8")
    req = urllib.request.Request(url, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    req.add_header("Accept", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            return resp.status, (json.loads(raw) if raw.strip().startswith(("{", "[")) else {}), raw
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", errors="replace")
        return e.code, {}, raw


def call(method: str, url: str, token: str | None) -> tuple[int, Any, str]:
    req = urllib.request.Request(url, method=method)
    req.add_header("Accept", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            return resp.status, (json.loads(raw) if raw.strip().startswith(("{", "[")) else {}), raw
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", errors="replace")
        try:
            parsed = json.loads(raw) if raw.strip().startswith(("{", "[")) else {}
        except json.JSONDecodeError:
            parsed = {}
        return e.code, parsed, raw


def spawn(args: list[str]) -> subprocess.Popen:
    proc = subprocess.Popen(
        args,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        start_new_session=True,
    )
    procs.append(proc)
    return proc


def workdir(prefix: str) -> Path:
    d = Path(tempfile.mkdtemp(prefix=prefix))
    tmpdirs.append(d)
    return d


def wait_ready(url: str, token: str | None, want: tuple[int, ...] = (200,)) -> None:
    for _ in range(160):
        try:
            code, _, _ = call("GET", url, token)
            if code in want:
                return
        except OSError:
            pass
        time.sleep(0.25)
    fail(f"{url} never became ready")


def boot_relay(binary: Path, name: str, port: int, client_token: str, config: str | None) -> str:
    home = workdir(f"coddy-swarm-{name}-")
    # A relay-only process: the agent API stays off, so every flag here is the
    # relay's own.
    args = [str(binary), "serve", "--swarm", "--http=false", "--home", str(home),
            "--swarm-host", "127.0.0.1", "--swarm-port", str(port),
            "--swarm-auth-token", client_token, "--swarm-pairing-token", PAIRING]
    if config:
        cfg = home / "config.yaml"
        cfg.write_text(config, encoding="utf-8")
        args += ["--config", str(cfg)]
    spawn(args)
    base = f"http://127.0.0.1:{port}"
    wait_ready(f"{base}/swarm/info", None)
    return base


def boot_agent(binary: Path, name: str, port: int, config: str, token: str) -> tuple[str, Path, subprocess.Popen, Path]:
    home = workdir(f"coddy-agent-{name}-")
    cfg = home / "config.yaml"
    cfg.write_text(config, encoding="utf-8")
    work = workdir(f"coddy-work-{name}-")
    proc = spawn([str(binary), "serve", "--home", str(home), "--config", str(cfg),
                  "--cwd", str(work), "-H", "127.0.0.1", "-P", str(port),
                  "--auth-token", token])
    base = f"http://127.0.0.1:{port}"
    wait_ready(f"{base}/v1/models", token, want=(200, 401))
    return base, home, proc, work


def seed_session(home: Path, sid: str, title: str, cwd: str, first_message: str) -> None:
    """Writes a session bundle the way the agent would, so the list has content
    without needing a model."""
    d = home / "sessions" / sid
    d.mkdir(parents=True, exist_ok=True)
    (d / "session.json").write_text(json.dumps({
        "version": 1, "id": sid, "cwd": cwd, "mode": "agent",
        "title": title, "updatedAt": "2026-09-08T12:00:00Z", "activitySeq": 1,
    }), encoding="utf-8")
    (d / "messages.json").write_text(json.dumps({
        "version": 1, "messages": [
            {"role": "user", "content": first_message},
            {"role": "assistant", "content": "Done."},
        ]
    }), encoding="utf-8")


def seed_long_session(home: Path, sid: str, turns: int) -> int:
    """Writes a session of `turns` turns - a prompt, a tool step and an answer
    each - for the paged transcript reads, and returns its message count."""
    d = home / "sessions" / sid
    d.mkdir(parents=True, exist_ok=True)
    (d / "session.json").write_text(json.dumps({
        "version": 1, "id": sid, "cwd": "/srv/long", "mode": "agent",
        "title": "A long conversation", "updatedAt": "2026-09-08T12:00:00Z",
    }), encoding="utf-8")
    messages: list[dict[str, Any]] = []
    for i in range(1, turns + 1):
        call_id = f"call_{i}"
        messages += [
            {"role": "user", "content": f"prompt {i}"},
            {"role": "assistant", "content": "",
             "tool_calls": [{"id": call_id, "name": "read_file", "input": '{"path":"a.go"}'}]},
            {"role": "tool", "content": f"result {i}", "tool_call_id": call_id},
            {"role": "assistant", "content": f"answer {i}"},
        ]
    (d / "messages.json").write_text(json.dumps({"version": 1, "messages": messages}), encoding="utf-8")
    return len(messages)


def seed_transfer_session(home: Path, sid: str) -> None:
    """Writes a cold session whose user row owns an image attachment."""
    d = home / "sessions" / sid
    assets = d / "assets"
    assets.mkdir(parents=True, exist_ok=True)
    asset = assets / "upload.png"
    asset.write_bytes(PNG_BYTES)
    now = "2026-12-30T12:00:00Z"
    (d / "session.json").write_text(json.dumps({
        "version": 1, "id": sid, "cwd": "/tmp/portable-source", "mode": "agent",
        "selectedModelId": STUB_MODEL, "title": "Portable transfer",
        "createdAt": now, "updatedAt": now, "activitySeq": 1,
    }), encoding="utf-8")
    (d / "messages.json").write_text(json.dumps({"version": 1, "messages": [
        {
            "role": "user", "content": f"Remember the portable fact: {TRANSFER_FACT}.",
            "image_parts": [{
                "name": "upload.png", "file_path": str(asset),
                "mime_type": "image/png", "size": len(PNG_BYTES),
            }],
        },
        {"role": "assistant", "content": f"I will remember {TRANSFER_FACT}."},
    ]}), encoding="utf-8")


def require_archive_info(info: dict[str, Any], where: str) -> None:
    missing = [k for k in ("id", "title", "cwd", "model", "createdAt", "updatedAt", "files", "bytes") if k not in info]
    if missing:
        fail(f"{where}: archive information misses {missing}: {info}")
    if not isinstance(info["files"], int) or info["files"] < 3 or not isinstance(info["bytes"], int) or info["bytes"] <= 0:
        fail(f"{where}: improbable archive inventory: {info}")


def export_portable(base: str, sid: str, token: str, where: str) -> bytes:
    code, preview, raw = call("GET", f"{base}/coddy/sessions/{sid}/export?preview=1", token)
    if code != 200:
        fail(f"{where}: export preview: {code} {raw[:300]}")
    require_archive_info(preview, where)
    if preview["id"] != sid or preview["model"] != STUB_MODEL:
        fail(f"{where}: export preview names the wrong session or model: {preview}")
    code, headers, archive = call_raw("GET", f"{base}/coddy/sessions/{sid}/export", token)
    if code != 200:
        fail(f"{where}: export download: {code} {archive[:300]!r}")
    if not headers.get("Content-Type", "").startswith("application/zip"):
        fail(f"{where}: export content type {headers.get('Content-Type')!r}")
    if "attachment" not in headers.get("Content-Disposition", ""):
        fail(f"{where}: export is not offered as an attachment: {headers.get('Content-Disposition')!r}")
    try:
        zf = zipfile.ZipFile(io.BytesIO(archive))
        names = set(zf.namelist())
        if "manifest.json" not in names or "session/assets/upload.png" not in names:
            fail(f"{where}: archive entries miss the manifest or attachment: {sorted(names)}")
        if zf.read("session/assets/upload.png") != PNG_BYTES:
            fail(f"{where}: attachment bytes changed in the archive")
    except (zipfile.BadZipFile, KeyError) as e:
        fail(f"{where}: invalid archive zip: {e}")
    return archive


def import_portable(base: str, archive: bytes, token: str, cwd: Path, source_id: str, where: str) -> str:
    query = urllib.parse.urlencode({"cwd": str(cwd), "model": STUB_MODEL})
    zip_headers = {"Content-Type": "application/zip", "Accept": "application/json"}
    code, _, raw = call_raw("POST", f"{base}/coddy/sessions/import?preview=1&{query}", token, archive, zip_headers)
    if code != 200:
        fail(f"{where}: import preview: {code} {raw[:300]!r}")
    preview = json.loads(raw)
    require_archive_info(preview, where)
    if preview.get("modelAvailable") is not True:
        fail(f"{where}: the selected destination model is not available: {preview}")
    code, _, raw = call_raw("POST", f"{base}/coddy/sessions/import?{query}", token, archive, zip_headers)
    if code != 201:
        fail(f"{where}: import: {code} {raw[:300]!r}")
    created = json.loads(raw)
    require_archive_info(created, where)
    new_id = created["id"]
    if not new_id or new_id == source_id or created["cwd"] != str(cwd) or created["model"] != STUB_MODEL:
        fail(f"{where}: bad imported session binding: {created}")
    return new_id


def verify_imported(base: str, sid: str, token: str, stub: OpenAIStub, where: str) -> None:
    code, headers, asset = call_raw("GET", f"{base}/coddy/sessions/{sid}/assets/upload.png", token)
    if code != 200 or asset != PNG_BYTES or not headers.get("Content-Type", "").startswith("image/png"):
        fail(f"{where}: attachment read: {code}, {len(asset)} bytes, {headers.get('Content-Type')!r}")
    before = stub.count()
    payload = json.dumps({"model": "agent", "input": "What portable fact did you remember?", "stream": False}).encode()
    code, _, raw = call_raw("POST", f"{base}/v1/responses", token, payload, {
        "Content-Type": "application/json", "Accept": "application/json", "X-Coddy-Session-ID": sid,
    })
    if code != 200:
        fail(f"{where}: follow-up turn: {code} {raw[:400]!r}")
    if TRANSFER_FACT.encode() not in raw:
        fail(f"{where}: the follow-up answer did not come back through the API: {raw[:400]!r}")
    if not stub.saw_fact_since(before):
        fail(f"{where}: the provider request did not carry the imported history")


def portable_round_trip(source_base: str, dest_base: str, source_token: str, dest_token: str,
                        source_home: Path, sid: str, dest_cwd: Path, stub: OpenAIStub, where: str) -> bytes:
    seed_transfer_session(source_home, sid)
    archive = export_portable(source_base, sid, source_token, where)
    imported = import_portable(dest_base, archive, dest_token, dest_cwd, sid, where)
    verify_imported(dest_base, imported, dest_token, stub, where)
    return archive


def portable_actions(base: str, token: str, home: Path, cwd: Path, archive: bytes, name: str) -> None:
    target = f"sess_action_{name}"
    original = f"existing target {name}"
    seed_session(home, target, "Existing target", str(cwd), original)
    headers = {"Content-Type": "application/zip", "Accept": "application/json"}

    def post(sid: str, query: dict[str, str], status: int) -> dict[str, Any]:
        url = f"{base}/coddy/sessions/{sid}/import?{urllib.parse.urlencode(query)}"
        code, _, raw = call_raw("POST", url, token, archive, headers)
        if code != status:
            fail(f"{name}: {query} returned {code}, expected {status}: {raw[:300]!r}")
        return json.loads(raw) if status in (200, 201) else {}

    def stored(sid: str) -> list[dict[str, Any]]:
        path = home / "sessions" / sid / "messages.json"
        if not path.is_file():
            fail(f"{name}: no persisted transcript for {sid}")
        return json.loads(path.read_text(encoding="utf-8"))["messages"]

    missing = f"sess_missing_{name}"
    post(missing, {"action": "merge"}, 404)
    if (home / "sessions" / missing).exists():
        fail(f"{name}: missing target was created without the fresh marker")
    merged = post(target, {"action": "merge"}, 200)
    entries = merged.get("entries")
    messages = stored(target)
    if merged.get("id") != target or not isinstance(entries, int) or entries <= 0 or len(messages) != 2 + entries:
        fail(f"{name}: merge did not append the reported entries: {merged}, {len(messages)} messages")
    if original not in json.dumps(messages[:2]) or TRANSFER_FACT not in json.dumps(messages[2:]):
        fail(f"{name}: merged transcript lost existing or imported context")

    restored = post(target, {"action": "restore", "project": str(cwd)}, 201)
    restored_id = restored.get("id")
    if not restored_id or restored_id == target or restored.get("entries") != entries:
        fail(f"{name}: restore did not create a separate session: {restored}")
    if stored(target) != messages or len(stored(restored_id)) != entries or TRANSFER_FACT not in json.dumps(stored(restored_id)):
        fail(f"{name}: restore changed the target or lost the imported context")
    meta = json.loads((home / "sessions" / restored_id / "session.json").read_text(encoding="utf-8"))
    if meta.get("cwd") != str(cwd):
        fail(f"{name}: restore selected the wrong destination: {meta.get('cwd')!r}")

    fresh = post(missing, {"action": "merge", "fresh": "1"}, 200)
    if fresh.get("id") != missing or fresh.get("entries") != entries or TRANSFER_FACT not in json.dumps(stored(missing)):
        fail(f"{name}: fresh merge did not persist the archive: {fresh}")
    scope = f"sess_scope_{name}"
    fresh_restore = post(scope, {"action": "restore", "project": str(cwd), "fresh": "1"}, 201)
    fresh_id = fresh_restore.get("id")
    if (not fresh_id or fresh_id == scope or fresh_restore.get("entries") != entries
            or (home / "sessions" / scope).exists() or TRANSFER_FACT not in json.dumps(stored(fresh_id))):
        fail(f"{name}: fresh restore created its scope or lost the archive: {fresh_restore}")
    post(target, {"action": "merge", "fresh": "1"}, 409)
    if stored(target) != messages:
        fail(f"{name}: fresh marker overwrote an existing target")


def read_long_session_in_pages(base: str, token: str, total: int, where: str) -> None:
    """Reads a seeded long session the way the web UI does (issue #338): the
    newest page, then older pages until the first message, each with the tool
    calls of its own messages only."""
    code, page, raw = call("GET", f"{base}/messages?limit=10", token)
    if code != 200:
        fail(f"{where}: the newest page: {code} {raw[:200]}")
    window = page.get("window") or {}
    msgs = page.get("messages") or []
    if window.get("total") != total or window.get("offset", 0) <= 0:
        fail(f"{where}: the newest page should start inside the history: {window}")
    if window["offset"] + len(msgs) != total or msgs[0].get("role") != "user":
        fail(f"{where}: the newest page should end the history and open with a prompt: {window}, {msgs[:1]}")
    read = len(msgs)
    offset = window["offset"]
    for _ in range(total):
        code, calls, raw = call("GET", f"{base}/tool-calls?from={offset}&to={offset + len(msgs)}", token)
        issued = {m.get("tool_call_id") for m in msgs if m.get("tool_call_id")}
        got = {c.get("toolCallId") for c in (calls or {}).get("toolCalls", [])}
        if code != 200 or got != issued:
            fail(f"{where}: the tool calls of the page at {offset}: {code} {sorted(got)} want {sorted(issued)}")
        if offset == 0:
            break
        code, page, raw = call("GET", f"{base}/messages?limit=10&before={offset}", token)
        msgs = page.get("messages") or []
        window = page.get("window") or {}
        if code != 200 or not msgs or window.get("offset", -1) + len(msgs) != offset:
            fail(f"{where}: the page before {offset} does not join it: {code} {window} {raw[:200]}")
        offset = window["offset"]
        read += len(msgs)
    if read != total:
        fail(f"{where}: the pages held {read} messages, the history {total}")


def wait_for_node(relay: str, token: str, name: str) -> None:
    for _ in range(120):
        code, body, _ = call("GET", f"{relay}/swarm/nodes", token)
        if code == 200:
            for node in body.get("nodes", []):
                if node.get("name") == name and node.get("online"):
                    return
        time.sleep(0.25)
    fail(f"node {name} never registered into {relay}")


def main() -> int:
    global llm_stub
    binary = Path(os.environ.get("CODDY_BIN", str(repo_root() / "build" / "coddy")))
    if not binary.exists():
        fail(f"{binary} not found; build it with: make build TAGS=\"http swarm\"")

    base_port = int(os.environ.get("SWARM_PORT_BASE", "19940"))
    p_r1, p_r2, p_r3, p_a7, p_a8, p_a9 = (base_port + i for i in range(6))
    llm_stub = OpenAIStub()
    model_config = agent_models(llm_stub.url)

    print("booting the swarm")
    # Innermost relay first: the ones above it point at it.
    # relay3 also knows the outer relay, which is the edge that closes the ring.
    # It is added after the outer relay exists, further down.
    r3 = boot_relay(binary, "inner", p_r3, R3_CLIENT, None)
    r2 = boot_relay(binary, "middle", p_r2, R2_CLIENT, f"""\
swarm:
  name: "middle"
  upstreams:
    - name: "relay3"
      url: "http://127.0.0.1:{p_r3}"
      kind: "relay"
      token: "{R3_CLIENT}"
""")
    # The outer relay reaches relay3 both through the middle and directly. That
    # shortcut is what turns the chain into a ring.
    r1 = boot_relay(binary, "outer", p_r1, R1_CLIENT, f"""\
swarm:
  name: "outer"
  upstreams:
    - name: "middle"
      url: "http://127.0.0.1:{p_r2}"
      kind: "relay"
      token: "{R2_CLIENT}"
    - name: "shortcut"
      url: "http://127.0.0.1:{p_r3}"
      kind: "relay"
      token: "{R3_CLIENT}"
""")

    # Close the ring: relay3 learns about the outer relay too. The edge has to
    # carry the outer relay's *real* identity, or the graph sees two different
    # relays and the cycle it is meant to exercise never exists.
    code, info, raw = call("GET", f"{r1}/swarm/info", None)
    if code != 200 or not info.get("uuid"):
        fail(f"reading the outer relay's identity: {code} {raw[:200]}")
    outer_uuid = info["uuid"]
    code, _, raw = call_json("POST", f"{r3}/swarm/register", PAIRING, {
        "name": "outer", "kind": "relay", "transport": "direct",
        "advertise_url": f"http://127.0.0.1:{p_r1}",
        "instance_uuid": outer_uuid, "token": R1_CLIENT,
    })
    if code != 200:
        fail(f"closing the ring: {code} {raw[:200]}")

    # agent7 advertises nothing, so it can only dial out.
    agent7_base, home7, _, _ = boot_agent(binary, "agent7", p_a7, model_config + f"""\
swarm:
  join:
    - url: "http://127.0.0.1:{p_r3}"
      name: "agent7"
      pairing_token: "{PAIRING}"
      token: "{AGENT7_TOKEN}"
""", AGENT7_TOKEN)
    # agent8 is reachable and says so.
    agent8_base, home8, agent8_proc, work8 = boot_agent(binary, "agent8", p_a8, model_config + f"""\
swarm:
  join:
    - url: "http://127.0.0.1:{p_r2}"
      name: "agent8"
      pairing_token: "{PAIRING}"
      advertise_url: "http://127.0.0.1:{p_a8}"
      token: "{AGENT8_TOKEN}"
""", AGENT8_TOKEN)
    # agent9 is the second direct node of the middle relay, so a client attached
    # to that one relay can move a session between two different installations.
    agent9_base, home9, _, work9 = boot_agent(binary, "agent9", p_a9, model_config + f"""\
swarm:
  join:
    - url: "http://127.0.0.1:{p_r2}"
      name: "agent9"
      pairing_token: "{PAIRING}"
      advertise_url: "http://127.0.0.1:{p_a9}"
      token: "{AGENT9_TOKEN}"
""", AGENT9_TOKEN)

    wait_for_node(r3, R3_CLIENT, "agent7")
    wait_for_node(r2, R2_CLIENT, "agent8")
    wait_for_node(r2, R2_CLIENT, "agent9")
    ok("both agents registered themselves")

    # 1. the tunnel node is recorded as one, with no address at all
    code, body, raw = call("GET", f"{r3}/swarm/nodes", R3_CLIENT)
    node7 = next((n for n in body.get("nodes", []) if n["name"] == "agent7"), None)
    if not node7 or node7.get("transport") != "tunnel":
        fail(f"agent7 should be registered over a tunnel: {raw}")
    if node7.get("url"):
        fail(f"a dial-out node should advertise no address: {raw}")
    ok("the hidden agent registered over a tunnel with no address")

    # 2. a mount carries a request to a node
    code, body, raw = call("GET", f"{r2}/swarm/nodes/agent8/v1/models", R2_CLIENT)
    if code != 200 or not body.get("data"):
        fail(f"driving agent8 through its relay: {code} {raw[:200]}")
    ok("a client drove a node through its relay")

    # 3. two hops, written out
    two_hops = f"{r1}/swarm/nodes/shortcut/swarm/nodes/agent7/v1/models"
    code, body, raw = call("GET", two_hops, R1_CLIENT)
    if code != 200 or not body.get("data"):
        fail(f"driving agent7 two relays away: {code} {raw[:200]}")
    ok("a client drove an agent two relays away")

    # 4. and the long way round works too
    long_way = f"{r1}/swarm/nodes/middle/swarm/nodes/relay3/swarm/nodes/agent7/v1/models"
    code, _, raw = call("GET", long_way, R1_CLIENT)
    if code != 200:
        fail(f"the long way round the ring should work too: {code} {raw[:200]}")
    ok("the long way round the ring works as well")

    # 5. sessions from everywhere, in one list
    seed_session(home7, "sess_parser", "Refactor the SSE parser", "/srv/parser",
                 "the streaming parser drops the last chunk")
    seed_session(home7, "sess_ringdoc", "Document the ring topology", "/srv/docs",
                 "write up how relays chain")
    seed_session(home8, "sess_parser", "Investigate the same parser bug", "/srv/parser",
                 "reproduce it on the second host")
    seed_session(home8, "sess_train", "Train the reranker", "/data/models",
                 "kick off a training run")

    code, body, raw = call("GET", f"{r1}/swarm/sessions", R1_CLIENT)
    if code != 200:
        fail(f"aggregated list: {code} {raw[:200]}")
    rows = body.get("sessions", [])
    if len(rows) != 4:
        fail(f"expected 4 sessions from the whole swarm, got {len(rows)}: {raw[:400]}")
    if body.get("warnings"):
        fail(f"a healthy swarm should report no warnings: {body['warnings']}")
    ok("every session in the swarm arrived in one list")

    # 6. the same id on two agents stays two sessions
    parsers = [r for r in rows if r["id"] == "sess_parser"]
    if len(parsers) != 2:
        fail(f"the shared session id collapsed: {raw[:400]}")
    if parsers[0]["node_path"] == parsers[1]["node_path"]:
        fail("two rows sharing an id must differ by node")
    if parsers[0].get("agent_uuid") == parsers[1].get("agent_uuid"):
        fail("two rows sharing an id must belong to different agents")
    ok("the same session id on two agents stayed two sessions")

    # 7. routes reflect the ring: the short way, not the long one
    by_id = {r["id"]: r for r in rows}
    ring_row = by_id["sess_ringdoc"]
    if ring_row["node_path"] != ["shortcut", "agent7"]:
        fail(f"expected the short route to agent7, got {ring_row['node_path']}")
    ok("the aggregated rows carry the short route through the ring")

    # 8. search: by the work, and by the machine
    code, body, raw = call("GET", f"{r1}/swarm/sessions?q=parser", R1_CLIENT)
    hits = body.get("sessions", [])
    if len(hits) != 2 or any("parser" not in (h.get("title", "") + h.get("cwd", "")).lower() for h in hits):
        fail(f"searching for the work: {raw[:400]}")
    code, body, raw = call("GET", f"{r1}/swarm/sessions?q=middle", R1_CLIENT)
    if not body.get("sessions"):
        fail(f"searching by a node name should return what it holds: {raw[:300]}")
    if any(h["node_path"][0] != "middle" for h in body["sessions"]):
        fail(f"a node search returned rows from elsewhere: {raw[:300]}")
    ok("search reached both the work and the machine")

    # 9. the topology names the ring once and keeps the long way as an alternate
    code, topo, raw = call("GET", f"{r1}/swarm/topology", R1_CLIENT)
    if code != 200:
        fail(f"topology: {code} {raw[:200]}")
    # The cycle has to actually be in the graph, or nothing below is a test of
    # anything: some edge must point back at the relay the client is attached to.
    if not any(e["to_uuid"] == outer_uuid for e in topo["edges"]):
        fail("the stand claims to be a ring but no edge leads back to the outer relay")
    names = sorted(n["name"] for n in topo["nodes"])
    if names.count("relay3") + names.count("shortcut") != 1:
        fail(f"the ring's shared relay should appear once, got {names}")
    routes = topo.get("routes", {})
    with_alternates = [r for r in routes.values() if r.get("alternates")]
    if not with_alternates:
        fail("a ring should leave at least one node with an alternate route")
    # The cycle leads back to where the client already stands. A route from the
    # relay to itself is nonsense a client might try to follow.
    if topo["root"]["uuid"] in routes:
        fail(f"the ring produced a route back to the relay itself: {routes[topo['root']['uuid']]}")
    for uuid, r in routes.items():
        for path in [r["path"]] + (r.get("alternates") or []):
            if len(path) != len(set(path)):
                fail(f"route to {uuid} repeats a hop: {path}")
    ok("the topology reported the ring once, with a way round kept and no route home")

    # 10. the control plane is not reachable through a mount
    code, _, raw = call("POST", f"{r1}/swarm/nodes/middle/swarm/register", R1_CLIENT)
    if code != 404:
        fail(f"registration must not be reachable through a mount: {code} {raw[:200]}")
    ok("the control plane stayed off the mount")

    # 11. a long transcript is read page by page through the mounts, the page
    #     travelling in the query to a dialled node and through a tunnel alike
    for home, route, token, where in (
        (home8, f"{r2}/swarm/nodes/agent8", R2_CLIENT, "agent8 through its relay"),
        (home7, f"{r1}/swarm/nodes/shortcut/swarm/nodes/agent7", R1_CLIENT,
         "agent7 over its tunnel, two relays away"),
    ):
        total = seed_long_session(home, "sess_long", 40)
        read_long_session_in_pages(f"{route}/coddy/sessions/sess_long", token, total, where)
    ok("a long transcript was read page by page through a mount and through a tunnel")

    # 12. the status document read through a mount is the agent's own, not the
    #     relay's: it names the agent's port and the home it was started in, and
    #     carries nothing of the sessions seeded above or of the tokens
    for route, token, port, name, where in (
        (f"{r2}/swarm/nodes/agent8", R2_CLIENT, p_a8, "agent8", "agent8 through its relay"),
        (f"{r1}/swarm/nodes/shortcut/swarm/nodes/agent7", R1_CLIENT, p_a7, "agent7", "agent7 over its tunnel, two relays away"),
    ):
        code, doc, raw = call("GET", f"{route}/coddy/status", token)
        if code != 200 or doc.get("object") != "coddy.status":
            fail(f"{where}: /coddy/status: {code} {raw[:200]}")
        rows = [r for r in doc.get("subsystems", []) if r.get("kind") == "httpserver"]
        if len(rows) != 1 or rows[0].get("state") != "running" or not str(rows[0].get("address", "")).endswith(f":{port}"):
            fail(f"{where}: the document is not {name}'s own: want the HTTP API on :{port}, got {rows}")
        config_file = (doc.get("process") or {}).get("configFile", "")
        if f"coddy-agent-{name}-" not in config_file:
            fail(f"{where}: the document names another configuration file: {config_file!r}")
        for private in ("Refactor the SSE parser", "Train the reranker", "/srv/parser", "/data/models",
                        "sess_parser", AGENT7_TOKEN, AGENT8_TOKEN, PAIRING, R1_CLIENT, R2_CLIENT, R3_CLIENT):
            if private in raw:
                fail(f"{where}: the status document carries {private!r}")
    ok("an agent's status document came through a mount and through a tunnel, its own each time")

    # 13. portable archives cross direct authenticated HTTP, one relay, and a
    #     multi-hop route. Every round trip carries an attachment and continues
    #     against the local scripted provider; nothing calls an external model.
    if llm_stub is None:
        fail("the local LLM stub did not start")
    for direct_base, token in ((agent8_base, AGENT8_TOKEN), (agent9_base, AGENT9_TOKEN)):
        code, _, raw = call("GET", f"{direct_base}/coddy/sessions/sess_portable_direct/export?preview=1", None)
        if code != 401:
            fail(f"direct export without the node credential: {code} {raw[:200]}")
        code, _, raw = call("GET", f"{direct_base}/coddy/sessions/sess_portable_direct/export?preview=1", "wrong-token")
        if code != 401:
            fail(f"direct export with a wrong node credential: {code} {raw[:200]}")
    code, _, raw = call("GET", f"{r2}/swarm/nodes/agent8/coddy/sessions/sess_portable_direct/export?preview=1", None)
    if code != 401:
        fail(f"relay export without the client credential: {code} {raw[:200]}")
    ok("archive export stayed behind node and relay credentials")

    direct_archive = portable_round_trip(agent8_base, agent9_base, AGENT8_TOKEN, AGENT9_TOKEN,
                                         home8, "sess_portable_direct", work9, llm_stub,
                                         "direct authenticated transfer")
    portable_actions(agent9_base, AGENT9_TOKEN, home9, work9, direct_archive, "direct")
    ok("a portable session moved directly between authenticated agents, attachment and follow-up included")

    one_relay_source = f"{r2}/swarm/nodes/agent8"
    one_relay_dest = f"{r2}/swarm/nodes/agent9"
    relay_archive = portable_round_trip(
        one_relay_source, one_relay_dest, R2_CLIENT, R2_CLIENT,
        home8, "sess_portable_relay", work9, llm_stub, "single relay transfer",
    )
    portable_actions(one_relay_dest, R2_CLIENT, home9, work9, relay_archive, "relay")
    ok("a portable session moved between two nodes of one relay, attachment and follow-up included")

    multi_hop_source = f"{r1}/swarm/nodes/shortcut/swarm/nodes/agent7"
    multi_hop_dest = f"{r1}/swarm/nodes/middle/swarm/nodes/agent9"
    multihop_archive = portable_round_trip(
        multi_hop_source, multi_hop_dest, R1_CLIENT, R1_CLIENT,
        home7, "sess_portable_multihop", work9, llm_stub, "multi-hop transfer",
    )
    portable_actions(multi_hop_dest, R1_CLIENT, home9, work9, multihop_archive, "multihop")
    ok("a portable session crossed the multi-hop route, including the tunnel, attachment and follow-up included")

    # 14. a node that goes away is a warning, not a failure
    os.killpg(os.getpgid(agent8_proc.pid), signal.SIGKILL)
    agent8_proc.wait(timeout=10)
    deadline = time.time() + 30
    saw_warning = False
    while time.time() < deadline:
        code, body, raw = call("GET", f"{r1}/swarm/sessions", R1_CLIENT)
        if code == 200 and body.get("warnings"):
            saw_warning = True
            if not body.get("sessions"):
                fail("one dead node should not blank the whole list")
            break
        time.sleep(0.5)
    if not saw_warning:
        fail("a dead node should surface as a warning beside the results")
    ok("a node that went away became a warning, and the rest survived")

    offline_mount = f"{r2}/swarm/nodes/agent8"
    code, _, raw = call("GET", f"{offline_mount}/coddy/sessions/sess_portable_direct/export?preview=1", R2_CLIENT)
    if code != 502:
        fail(f"an offline mount exported a session instead of failing: {code} {raw[:200]}")
    query = urllib.parse.urlencode({"preview": "1", "cwd": str(work9), "model": STUB_MODEL})
    code, _, raw = call_raw("POST", f"{offline_mount}/coddy/sessions/import?{query}", R2_CLIENT,
                            direct_archive, {"Content-Type": "application/zip", "Accept": "application/json"})
    if code != 502:
        fail(f"an offline mount imported a session instead of failing: {code} {raw[:200]}")
    code, _, raw = call_raw("POST", f"{offline_mount}/coddy/sessions/sess_action_offline/import?action=merge&fresh=1",
                            R2_CLIENT, direct_archive, {"Content-Type": "application/zip"})
    if code != 502 or any((home / "sessions" / "sess_action_offline").exists() for home in tmpdirs):
        fail(f"an offline action reached another node or did not fail: {code} {raw[:200]!r}")
    ok("an offline node failed as that node rather than falling back to local storage")

    print("\nswarm e2e: all checks passed")
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    finally:
        cleanup()
