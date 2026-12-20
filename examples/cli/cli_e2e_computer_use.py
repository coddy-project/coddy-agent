#!/usr/bin/env python3
"""Linux: drive direct and scripted desktop clicks from the TUI, --remote and a swarm tunnel.

Build with TAGS="cli http swarm computeruse". Requires Xvfb, xauth, xev and the
usual CLI test requirements. No user desktop, API key or external model.
"""

import base64
import json
import os
import secrets
import select
import struct
import subprocess
import tempfile
import time
import urllib.request
from contextlib import ExitStack
from pathlib import Path

import pexpect
import pyte

from cli_e2e_mcp_servers import Model, serve, texts_of, tool_results, wait_for
from cli_e2e_remote import free_port, wait_models
from cli_tui_driver import coddy_bin

PROMPT = "check desktop routing"
DONE = "DESKTOPROUTEOK"
BINARY = str(Path(coddy_bin()).resolve())


class DesktopModel(Model):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        stream = bool(body.get('stream'))
        messages = body.get('messages', [])
        if not body.get('tools') or not any(PROMPT in texts_of(m) for m in messages if m['role'] == 'user'):
            return self.answer('Ready.', stream)
        names = {t['function']['name'] for t in body['tools']}
        tool = self.server.tool
        if not {'computer_use', tool} <= names:
            return self.answer('DESKTOP_MISSING', stream)
        result = tool_results(body).get(tool)
        if result is None:
            args = {'action': 'click', 'x': 90, 'y': 80}
            if tool == 'run_evals_tool':
                # A different first frame makes forwarding the wrong image observable.
                args = {'computer_use': True, 'max_actions': 2, 'code': (
                    'const crop = await computer.zoom(0, 0, 120, 100); '
                    'if (crop.width !== 120 || crop.height !== 100) throw Error("bad crop"); '
                    'return await computer.click(90, 80);')}

            call = {'index': 0, 'id': 'click1', 'type': 'function',
                    'function': {'name': tool, 'arguments': json.dumps(args)}}
            data = (self.chunk({'role': 'assistant', 'tool_calls': [call]}, None)
                    + self.chunk({}, 'tool_calls') + 'data: [DONE]\n\n')
            return self.reply(200, 'text/event-stream', data.encode())
        images = [p['image_url']['url'] for m in messages if isinstance(m.get('content'), list)
                  for p in m['content'] if p.get('type') == 'image_url']
        self.server.result = (result, images)
        return self.answer(DONE, stream)


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def launch(stack, args, **kwargs):
    proc = subprocess.Popen(args, **kwargs)
    stack.callback(stop, proc)
    return proc


def desktop(stack, root, name, width):
    home = root / name
    home.mkdir()
    log = home / 'events'
    # Never inherit DISPLAY, the host session bus, config, proxy or credentials.
    env = dict(PATH=os.environ['PATH'], HOME=str(home), CODDY_HOME=str(home),
               TERM='xterm-256color', LANG='C.UTF-8', XDG_SESSION_TYPE='x11')
    auth = home / '.Xauthority'
    auth.touch(mode=0o600)
    cookie = secrets.token_hex(16)

    def authorize(display):
        subprocess.run(['xauth', '-f', str(auth), 'add', display, '.', cookie], env=env, check=True)

    # Xvfb reads the cookie at startup, before -displayfd reports the number.
    authorize(':0')
    read_fd, write_fd = os.pipe()
    with os.fdopen(read_fd, 'rb') as reader, os.fdopen(write_fd, 'wb') as writer:
        xvfb = launch(stack, ['Xvfb', '-auth', str(auth), '-displayfd', str(write_fd), '-screen', '0',
                              f'{width}x480x24', '-nolisten', 'tcp', '-noreset'],
                      pass_fds=(write_fd,), env=env)
        writer.close()
        if not select.select([reader], [], [], 10)[0]:
            raise TimeoutError('Xvfb startup timed out')
        number = reader.readline().strip()
        if not number.isdigit() or xvfb.poll() is not None:
            raise RuntimeError('Xvfb failed')
        env['DISPLAY'] = ':' + number.decode()
    authorize(env['DISPLAY'])
    with log.open('wb') as output:
        watcher = launch(stack, ['stdbuf', '-oL', 'xev', '-geometry', '300x220+0+0',
                                 '-bw', '0', '-event', 'button', '-event', 'expose'],
                         env=env, stdout=output)
    deadline = time.monotonic() + 10
    while 'Expose event' not in log.read_text():
        if watcher.poll() is not None or time.monotonic() >= deadline:
            raise RuntimeError('xev failed to map')
        time.sleep(0.05)
    return env


def run(route, tool, scaled=False):
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
        root = Path(tmp)
        model = serve(DesktopModel)
        stack.callback(model.server_close)
        stack.callback(model.shutdown)
        model.tool = tool
        model.result = None
        config = f'''providers:
  - name: stub
    type: openai
    api_base: http://127.0.0.1:{model.server_port}/v1
    api_key: sk-test
models:
  - model: stub/demo
    multimodal: true
    max_context_tokens: 64000
agent:
  model: stub/demo
computer_use:
  enable: true
'''
        if scaled:
            config += '  screenshot:\n    resolution: 320x240\n'
        # The node exceeds the former 1600 px cap: original must not shrink it.
        widths = {'client': 640, 'node': 1920, 'relay': 960}
        hosts = ['client'] if route == 'local' else ['client', 'node']
        if route == 'swarm':
            hosts.append('relay')
        envs = {h: desktop(stack, root, h, widths[h]) for h in hosts}
        for host in hosts:
            (root / host / 'config.yaml').write_text(config)
            (root / host / 'permission-mode.json').write_text('{"permissionMode":"ask"}')
        args = ['cli', '--plain', '--theme', 'dark']
        token, relay_token, pairing = (secrets.token_urlsafe(24) for _ in range(3))
        if route == 'swarm':
            port = free_port()
            relay = f'http://127.0.0.1:{port}'
            launch(stack, [BINARY, 'serve', '--swarm', '--http=false', '--swarm-host', '127.0.0.1',
                           '--swarm-port', str(port), '--swarm-auth-token', relay_token,
                           '--swarm-pairing-token', pairing], env=envs['relay'], cwd=tmp)
            (root / 'node/config.yaml').write_text(config + f'''swarm:
  join:
    - url: {relay}
      name: desktop
      pairing_token: {pairing}
      token: {token}
''')
        if route != 'local':
            port = free_port()
            base = f'http://127.0.0.1:{port}'
            launch(stack, [BINARY, 'serve', '-H', '127.0.0.1', '-P', str(port), '--auth-token', token],
                   env=envs['node'], cwd=tmp)
            wait_models(base, token)
            if route == 'swarm':
                req = urllib.request.Request(relay + '/swarm/nodes', headers={'Authorization': 'Bearer ' + relay_token})
                deadline = time.monotonic() + 30
                while time.monotonic() < deadline:
                    with urllib.request.urlopen(req, timeout=3) as response:
                        nodes = json.load(response).get('nodes', [])
                    if any(n['name'] == 'desktop' and n.get('online') and n['transport'] == 'tunnel' for n in nodes):
                        break
                    time.sleep(0.1)
                else:
                    raise AssertionError('desktop tunnel did not register')
                base, token = relay + '/swarm/nodes/desktop', relay_token
                wait_models(base, token)
            args += ['--remote', base, '--remote-token', token]
        child = pexpect.spawn(BINARY, args, cwd=tmp, env=envs['client'], dimensions=(38, 140))
        stack.callback(child.close, force=True)
        screen = pyte.Screen(140, 38)
        screen.stream = pyte.ByteStream(screen)
        wait_for(screen, child, lambda s: 'coddy v' in s, 'startup')
        child.send(PROMPT.encode() + b"\r")
        wait_for(screen, child, lambda s: 'Permission required' in s, 'desktop approval')
        for host in hosts:
            assert 'ButtonPress' not in (root / host / 'events').read_text(), 'input before approval'
        child.send(b'\r')
        wait_for(screen, child, lambda s: DONE in s, 'tool result')
        target = 'client' if route == 'local' else 'node'
        for host in hosts:
            events = (root / host / 'events').read_text()
            for kind in ('ButtonPress', 'ButtonRelease'):
                assert events.count(kind + ' event') == int(host == target), (host, events)
            if host == target:
                point = 'root:(181,161)' if scaled else 'root:(90,80)'
                assert events.count(point) == 2, events
        result, images = model.result
        kind = 'jpeg' if scaled else 'png'
        assert len(images) == 1 and images[0].startswith(f'data:image/{kind};base64,'), result
        data = base64.b64decode(images[0].split(',', 1)[1], validate=True)
        # Inspect the actual attachment independently of the reported metadata.
        if scaled:
            assert data.startswith(b'\xff\xd8') and data.endswith(b'\xff\xd9')
            height, width = struct.unpack_from('>HH', data, data.index(b'\xff\xc0') + 5)
            assert (width, height) == (320, 240), (width, height)
        else:
            assert data.startswith(b'\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR')
            width, height = struct.unpack_from('>II', data, 16)
            assert (width, height) == (widths[target], 480), (width, height)
        metadata = json.loads(result)
        assert (metadata['action'], metadata['x'], metadata['y']) == ('click', 90, 80), result
        print(f'{route} {tool}: approved click on {target}, model received {kind} {width}x{height}', flush=True)


if __name__ == '__main__':
    for case in ('local', 'remote', 'swarm'):
        for method in ('computer_use', 'run_evals_tool'):
            run(case, method)
    run('local', 'computer_use', scaled=True)
