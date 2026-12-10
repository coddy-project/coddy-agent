#!/usr/bin/env python3
"""Exercise the session_goal tool over HTTP with a local scripted model.

Requires an HTTP-enabled CODDY_BIN (default build/coddy) and either
CODDY_TGFAKE_BIN or the pinned tgfake module already in the Go cache. No
provider or network is needed. KEEP=1 retains the stand and its logs.
"""

from __future__ import annotations

import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SESSION = "http-e2e-session-goal"
OBJECTIVE = "document the --model flag"


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def rule(match: str, action: str, answer: str, **args: str) -> dict:
    return {"match": match, "tool": {"name": "session_goal", "arguments": {"action": action, **args}}, "answer": answer}


def wait_ready(url: str, proc: subprocess.Popen, log: Path) -> None:
    for _ in range(120):
        if proc.poll() is not None:
            raise RuntimeError(f"process exited {proc.returncode}; log: {log}")
        try:
            with urllib.request.urlopen(url, timeout=1):
                return
        except (urllib.error.URLError, OSError):
            time.sleep(0.25)
    raise RuntimeError(f"server did not become ready: {url}; log: {log}")


def post_turn(base: str, prompt: str) -> None:
    body = json.dumps({"model": "agent", "input": prompt, "stream": True}).encode()
    req = urllib.request.Request(base + "/v1/responses", data=body, headers={
        "Content-Type": "application/json", "X-Coddy-Session-ID": SESSION,
    })
    with urllib.request.urlopen(req, timeout=120) as resp:
        stream = resp.read().decode("utf-8")
    if "[DONE]" not in stream:
        raise AssertionError(f"incomplete response stream: {stream}")


def get_json(url: str) -> dict:
    with urllib.request.urlopen(url, timeout=10) as resp:
        return json.load(resp)


def wait_goal(base: str, status: str | None) -> dict | None:
    url = f"{base}/coddy/sessions/{SESSION}/goal"
    deadline = time.monotonic() + 60
    payload = None
    while time.monotonic() < deadline:
        payload = get_json(url)
        goal = payload.get("goal")
        if (status is None and goal is None) or (isinstance(goal, dict) and goal.get("status") == status):
            return goal
        time.sleep(0.1)
    raise AssertionError(f"goal did not reach {status!r}: {payload}")


def check_calls(home: Path) -> None:
    calls = []
    for args_file in (home / "sessions" / SESSION / "tool_calls").glob("*/args.json"):
        meta_file = args_file.with_name("meta.json")
        if not meta_file.is_file():
            continue
        meta = json.loads(meta_file.read_text(encoding="utf-8"))
        if "session_goal" not in json.dumps(meta):
            continue
        calls.append(json.loads(args_file.read_text(encoding="utf-8")))
    for expected in [
        {"action": "set", "objective": OBJECTIVE, "model": "stub/judge", "reasoning": "high"},
        {"action": "pause"},
        {"action": "resume", "model": "stub/worker", "reasoning": "low"},
        {"action": "show"},
        {"action": "clear"},
    ]:
        if not any(all(call.get(k) == v for k, v in expected.items()) for call in calls):
            raise AssertionError(f"missing persisted session_goal call {expected}; found {calls}")


def main() -> int:
    tmp = Path(tempfile.mkdtemp(prefix="coddy-http-goal-"))
    procs: list[subprocess.Popen] = []
    logs = []
    keep = os.environ.get("KEEP") == "1"
    try:
        home, work = tmp / "home", tmp / "work"
        home.mkdir()
        work.mkdir()
        env = os.environ.copy()
        env.setdefault("GOPATH", str(Path.home() / "go"))
        env.update({"HOME": str(home), "CODDY_HOME": str(home), "NO_PROXY": "*", "no_proxy": "*"})
        for key in ("HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", "CODDY_CONFIG"):
            env.pop(key, None)
        tgfake = os.environ.get("CODDY_TGFAKE_BIN")
        if not tgfake:
            tgfake = str(tmp / "tgfake")
            subprocess.run(["go", "build", "-o", tgfake, "github.com/EvilFreelancer/tgfake/cmd/tgfake"], cwd=ROOT, env=env, check=True)
        model_port, port = free_port(), free_port()
        script = tmp / "rules.json"
        script.write_text(json.dumps([
            {"match": "Is the objective achieved?", "answer": json.dumps({"verdict": "met", "reason": "e2e done", "checklist": []})},
            rule("[Goal set]", "pause", "Goal paused."),
            rule("[Goal resumed]", "show", "Goal inspected."),
            rule("manage the test goal", "set", "Goal set.", objective=OBJECTIVE, model="stub/judge", reasoning="high"),
            rule("resume the test goal", "resume", "Goal resumed.", model="stub/worker", reasoning="low"),
            rule("clear the test goal", "clear", "Goal cleared."),
        ]), encoding="utf-8")
        config = home / "config.yaml"
        config.write_text(f'''providers:
  - name: stub
    type: openai
    api_base: "http://127.0.0.1:{model_port}/v1"
    api_key: "sk-stub"
models:
  - model: stub/worker
    max_context_tokens: 131072
    reasoning_levels: [low, high]
  - model: stub/judge
    max_context_tokens: 131072
    reasoning_levels: [low, high]
agent:
  model: stub/worker
supervisor:
  verify: false
httpserver:
  enable: true
logger:
  level: debug
  format: text
  outputs: [file]
  file: {json.dumps(str(home / 'coddy.log'))}
''', encoding="utf-8")
        (home / "permission-mode.json").write_text(json.dumps({"permissionMode": "bypass"}), encoding="utf-8")
        model_log = tmp / "tgfake.log"
        logs.append(model_log.open("w", encoding="utf-8"))
        procs.append(subprocess.Popen([tgfake, "--addr", f"127.0.0.1:{model_port}", "--llm", "--llm-model", "worker", "--llm-strip-tag", "turn_context", "--llm-script", str(script)], stdout=logs[-1], stderr=subprocess.STDOUT, env=env))
        wait_ready(f"http://127.0.0.1:{model_port}/v1/models", procs[-1], model_log)
        coddy = os.environ.get("CODDY_BIN", str(ROOT / "build" / "coddy"))
        coddy_log = tmp / "serve.log"
        logs.append(coddy_log.open("w", encoding="utf-8"))
        procs.append(subprocess.Popen([coddy, "serve", "--config", str(config), "--home", str(home), "--cwd", str(work), "-H", "127.0.0.1", "-P", str(port)], stdout=logs[-1], stderr=subprocess.STDOUT, env=env))
        base = f"http://127.0.0.1:{port}"
        wait_ready(base + "/v1/models", procs[-1], coddy_log)

        post_turn(base, "manage the test goal")
        goal = wait_goal(base, "paused")
        assert goal is not None
        assert (goal.get("objective"), goal.get("model"), goal.get("reasoning")) == (OBJECTIVE, "stub/judge", "high"), goal
        post_turn(base, "resume the test goal")
        goal = wait_goal(base, "complete")
        assert goal is not None
        assert (goal.get("objective"), goal.get("model"), goal.get("reasoning")) == (OBJECTIVE, "stub/worker", "low"), goal
        check = goal.get("lastCheck") or goal.get("last_check") or {}
        assert (check.get("verdict"), check.get("reason")) == ("met", "e2e done"), goal
        post_turn(base, "clear the test goal")
        wait_goal(base, None)
        check_calls(home)
        print("PASS http_e2e_session_goal")
        return 0
    finally:
        for proc in reversed(procs):
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
        for log in logs:
            log.close()
        if keep:
            print(f"stand retained at {tmp}")
        else:
            shutil.rmtree(tmp)


if __name__ == "__main__":
    sys.exit(main())
