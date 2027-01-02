#!/usr/bin/env python3
"""Swarm relay/agent e2e: a dual-role relay, two workers, and a dispatching coordinator.

Self-contained, deterministic, offline. It boots real ``coddy serve`` processes
against loopback OpenAI stubs - no external model is ever called:

    client ----> relay "hub" (dual-role: --swarm AND --http=true)
                    |-- worker1  (direct agent, advertises its address)
                    |-- worker2  (tunnel agent, dials out only)
    client ----> coordinator (agent whose model is a scripted stub that
                    calls the swarm_nodes / swarm_dispatch tools)

What it proves, in order:

1.  GET /swarm/info on the swarm port reports agent:true only when the client
    bearer is *also* accepted by the HTTP bearer policy - a swarm-only client
    token, the pairing token, or no auth at all never see agent:true;
2.  the accepted bearer can chat at /v1/responses and read /coddy/sessions on
    the swarm port, and the sessions are the same ones the ordinary HTTP port
    serves (one session manager, two doors);
3.  a swarm-only token, the pairing token and no auth are refused the agent
    API on the swarm port;
4.  a relay booted with --http=false keeps serving no agent API on its swarm
    port (the pre-existing behaviour is unchanged);
5.  the hub relay's own agent is itself the coordinator: driven on the swarm
    port, its swarm_nodes tool lists both workers and swarm_dispatch reaches
    worker1 (direct) and worker2 (tunnel), the actual replies coming back in
    {results:[{node,session_id,text}]} shape;
6.  a connecting agent's swarm_dispatch with relay:<name of
    httpserver.remotes> fans out through the remote relay, and its node-less
    task makes the hub coordinate the workers itself - a genuinely nested
    coordination whose results return to the connecting agent;
7.  swarm_dispatch with background:true returns a task id at once, and when
    the worker's answer completes (held back by the test until then) the
    finished task wakes the original hub session by itself;
8.  worker1 reaches worker2 with swarm_message, and worker2 reads it back
    with swarm_peers and swarm_inbox, the sibling sender authentic;
9.  two-level remote evaluation: a child relay "lower" (KindRelay, --http=false,
    a dedicated join token) chains into the hub with its own leaf agent behind
    it, joined into lower over a tunnel. worker2 and leaf opt in with
    swarm.allow_remote_evals and an explicit HTTP bearer mirrored into
    swarm.join token; each holds a distinct marker.txt in its server workspace.
    The hub's own agent evaluates a read-only script on lower/leaf through
    swarm_dispatch and the answer is compact JSON with the leaf's marker - all
    without a single model call on the target. A code task to worker1, which
    never opted in, comes back with an error;
10. worker1 - an ordinary joined node with no httpserver.remotes at all -
    discovers its peers with swarm_peers: the first join's peer list carries
    worker2 and the child-tier route lower/leaf (kind agent). It then evaluates
    on both through swarm_dispatch with the join selector, over its node lease;
11. leaf is blind upwards: its swarm_peers shows neither worker1 nor worker2,
    and dispatching back at a name it cannot see fails instead of running.

Requires ``build/coddy`` built with ``-tags "http swarm"``. Tests-first harness
for the dual-role relay and the swarm agent tools: it fails (red) against a
binary that does not implement them yet.

Environment:

- ``CODDY_BIN`` - path to the binary (default ``<repo>/build/coddy``).
- ``SWARM_RELAY_PORT_BASE`` - first of the loopback ports (default 21960).
"""

from __future__ import annotations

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
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any

CLIENT_TOKEN = "hub-client-token"      # accepted by BOTH swarm and HTTP bearer policy
SWARM_ONLY_TOKEN = "hub-swarm-only-token"  # a swarm client token the HTTP policy does not know
PAIRING = "pairing-token"
W1_TOKEN = "worker1-own-token"
W2_TOKEN = "worker2-own-token"
COORD_TOKEN = "coordinator-own-token"
LOWER_TOKEN = "lower-dedicated-token"  # the child relay's own client credential and join token
LOWER_PAIRING = "lower-pairing-token"
LEAF_TOKEN = "leaf-own-token"

STUB_MODEL = "stub/model"

# The read-only script every evaluation task runs: it reads the marker file in
# the target server's own workspace, so the answer proves which node ran it.
EVAL_CODE = 'return await tools.call("read",{path:"marker.txt"})'
W2_MARKER = "marker-of-worker2-twolevel"
LEAF_MARKER = "marker-of-leaf-twolevel"


def models_yaml(api_base: str, extra: str = "") -> str:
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
  max_turns: 12
{extra}"""


class OpenAIStub:
    """A scripted OpenAI-compatible endpoint bound to loopback.

    Every real user prompt decides the script by its text: "coordinate" drives
    the swarm_nodes/swarm_dispatch chain (the background variant when the
    prompt says so), "message worker2" the swarm_message turn, "check inbox"
    the swarm_peers/swarm_inbox turns, anything else a plain echo prefixed with
    `prefix` - so the test can tell exactly which prompt reached which node and
    what came back. `scenario` shapes the dispatch chain: "relay" addresses the
    remote relay named hub, everything else stays local. `gate`, when given,
    holds the background worker's answer back until the test opens it.
    """

    def __init__(self, prefix: str = "", scenario: str = "local", gate: threading.Event | None = None) -> None:
        self.prefix = prefix
        self.scenario = scenario
        self.gate = gate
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
                try:
                    messages = json.loads(raw or b"{}").get("messages", [])
                except json.JSONDecodeError:
                    messages = []
                body = outer.answer(messages)
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}/v1"

    @staticmethod
    def user_texts(messages: list[dict[str, Any]]) -> list[str]:
        out = []
        for m in messages:
            if m.get("role") != "user":
                continue
            content = m.get("content")
            if isinstance(content, str):
                out.append(content)
            elif isinstance(content, list):
                out.append(" ".join(p.get("text", "") for p in content if isinstance(p, dict)))
            else:
                out.append(json.dumps(content))
        return out

    def answer(self, messages: list[dict[str, Any]]) -> bytes:
        texts = self.user_texts(messages)
        # Coddy appends its own <turn_context> user row after the prompt, so
        # the prompt is the last user text that is not runtime state.
        real = [t for t in texts if "<turn_context>" not in t]
        last_user = real[-1] if real else (texts[-1] if texts else "")
        content: str
        tool_calls = None
        if any("evaluate upwards" in t for t in real):
            content, tool_calls = self.eval_upwards_script(messages)
        elif any("evaluate peers" in t for t in real):
            content, tool_calls = self.eval_peers_script(messages)
        elif any("evaluate leaf" in t for t in real):
            content, tool_calls = self.eval_leaf_script(messages)
        elif any("message worker2" in t for t in real):
            content, tool_calls = self.messenger_script(messages)
        elif any("check inbox" in t for t in real):
            content, tool_calls = self.inbox_script(messages)
        elif any("coordinate" in t for t in real):
            content, tool_calls = self.dispatch_script(messages, real)
        else:
            # The background gate holds exactly one prompt back, so the test
            # decides when the worker's answer may complete.
            if self.gate is not None and "background-beta-task" in last_user:
                self.gate.wait(30)
            content = f"{self.prefix}: {last_user}"
        message: dict[str, Any] = {"role": "assistant", "content": content}
        if tool_calls:
            message["tool_calls"] = tool_calls
        payload = {
            "id": "chatcmpl-stub", "object": "chat.completion", "created": int(time.time()), "model": STUB_MODEL,
            "choices": [{"index": 0, "message": message, "finish_reason": "tool_calls" if tool_calls else "stop"}],
            "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
        }
        return json.dumps(payload).encode()

    @staticmethod
    def call(name: str, args: dict[str, Any], n: int) -> list[dict[str, Any]]:
        return [{
            "id": f"call_{n}", "type": "function",
            "function": {"name": name, "arguments": json.dumps(args)},
        }]

    @staticmethod
    def tool_contents(messages: list[dict[str, Any]]) -> list[str]:
        out = []
        for m in messages:
            if m.get("role") == "tool":
                c = m.get("content")
                out.append(c if isinstance(c, str) else json.dumps(c))
        return out

    def dispatch_script(self, messages: list[dict[str, Any]], real: list[str]) -> tuple[str, list[dict[str, Any]] | None]:
        contents = self.tool_contents(messages)
        # The wake turn of the background scenario is the one whose user rows
        # carry the wake instruction; there the model reads the output of the
        # finished task before answering.
        woken = any("background task you started" in t for t in real)
        if any("background" in t for t in real) or woken:
            if woken:
                task_id = ""
                try:
                    task_id = json.loads(contents[0])["results"][0].get("task_id", "")
                except (IndexError, KeyError, json.JSONDecodeError):
                    pass
                if len(contents) < 2:
                    return "", self.call("background_output", {"task_id": task_id}, 9)
                return "BGOUT=" + contents[-1], None
            if len(contents) == 0:
                args = {"background": True, "tasks": [{"node": "worker2", "prompt": "background-beta-task"}]}
                return "", self.call("swarm_dispatch", args, 1)
            return "BGTOOL=" + contents[-1], None
        if len(contents) == 0:
            args: dict[str, Any] = {}
            if self.scenario == "relay":
                args["relay"] = "hub"
            return "", self.call("swarm_nodes", args, 1)
        if len(contents) == 1:
            tasks = [
                {"node": "worker1", "prompt": "alpha-task-for-worker1"},
                {"node": "worker2", "prompt": "beta-task-for-worker2"},
            ]
            args = {"tasks": tasks}
            if self.scenario == "relay":
                args["relay"] = "hub"
                # No node: the remote relay itself coordinates this one.
                tasks.append({"prompt": "coordinate the workers remotely"})
            return "", self.call("swarm_dispatch", args, 2)
        return "NODES=" + contents[0] + " DISPATCH=" + contents[-1], None

    def messenger_script(self, messages: list[dict[str, Any]]) -> tuple[str, list[dict[str, Any]] | None]:
        contents = self.tool_contents(messages)
        if len(contents) == 0:
            return "", self.call("swarm_message", {"to": "worker2", "message": "hello-from-worker1"}, 1)
        return "MSGSENT=" + contents[-1], None

    def inbox_script(self, messages: list[dict[str, Any]]) -> tuple[str, list[dict[str, Any]] | None]:
        contents = self.tool_contents(messages)
        if len(contents) == 0:
            return "", self.call("swarm_peers", {}, 1)
        if len(contents) == 1:
            return "", self.call("swarm_inbox", {}, 2)
        return "PEERS=" + contents[0] + " INBOX=" + contents[-1], None

    @staticmethod
    def join_selector(contents: str) -> str:
        """The process-local join selector of the first join swarm_peers reported."""
        try:
            joins = json.loads(contents).get("joins") or []
            return str(joins[0].get("join") or "")
        except (IndexError, json.JSONDecodeError, AttributeError):
            return ""

    def eval_leaf_script(self, messages: list[dict[str, Any]]) -> tuple[str, list[dict[str, Any]] | None]:
        # The hub coordinator evaluates straight through its local relay: one
        # opted-in child-tier target and one target that never opted in.
        contents = self.tool_contents(messages)
        if len(contents) == 0:
            return "", self.call("swarm_dispatch", {"tasks": [
                {"node": "lower/leaf", "code": EVAL_CODE, "timeout_seconds": 30},
                {"node": "worker1", "code": EVAL_CODE, "timeout_seconds": 30},
            ]}, 1)
        return "EVALRES=" + contents[-1], None

    def eval_peers_script(self, messages: list[dict[str, Any]]) -> tuple[str, list[dict[str, Any]] | None]:
        # worker1 discovers its siblings and evaluates over the node lease,
        # with the join selector the peers call just reported.
        contents = self.tool_contents(messages)
        if len(contents) == 0:
            return "", self.call("swarm_peers", {}, 1)
        if len(contents) == 1:
            return "", self.call("swarm_dispatch", {"join": self.join_selector(contents[0]), "tasks": [
                {"node": "worker2", "code": EVAL_CODE, "timeout_seconds": 30},
                {"node": "lower/leaf", "code": EVAL_CODE, "timeout_seconds": 30},
            ]}, 2)
        return "EPEERS=" + contents[0] + " EDISPATCH=" + contents[-1], None

    def eval_upwards_script(self, messages: list[dict[str, Any]]) -> tuple[str, list[dict[str, Any]] | None]:
        # leaf tries to reach back up: names it cannot see must not run.
        contents = self.tool_contents(messages)
        if len(contents) == 0:
            return "", self.call("swarm_peers", {}, 1)
        if len(contents) == 1:
            return "", self.call("swarm_dispatch", {"join": self.join_selector(contents[0]), "tasks": [
                {"node": "worker1", "code": EVAL_CODE, "timeout_seconds": 30},
                {"node": "worker2", "code": EVAL_CODE, "timeout_seconds": 30},
            ]}, 2)
        return "LPEERS=" + contents[0] + " LDISPATCH=" + contents[-1], None

    def close(self) -> None:
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)


stubs: list[OpenAIStub] = []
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
    for s in stubs:
        s.close()


def make_stub(prefix: str = "", scenario: str = "local", gate: threading.Event | None = None) -> OpenAIStub:
    stub = OpenAIStub(prefix, scenario, gate)
    stubs.append(stub)
    return stub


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


def post_responses(base: str, token: str | None, prompt: str) -> tuple[int, str, str]:
    """POST /v1/responses with a plain-string input, the shape swarm_dispatch
    uses per task. Returns (status, raw body, X-Coddy-Session-ID header)."""
    payload = json.dumps({"model": "agent", "stream": False, "input": prompt}).encode()
    req = urllib.request.Request(f"{base}/v1/responses", data=payload, method="POST")
    req.add_header("Content-Type", "application/json")
    req.add_header("Accept", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=120) as resp:
            return resp.status, resp.read().decode("utf-8", errors="replace"), resp.headers.get("X-Coddy-Session-ID", "")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", errors="replace"), e.headers.get("X-Coddy-Session-ID", "") if e.headers else ""


def response_text(raw: str) -> str:
    """The text of a non-streamed /v1/responses body, unescaped; falls back to
    the raw body when the shape is not what it expects."""
    try:
        body = json.loads(raw)
    except json.JSONDecodeError:
        return raw
    parts = []
    for item in body.get("output") or []:
        if isinstance(item, dict) and isinstance(item.get("text"), str):
            parts.append(item["text"])
    return "\n".join(parts) if parts else raw


def parse_framed(text: str, first: str, second: str, where: str) -> tuple[Any, Any]:
    """The stub's final answers frame two tool results as FIRST=<json> SECOND=<json>;
    parse both payloads as JSON so assertions read structure, not substrings."""
    if not text.startswith(first + "=") or f" {second}=" not in text:
        fail(f"{where}: the answer is not the {first}/{second} framing: {text[:300]}")
    first_raw, _, second_raw = text[len(first) + 1:].partition(f" {second}=")
    try:
        return json.loads(first_raw), json.loads(second_raw)
    except json.JSONDecodeError as e:
        fail(f"{where}: framed payloads are not JSON ({e}): {text[:300]}")
    return {}, {}


def check_worker_results(dispatch: Any, where: str) -> dict[str, str]:
    """The dispatch payload must carry worker1's and worker2's own answers, each
    with a session id and no error. Returns their session ids by worker."""
    want = {"worker1": "worker-echo: alpha-task-for-worker1",
            "worker2": "worker-echo: beta-task-for-worker2"}
    results = dispatch.get("results") if isinstance(dispatch, dict) else None
    if not isinstance(results, list):
        fail(f"{where}: the dispatch payload holds no results list: {str(dispatch)[:300]}")
    by_node = {r.get("node"): r for r in results if isinstance(r, dict)}
    sids: dict[str, str] = {}
    for node, echo in want.items():
        r = by_node.get(node)
        if r is None:
            fail(f"{where}: no result for {node}: {results}")
        if r.get("error"):
            fail(f"{where}: {node} came back with an error: {r['error']}")
        if echo not in (r.get("text") or ""):
            fail(f"{where}: {node}'s own answer did not arrive, got: {(r.get('text') or '')[:200]}")
        if not r.get("session_id"):
            fail(f"{where}: {node}'s result carries no session id: {r}")
        sids[node] = r["session_id"]
    if len(set(sids.values())) != 2:
        fail(f"{where}: the two workers share one session id: {sids}")
    return sids


def spawn(args: list[str], env: dict[str, str] | None = None) -> subprocess.Popen:
    proc = subprocess.Popen(args, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True, env=env)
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


def boot(binary: Path, name: str, args: list[str], config: str | None, marker: str | None = None) -> Path:
    home = workdir(f"coddy-relay-e2e-{name}-")
    # New sessions start in the permission mode of <home>/permission-mode.json;
    # bypass is what an unattended e2e needs, and the file is the current
    # mechanism (tools.permission_mode only seeds it as a legacy key).
    (home / "permission-mode.json").write_text(json.dumps({"permissionMode": "bypass"}), encoding="utf-8")
    full = [str(binary), "serve", "--home", str(home)]
    if config is not None:
        cfg = home / "config.yaml"
        cfg.write_text(config, encoding="utf-8")
        full += ["--config", str(cfg)]
    work = workdir(f"coddy-relay-work-{name}-")
    if marker is not None:
        # The marker lands inside the server's own workspace, so a script that
        # reads marker.txt proves which node's workspace it really ran in.
        (work / "marker.txt").write_text(marker, encoding="utf-8")
    # Nothing leaks in from the operator's own setup: the process sees fresh
    # temporary HOME and CODDY_HOME, and --home decides where state goes.
    user_home = workdir(f"coddy-relay-user-{name}-")
    env = dict(os.environ)
    env["HOME"] = str(user_home)
    env["CODDY_HOME"] = str(home)
    spawn(full + ["--cwd", str(work)] + args, env)
    return home


def wait_for_node(relay_swarm: str, name: str) -> None:
    for _ in range(120):
        code, body, _ = call("GET", f"{relay_swarm}/swarm/nodes", CLIENT_TOKEN)
        if code == 200:
            for node in body.get("nodes", []):
                if node.get("name") == name and node.get("online"):
                    return
        time.sleep(0.25)
    fail(f"node {name} never registered into {relay_swarm}")


def main() -> int:
    binary = Path(os.environ.get("CODDY_BIN", str(repo_root() / "build" / "coddy")))
    if not binary.exists():
        fail(f"{binary} not found; build it with: make build TAGS=\"http swarm\"")

    base_port = int(os.environ.get("SWARM_RELAY_PORT_BASE", "21960"))
    p_swarm, p_http, p_w1, p_w2, p_coord, p_legacy, p_lower, p_leaf = (base_port + i for i in range(8))

    print("booting the dual-role relay stand")
    relay_stub = make_stub(prefix="relay-echo", scenario="local")
    worker_gate = threading.Event()
    worker1_stub = make_stub(prefix="worker-echo")
    worker2_stub = make_stub(prefix="worker-echo", gate=worker_gate)
    coord_stub_relay = make_stub(scenario="relay")

    # The dual-role relay: --swarm and the HTTP API in one process. Two swarm
    # client credentials reach it - SWARM_ONLY_TOKEN through swarm.auth_token
    # and CLIENT_TOKEN through --swarm-auth-token - but only CLIENT_TOKEN is
    # also accepted by the HTTP bearer policy, so only it may use the agent
    # API on the swarm port. The relay's own model is the scripted stub: it is
    # the coordinator of the two workers for the nested dispatch test.
    boot(binary, "hub", [
        "--swarm", "--http=true",
        "--swarm-host", "127.0.0.1", "--swarm-port", str(p_swarm),
        "--swarm-auth-token", CLIENT_TOKEN, "--swarm-pairing-token", PAIRING,
        "-H", "127.0.0.1", "-P", str(p_http), "--auth-token", CLIENT_TOKEN,
    ], models_yaml(relay_stub.url, 'swarm:\n  name: "hub"\n  auth_token: "' + SWARM_ONLY_TOKEN + '"\n'))
    relay_swarm = f"http://127.0.0.1:{p_swarm}"
    relay_http = f"http://127.0.0.1:{p_http}"
    wait_ready(f"{relay_swarm}/swarm/info", None)
    wait_ready(f"{relay_http}/v1/models", CLIENT_TOKEN, want=(200, 401))

    # worker1 dials in and advertises its address (direct); worker2 only dials
    # out (tunnel).
    boot(binary, "worker1", [
        "-H", "127.0.0.1", "-P", str(p_w1), "--auth-token", W1_TOKEN,
    ], models_yaml(worker1_stub.url, f"""\
swarm:
  join:
    - url: "http://127.0.0.1:{p_swarm}"
      name: "worker1"
      pairing_token: "{PAIRING}"
      advertise_url: "http://127.0.0.1:{p_w1}"
      token: "{W1_TOKEN}"
"""))
    boot(binary, "worker2", [
        "-H", "127.0.0.1", "-P", str(p_w2), "--auth-token", W2_TOKEN,
    ], models_yaml(worker2_stub.url, f"""\
swarm:
  allow_remote_evals: true
  join:
    - url: "http://127.0.0.1:{p_swarm}"
      name: "worker2"
      pairing_token: "{PAIRING}"
      token: "{W2_TOKEN}"
"""), marker=W2_MARKER)
    wait_ready(f"http://127.0.0.1:{p_w1}/v1/models", W1_TOKEN, want=(200, 401))
    wait_ready(f"http://127.0.0.1:{p_w2}/v1/models", W2_TOKEN, want=(200, 401))
    wait_for_node(relay_swarm, "worker1")
    wait_for_node(relay_swarm, "worker2")
    ok("both workers registered into the dual-role relay")

    # The connecting agent: an ordinary agent whose httpserver.remotes names
    # the relay, so its swarm_dispatch can fan out through it by relay name.
    coord_remotes = f"""\
httpserver:
  remotes:
    - name: "hub"
      url: "http://127.0.0.1:{p_swarm}"
      token: "{CLIENT_TOKEN}"
"""
    boot(binary, "coord-relay", ["-H", "127.0.0.1", "-P", str(p_coord), "--auth-token", COORD_TOKEN],
         models_yaml(coord_stub_relay.url, coord_remotes))
    wait_ready(f"http://127.0.0.1:{p_coord}/v1/models", COORD_TOKEN, want=(200, 401))

    # 1. /swarm/info reports agent:true only for a bearer the HTTP policy accepts.
    for token, label in ((CLIENT_TOKEN, "the shared client bearer"),):
        code, info, raw = call("GET", f"{relay_swarm}/swarm/info", token)
        if code != 200:
            fail(f"/swarm/info with {label}: {code} {raw[:200]}")
        if info.get("agent") is not True:
            fail(f"/swarm/info should report agent:true for {label}: {raw[:200]}")
    for token, label in (
        (SWARM_ONLY_TOKEN, "a swarm-only client token"),
        (PAIRING, "the pairing token"),
        (None, "no credential"),
        ("wrong-token", "a wrong token"),
    ):
        code, info, raw = call("GET", f"{relay_swarm}/swarm/info", token)
        if code != 200:
            fail(f"/swarm/info with {label}: {code} {raw[:200]}")
        if info.get("agent"):
            fail(f"/swarm/info must not report agent:true for {label}: {raw[:200]}")
    ok("GET /swarm/info reports agent:true only for a bearer the HTTP policy accepts")

    # 2. the accepted bearer chats and reads sessions on the swarm port, shared
    #    with the ordinary HTTP port.
    code, raw, sid = post_responses(relay_swarm, CLIENT_TOKEN, "hello over the swarm port")
    if code != 200:
        fail(f"POST /v1/responses on the swarm port: {code} {raw[:300]}")
    if "relay-echo" not in raw:
        fail(f"the swarm-port chat did not reach the relay's own agent: {raw[:300]}")
    if not sid:
        # A session created over the responses API is named by header or body.
        try:
            sid = json.loads(raw).get("session_id", "")
        except json.JSONDecodeError:
            sid = ""
    if not sid:
        fail(f"the swarm-port chat named no session: {raw[:300]}")
    for base, door in ((relay_http, "the ordinary HTTP port"), (relay_swarm, "the swarm port")):
        code, body, raw = call("GET", f"{base}/coddy/sessions", CLIENT_TOKEN)
        if code != 200:
            fail(f"GET /coddy/sessions on {door}: {code} {raw[:200]}")
        ids = [s.get("id") for s in body.get("sessions", [])]
        if sid not in ids:
            fail(f"the session made on the swarm port is not listed on {door}: {ids}")
    # And the other way round: a session made on the HTTP port is listed on the
    # swarm port.
    code, raw, sid_http = post_responses(relay_http, CLIENT_TOKEN, "hello over the http port")
    if code != 200 or not sid_http:
        fail(f"POST /v1/responses on the HTTP port: {code} {raw[:300]}")
    code, body, raw = call("GET", f"{relay_swarm}/coddy/sessions", CLIENT_TOKEN)
    if code != 200 or sid_http not in [s.get("id") for s in body.get("sessions", [])]:
        fail(f"the session made on the HTTP port is not listed on the swarm port: {raw[:300]}")
    ok("the shared bearer chats and lists the same sessions on both ports")

    # 3. everything else is refused the agent API on the swarm port.
    for token, label in (
        (SWARM_ONLY_TOKEN, "the swarm-only client token"),
        (PAIRING, "the pairing token"),
        (None, "no credential"),
    ):
        code, raw, _ = post_responses(relay_swarm, token, "should never run")
        if code != 401:
            fail(f"/v1/responses on the swarm port with {label}: {code}, want 401: {raw[:200]}")
        code, _, raw = call("GET", f"{relay_swarm}/coddy/sessions", token)
        if code != 401:
            fail(f"/coddy/sessions on the swarm port with {label}: {code}, want 401: {raw[:200]}")
    ok("swarm-only, pairing and absent credentials stayed off the agent API")

    # 4. --http=false is unchanged: no agent API on the swarm port at all.
    boot(binary, "legacy", [
        "--swarm", "--http=false",
        "--swarm-host", "127.0.0.1", "--swarm-port", str(p_legacy),
        "--swarm-auth-token", CLIENT_TOKEN, "--swarm-pairing-token", PAIRING,
    ], None)
    legacy = f"http://127.0.0.1:{p_legacy}"
    wait_ready(f"{legacy}/swarm/info", None)
    code, raw, _ = post_responses(legacy, CLIENT_TOKEN, "no agent here")
    if code != 404:
        fail(f"a relay with --http=false answered /v1/responses: {code} {raw[:200]}")
    code, _, raw = call("GET", f"{legacy}/coddy/sessions", CLIENT_TOKEN)
    if code != 404:
        fail(f"a relay with --http=false answered /coddy/sessions: {code} {raw[:200]}")
    code, info, raw = call("GET", f"{legacy}/swarm/info", CLIENT_TOKEN)
    if code != 200 or info.get("agent"):
        fail(f"a relay with --http=false must never report agent:true: {code} {raw[:200]}")
    ok("a relay with --http=false keeps serving no agent API")

    # 5. nested dispatch: the client drives the relay's own agent on the swarm
    #    port, and that agent - the hub itself - discovers its workers and fans
    #    out to them, one direct and one over its tunnel.
    code, raw, _ = post_responses(relay_swarm, CLIENT_TOKEN, "coordinate the workers on alpha and beta")
    if code != 200:
        fail(f"hub coordinator turn: {code} {raw[:400]}")
    text = response_text(raw)
    nodes, dispatch = parse_framed(text, "NODES", "DISPATCH", "hub coordinator")
    listed = {n.get("node"): n for n in nodes.get("nodes", []) if isinstance(n, dict)}
    for worker in ("worker1", "worker2"):
        if worker not in listed or not listed[worker].get("online"):
            fail(f"swarm_nodes did not list {worker} online: {str(nodes)[:300]}")
    check_worker_results(dispatch, "hub coordinator")
    ok("the relay's own agent received both workers' actual results, direct and tunnel")

    # 6. relay dispatch: a connecting agent fans out through the remote relay
    #    named in httpserver.remotes. The task without a node goes to the
    #    remote relay's own agent - and its prompt says "coordinate", so the
    #    hub itself discovers its workers and fans out to them: a genuinely
    #    nested coordination, client -> coord -> hub -> workers and back.
    code, raw, _ = post_responses(f"http://127.0.0.1:{p_coord}", COORD_TOKEN, "coordinate through the relay")
    if code != 200:
        fail(f"coordinator relay dispatch turn: {code} {raw[:400]}")
    text = response_text(raw)
    _, dispatch = parse_framed(text, "NODES", "DISPATCH", "relay dispatch")
    check_worker_results(dispatch, "relay dispatch")
    # The nested coordination: the node-less result is the hub's own coordinator
    # answer, which must itself frame the hub's discovery and dispatch. The
    # workers' echoes are checked inside that nested payload specifically, so a
    # nested trip that never happened cannot pass on the direct answers above.
    results = dispatch.get("results") or []
    nodeless = next((r for r in results if isinstance(r, dict) and r.get("node") not in ("worker1", "worker2")), None)
    if nodeless is None:
        fail(f"the relay dispatch carried no node-less result: {results}")
    if nodeless.get("error"):
        fail(f"the node-less task came back with an error: {nodeless['error']}")
    nested_nodes, nested_dispatch = parse_framed(nodeless.get("text") or "", "NODES", "DISPATCH", "nested hub coordination")
    nested_listed = {n.get("node") for n in nested_nodes.get("nodes", []) if isinstance(n, dict)}
    if not {"worker1", "worker2"} <= nested_listed:
        fail(f"the hub's nested discovery did not list both workers: {str(nested_nodes)[:300]}")
    check_worker_results(nested_dispatch, "nested hub coordination")
    ok("relay dispatch reached both workers, and the remote relay itself coordinated them for the node-less task")

    # 7. background dispatch: swarm_dispatch with background:true returns at
    #    once with a task id, the worker answers only when the test lets it,
    #    and the finished task wakes the original hub session by itself.
    code, raw, hub_sid = post_responses(relay_swarm, CLIENT_TOKEN, "coordinate in the background")
    if code != 200:
        fail(f"hub background dispatch turn: {code} {raw[:400]}")
    text = response_text(raw)
    if not text.startswith("BGTOOL="):
        fail(f"the background dispatch turn did not end after the tool result: {text[:400]}")
    try:
        bg_results = json.loads(text[len("BGTOOL="):]).get("results") or []
    except json.JSONDecodeError as e:
        fail(f"the background dispatch result is not JSON ({e}): {text[:400]}")
    bg = next((r for r in bg_results if isinstance(r, dict) and r.get("node") == "worker2"), None)
    if bg is None or not bg.get("task_id") or bg.get("notify_on_finish") is not True:
        fail(f"the background dispatch did not return a notified task for worker2: {bg_results}")
    if bg.get("text") or bg.get("session_id"):
        fail(f"a backgrounded task must not carry the answer yet: {bg}")
    task_id = bg["task_id"]
    if not hub_sid:
        fail("the background dispatch turn named no session")
    # A second, ordinary chat starts on the hub while the worker is still
    # parked: the wake must land in the original session, never in this one.
    code, raw, other_sid = post_responses(relay_swarm, CLIENT_TOKEN, "a plain unrelated chat")
    if code != 200 or "relay-echo" not in raw:
        fail(f"the plain chat on the hub: {code} {raw[:300]}")
    if not other_sid or other_sid == hub_sid:
        fail(f"the plain chat did not open a session of its own: {other_sid!r} vs {hub_sid!r}")
    # The worker is still parked at the gate. Open it: the answer completes,
    # the task ends, and the hub session must wake on its own.
    worker_gate.set()
    deadline = time.time() + 60
    woke = False
    last_raw = ""
    while time.time() < deadline:
        code, page, last_raw = call("GET", f"{relay_swarm}/coddy/sessions/{hub_sid}/messages?limit=20", CLIENT_TOKEN)
        if code == 200:
            msgs = page.get("messages") or []
            # The persisted wake is a user row whose background_wake.tasks
            # names the very task the dispatch returned - not just any wake.
            wake_at = next((i for i, m in enumerate(msgs)
                            if m.get("role") == "user"
                            and any(t.get("id") == task_id for t in (m.get("background_wake") or {}).get("tasks", []))), -1)
            if wake_at >= 0:
                later = msgs[wake_at:]
                if any(m.get("role") == "assistant" and "worker-echo: background-beta-task" in json.dumps(m) for m in later):
                    woke = True
                    break
        time.sleep(0.5)
    if not woke:
        fail(f"no stored background wake for task {task_id} with the worker's answer in the hub session: {last_raw[:500]}")
    # The unrelated chat stays untouched: no wake row, none of the output.
    code, page, raw = call("GET", f"{relay_swarm}/coddy/sessions/{other_sid}/messages?limit=20", CLIENT_TOKEN)
    if code != 200:
        fail(f"reading the plain chat's transcript: {code} {raw[:200]}")
    for m in page.get("messages") or []:
        if m.get("background_wake"):
            fail(f"the wake leaked into the unrelated chat: {m}")
    if "worker-echo: background-beta-task" in json.dumps(page) or "background task you started" in json.dumps(page):
        fail("the background task's output leaked into the unrelated chat")
    ok("the background task woke the original hub session, output read and answered")

    # 8. sibling messaging: worker1 sends worker2 a message, worker2 lists its
    #    peers and reads its inbox - the sender is the authentic sibling.
    w1 = f"http://127.0.0.1:{p_w1}"
    w2 = f"http://127.0.0.1:{p_w2}"
    code, raw, _ = post_responses(w1, W1_TOKEN, "message worker2 with a greeting")
    if code != 200:
        fail(f"worker1 messaging turn: {code} {raw[:400]}")
    if "MSGSENT=" not in response_text(raw):
        fail(f"worker1 never sent the message: {response_text(raw)[:400]}")
    code, raw, _ = post_responses(w2, W2_TOKEN, "check inbox")
    if code != 200:
        fail(f"worker2 inbox turn: {code} {raw[:400]}")
    text = response_text(raw)
    peers, inbox = parse_framed(text, "PEERS", "INBOX", "worker2 inbox")
    # Peers come grouped by join (one entry per parent relay); flatten them.
    peer_names = {p.get("name")
                  for j in peers.get("joins", []) if isinstance(j, dict)
                  for p in j.get("peers", []) if isinstance(p, dict)}
    if not peer_names:
        peer_names = {p.get("name") for p in peers.get("peers", []) if isinstance(p, dict)}
    if "worker1" not in peer_names:
        fail(f"worker2 does not see worker1 among its peers: {str(peers)[:300]}")
    # Sender and text must match in one and the same inbox object, so a sender
    # list mentioning worker1 for other reasons cannot pass the check.
    messages = inbox.get("messages") if isinstance(inbox, dict) else None
    if not isinstance(messages, list):
        fail(f"the inbox payload holds no messages list: {str(inbox)[:300]}")
    if not any(isinstance(m, dict) and m.get("from") == "worker1" and "hello-from-worker1" in (m.get("message") or "")
               for m in messages):
        fail(f"no message from worker1 carrying its text in the inbox: {messages}")
    ok("worker2 read worker1's message in its inbox, the sibling sender authentic")

    # The second tier: a child relay chained into the hub, and a leaf agent
    # visible only through it. lower is --http=false and joins the hub as a
    # relay with a dedicated token; leaf only ever dials out into lower.
    leaf_stub = make_stub(prefix="leaf-echo")
    boot(binary, "lower", [
        "--swarm", "--http=false",
        "--swarm-host", "127.0.0.1", "--swarm-port", str(p_lower),
        "--swarm-auth-token", LOWER_TOKEN, "--swarm-pairing-token", LOWER_PAIRING,
    ], f"""\
swarm:
  name: "lower"
  auth_token: "{LOWER_TOKEN}"
  join:
    - url: "http://127.0.0.1:{p_swarm}"
      name: "lower"
      pairing_token: "{PAIRING}"
      advertise_url: "http://127.0.0.1:{p_lower}"
      token: "{LOWER_TOKEN}"
""")
    lower_swarm = f"http://127.0.0.1:{p_lower}"
    wait_ready(f"{lower_swarm}/swarm/info", None)
    wait_for_node(relay_swarm, "lower")
    boot(binary, "leaf", [
        "-H", "127.0.0.1", "-P", str(p_leaf), "--auth-token", LEAF_TOKEN,
    ], models_yaml(leaf_stub.url, f"""\
swarm:
  allow_remote_evals: true
  join:
    - url: "http://127.0.0.1:{p_lower}"
      name: "leaf"
      pairing_token: "{LOWER_PAIRING}"
      token: "{LEAF_TOKEN}"
"""), marker=LEAF_MARKER)
    leaf_http = f"http://127.0.0.1:{p_leaf}"
    wait_ready(f"{leaf_http}/v1/models", LEAF_TOKEN, want=(200, 401))
    for _ in range(120):
        code, body, _ = call("GET", f"{lower_swarm}/swarm/nodes", LOWER_TOKEN)
        if code == 200 and any(n.get("name") == "leaf" and n.get("online") for n in body.get("nodes", [])):
            break
        time.sleep(0.25)
    else:
        fail("leaf never registered into the lower relay")
    ok("the lower relay chained into the hub and leaf joined only into lower over a tunnel")

    # 9. the hub coordinator evaluates a read-only script two tiers down, and
    #    a target that never opted in refuses. No model runs on any target.
    w1_calls, w2_calls, leaf_calls = (len(worker1_stub.requests), len(worker2_stub.requests), len(leaf_stub.requests))
    code, raw, _ = post_responses(relay_swarm, CLIENT_TOKEN, "evaluate leaf and worker1 markers")
    if code != 200:
        fail(f"hub evaluation turn: {code} {raw[:400]}")
    text = response_text(raw)
    if not text.startswith("EVALRES="):
        fail(f"the evaluation turn did not end after the dispatch result: {text[:400]}")
    try:
        eval_results = json.loads(text[len("EVALRES="):]).get("results") or []
    except json.JSONDecodeError as e:
        fail(f"the evaluation result is not JSON ({e}): {text[:400]}")
    by_node = {r.get("node"): r for r in eval_results if isinstance(r, dict)}
    leaf_res = by_node.get("lower/leaf")
    if leaf_res is None:
        fail(f"no result for lower/leaf: {eval_results}")
    if leaf_res.get("error"):
        fail(f"lower/leaf evaluation errored: {leaf_res['error']}")
    leaf_text = leaf_res.get("text") or ""
    try:
        leaf_value = json.loads(leaf_text)
    except json.JSONDecodeError:
        leaf_value = None
        fail(f"lower/leaf did not return compact JSON text: {leaf_text[:300]}")
    if leaf_res.get("session_id"):
        fail(f"a code task must not carry a session id: {leaf_res}")
    if LEAF_MARKER not in json.dumps(leaf_value) and LEAF_MARKER not in leaf_text:
        fail(f"the leaf marker is not in the evaluation result: {leaf_text[:300]}")
    if W2_MARKER in leaf_text:
        fail("the leaf evaluation read worker2's marker instead of its own")
    w1_res = by_node.get("worker1")
    if w1_res is None:
        fail(f"no result for the opted-out worker1: {eval_results}")
    if not w1_res.get("error"):
        fail(f"worker1 never opted in, its evaluation must error: {w1_res}")
    if w1_res.get("text"):
        fail(f"a refused evaluation must not return text: {w1_res}")
    if (len(worker1_stub.requests), len(worker2_stub.requests), len(leaf_stub.requests)) != (w1_calls, w2_calls, leaf_calls):
        fail("an evaluation task called a model on a target node")
    ok("the hub evaluated the leaf script two tiers down; the opted-out worker1 refused; no model ran on targets")

    # 10. worker1, an ordinary joined node with no remotes at all, discovers
    #     worker2 and the child-tier route lower/leaf through swarm_peers and
    #     evaluates both over its own node lease.
    w2_calls, leaf_calls = len(worker2_stub.requests), len(leaf_stub.requests)
    code, raw, _ = post_responses(w1, W1_TOKEN, "evaluate peers worker2 and lower/leaf")
    if code != 200:
        fail(f"worker1 peer evaluation turn: {code} {raw[:400]}")
    text = response_text(raw)
    peers, dispatch = parse_framed(text, "EPEERS", "EDISPATCH", "worker1 peer evaluation")
    joins = peers.get("joins") if isinstance(peers, dict) else None
    if not isinstance(joins, list) or not joins:
        fail(f"worker1's peers payload holds no joins: {str(peers)[:300]}")
    join0 = joins[0]
    if not join0.get("join"):
        fail(f"the first join carries no selector: {join0}")
    peer_entries = {p.get("name"): p for p in join0.get("peers", []) if isinstance(p, dict)}
    leaf_route = peer_entries.get("lower/leaf")
    if leaf_route is None or leaf_route.get("kind") != "agent":
        fail(f"worker1 does not see lower/leaf as an agent route: {sorted(peer_entries)}")
    if "worker2" not in peer_entries:
        fail(f"worker1 does not see worker2 among its peers: {sorted(peer_entries)}")
    results = dispatch.get("results") if isinstance(dispatch, dict) else None
    if not isinstance(results, list):
        fail(f"the join dispatch payload holds no results list: {str(dispatch)[:300]}")
    by_node = {r.get("node"): r for r in results if isinstance(r, dict)}
    for node, marker in (("worker2", W2_MARKER), ("lower/leaf", LEAF_MARKER)):
        r = by_node.get(node)
        if r is None:
            fail(f"worker1's join dispatch has no result for {node}: {results}")
        if r.get("error"):
            fail(f"worker1's evaluation on {node} errored: {r['error']}")
        try:
            value = json.loads(r.get("text") or "")
        except json.JSONDecodeError:
            fail(f"worker1's result for {node} is not compact JSON text: {(r.get('text') or '')[:300]}")
        if marker not in json.dumps(value) and marker not in (r.get("text") or ""):
            fail(f"worker1's evaluation on {node} did not read its marker: {(r.get('text') or '')[:300]}")
        if r.get("session_id"):
            fail(f"a code task must not carry a session id: {r}")
    # Each marker proves its own workspace: worker2's answer must not carry
    # the leaf marker and vice versa.
    if LEAF_MARKER in (by_node["worker2"].get("text") or "") or W2_MARKER in (by_node["lower/leaf"].get("text") or ""):
        fail("the markers crossed workspaces in the join dispatch")
    if len(worker2_stub.requests) != w2_calls or len(leaf_stub.requests) != leaf_calls:
        fail("a peer evaluation called a model on a target node")
    ok("worker1 discovered the child-tier route in swarm_peers and evaluated both siblings over its lease")

    # 11. leaf is blind upwards: it sees neither worker1 nor worker2, and
    #     dispatching at those names fails instead of running.
    w1_calls, w2_calls = len(worker1_stub.requests), len(worker2_stub.requests)
    code, raw, _ = post_responses(leaf_http, LEAF_TOKEN, "evaluate upwards worker1 worker2")
    if code != 200:
        fail(f"leaf upwards turn: {code} {raw[:400]}")
    text = response_text(raw)
    peers, dispatch = parse_framed(text, "LPEERS", "LDISPATCH", "leaf upwards")
    upward = {p.get("name")
              for j in (peers.get("joins") or []) if isinstance(j, dict)
              for p in j.get("peers", []) if isinstance(p, dict)}
    upward |= {p.get("name") for p in peers.get("peers", []) if isinstance(p, dict)} if isinstance(peers, dict) else set()
    if "worker1" in upward or "worker2" in upward:
        fail(f"leaf must not see the upper tier, yet sees: {sorted(upward)}")
    results = dispatch.get("results") if isinstance(dispatch, dict) else []
    if not isinstance(results, list) or not results:
        # A wholesale refusal of the call is a correct outcome too, but the
        # framed payload must then not look like a success at all.
        if W1_TOKEN in str(dispatch) or W2_MARKER in str(dispatch):
            fail(f"leaf's upward dispatch produced output: {str(dispatch)[:300]}")
    for r in results:
        if not isinstance(r, dict):
            continue
        if not r.get("error"):
            fail(f"leaf dispatched back at {r.get('node')!r} without an error: {r}")
        if r.get("text"):
            fail(f"leaf's refused dispatch returned text: {r}")
    if len(worker1_stub.requests) != w1_calls or len(worker2_stub.requests) != w2_calls:
        fail("leaf's upward dispatch ran a model on an upper node")
    ok("leaf sees nothing of the upper tier and cannot dispatch back at it")

    print("\nswarm relay/agent e2e: all checks passed")
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    finally:
        cleanup()
