#!/usr/bin/env python3
import argparse
import base64
import hashlib
import secrets
import http.client
import http.server
import json
import os
from pathlib import Path
import subprocess
import threading

from support import free_port, http_req, make_home, read_chunked, start_cli, stop_proc, wait_for


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', default='bin/aicat-cli-e2e')
    parser.add_argument('--output')
    opts = parser.parse_args()
    root, home = make_home(opts.output, 'mcp-e2e-')
    port = free_port()
    cfg = home / 'aicat.yaml'
    cfg.write_text(
        f'# preserve-mcp-fixture\nfutureSetting: keep\nextensions:\n  traffic:\n    enabled: true\n'
        f'  codex:\n    defaultModel: netcat/chat\nroomDefaults:\n  agent: codex\n'
        f'traffic:\n  recording: true\n  maxBodyBytes: 64\n  maxTotalBodyBytes: 4096\n'
        f'gateway:\n  addr: 127.0.0.1:{port}\n  bufferedBodyLimit: 256\n'
    )
    installer = Path(opts.binary).resolve().with_name('install-plugin-e2e')
    subprocess.run(['node', '-e', '''
        const { installCodex, startWithCodex } = require(process.argv[1]);
        const [, , root, home, installer] = process.argv;
        const exec = require('node:util').promisify(require('node:child_process').execFile);
        startWithCodex(root, env => exec(installer, [home, 'codex'], {env}),
                       async () => {}, installCodex(root));
    ''', str(Path(__file__).resolve().parent / 'fixtures/codex-launcher.cjs'),
        str(root), str(home), str(installer)], check=True)
    seen = []
    release_stream = threading.Event()
    image_png = base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNg+M8AAAICAQB7CYF4AAAAAElFTkSuQmCC')

    sunburst = 'gpt-image-2.6-sunburst'
    flare = 'gpt-image-2.6-flare'
    image_requests = []

    class Upstream(http.server.BaseHTTPRequestHandler):
        def do_POST(self):
            body = read_chunked(self.rfile, self.headers)
            seen.append({'path': self.path, 'body': body, 'label': self.headers.get('X-Fixture')})
            if self.path == '/v1/images/generations':
                args = json.loads(body)
                assert self.headers['Authorization'] == 'Bearer fixture-image-key'
                image_requests.append(args['model'])
                assert args['n'] == 1 and args['output_format'] == 'png'
                data = image_png if args['prompt'] == '画一只猫' else b'invalid PNG'
                body = json.dumps({'data': [{'b64_json': base64.b64encode(data).decode()}]}).encode()
            self.send_response(200)
            self.send_header('Content-Type', 'application/octet-stream')
            self.send_header('Content-Length', str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self):
            if self.path != '/events':
                return self.do_POST()
            self.send_response(200)
            self.send_header('Content-Type', 'text/event-stream')
            self.send_header('Connection', 'close')
            self.end_headers()
            self.wfile.write(b'data: first\n\n')
            self.wfile.flush()
            if release_stream.wait(5):
                self.wfile.write(b'data: last\n\n')
                self.wfile.flush()
            self.close_connection = True

        def log_message(self, *_):
            pass

    upstream = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Upstream)
    upstream.daemon_threads = True
    threading.Thread(target=upstream.serve_forever, daemon=True).start()
    base = f'http://127.0.0.1:{upstream.server_port}/v1'
    cfg.write_text(cfg.read_text() + f'providers:\n  - id: netcat\n    name: netcat\n    baseUrl: {base}\n    credential: netcat\n    disabled: [gpt-image-2]\n')
    original_config = cfg.read_bytes()
    for directory in ('state', 'credentials'):
        (home / directory).mkdir(mode=0o700, exist_ok=True)
    (home / 'credentials/providers.json').write_text(json.dumps({'netcat': {'baseUrl': base, 'key': 'fixture-image-key'}}))
    (home / 'state/provider-models.json').write_text(json.dumps({'netcat': {
        'models': [{'id': mid} for mid in ['chat', 'text-embedding-3-large', 'gpt-image-2', flare, sunburst]],
    }}))
    binary = str(Path(opts.binary).resolve())
    env = dict(os.environ, AICAT_E2E_BACKGROUND='1')
    report = {
        'passed': False,
        'scope': 'CLI proxy + bounded traffic + MCP; no native windows or real credentials',
        'checks': [],
        'binary': binary,
        'binarySHA256': hashlib.sha256(Path(binary).read_bytes()).hexdigest(),
        'command': ['python3', 'e2e/mcp.py', '--binary', binary],
    }
    process = None
    token = ''
    rpc_id = 0
    session_id = ''
    log = (root / 'app.log').open('w')

    def check(label, condition):
        assert condition, label
        report['checks'].append(label)

    def request(method, target, body=None, headers=None):
        status, _, data = http_req('127.0.0.1', port, target, method=method, body=body, headers=headers)
        return status, data

    def rpc(method, params=None, extra=None, authorized=True):
        nonlocal rpc_id, session_id
        rpc_id += 1
        headers = {'Content-Type': 'application/json', 'Accept': 'application/json, text/event-stream', **(extra or {})}
        if authorized:
            headers['Authorization'] = 'Bearer ' + token
        if session_id and method != 'initialize' and 'Mcp-Session-Id' not in headers:
            headers['Mcp-Session-Id'] = session_id
        status, resp_headers, data = http_req('127.0.0.1', port, '/mcp', method='POST', body=json.dumps({'jsonrpc': '2.0', 'id': rpc_id, 'method': method, 'params': params or {}}), headers=headers)
        if sid := resp_headers.get('Mcp-Session-Id') or resp_headers.get('mcp-session-id'):
            session_id = sid
        with (root / 'mcp.ndjson').open('a') as transcript:
            transcript.write(json.dumps({'method': method, 'status': status, 'response': data.decode()}) + '\n')
        return status, json.loads(data) if status == 200 else data.decode()

    def tool(name, arguments, extra=None):
        code, result = rpc('tools/call', {'name': name, 'arguments': arguments}, extra=extra)
        assert code == 200 and 'error' not in result and not result['result'].get('isError'), result
        payload = result['result']
        return payload['structuredContent'] if 'structuredContent' in payload else json.loads(payload['content'][0]['text'])

    def stop():
        nonlocal process
        if process and process.poll() is None:
            check('CLI exits cleanly', stop_proc(process) == 0)
        process = None

    try:
        process = start_cli(binary, home, log, env=env)
        report['pid'] = process.pid
        wait_for(lambda: process.poll() is None and (home / 'credentials/mcp-token').exists() and request('GET', '/api/traffic')[0] == 200, 12)
        token = (home / 'credentials/mcp-token').read_text().strip()
        code, initialized = rpc('initialize', {'protocolVersion': '2025-06-18', 'capabilities': {}, 'clientInfo': {'name': 'mcp-e2e', 'version': '1'}})
        check('MCP initializes with the supported protocol', code == 200 and initialized['result']['protocolVersion'] == '2025-06-18')
        code, tools = rpc('tools/list')
        names = {value['name'] for value in tools['result']['tools']}
        check('traffic, Room messaging, image retrieval and schedule MCP tools are advertised', names == {
            'images_generate', 'images_models_list', 'traffic_list', 'traffic_get', 'traffic_body', 'rooms_list', 'rooms_get', 'messages_send', 'messages_get_media', 'messages_relay_direct',
            'schedules_set', 'schedules_list', 'schedules_delete', 'rooms_models_list', 'rooms_model_set',
        })
        check('rooms_list returns an empty items array without configured message channels', tool('rooms_list', {}) == {'items': []})
        room_id = secrets.token_hex(16)
        room_dir = home / 'rooms' / room_id
        room_dir.mkdir(parents=True)
        import sqlite3
        with sqlite3.connect(home / 'state/rooms.db') as conn:
            conn.execute("INSERT INTO channel_accounts(channel_id, account_id) VALUES ('image-test','bot')")
            conn.execute(
                'INSERT INTO rooms (room_id, channel_id, account_id, conversation, registered) VALUES (?, ?, ?, ?, 1)',
                (room_id, 'image-test', 'bot', 'room'),
            )
        headers = {'X-Aicat-Room': room_id, 'X-Aicat-Channel': 'image-test', 'X-Aicat-Account-Id': 'bot'}
        check('only enabled GPT Image models are advertised with Sunburst first',
              tool('images_models_list', {}) == {'items': [sunburst, flare]})
        check('the local chat API lists only chat models',
              [m['id'] for m in json.loads(request('GET', '/v1/models')[1])['data']] == ['netcat/chat'])
        check('Room models exclude image and embedding models',
              [m['model'] for m in tool('rooms_models_list', {}, headers)['items']] == ['netcat/chat'])
        for rejected in ['chat', 'gpt-image-2', 'gpt-image-missing', 'another/' + flare]:
            _, result = rpc('tools/call', {'name': 'images_generate', 'arguments': {'prompt': '画一只猫', 'model': rejected}}, extra=headers)
            check(f'blocked {rejected} before contacting the provider', result['result']['isError'] and not image_requests)
        draw = {'name': 'images_generate', 'arguments': {'prompt': '画一只猫'}}
        _, missing = rpc('tools/call', draw)
        check('generation requires current Room context before contacting the provider',
              missing['result']['isError'] and not any(row['path'] == '/v1/images/generations' for row in seen))
        _, generated = rpc('tools/call', draw, extra=headers)
        generated_path = generated['result']['structuredContent']['path']
        check('default generation requested Sunburst', image_requests == [sunburst] and
              generated['result']['structuredContent']['model'] == sunburst)
        check('generation returns a Room-relative PNG with the original provider bytes',
              Path(generated_path).parent == Path('output') and (room_dir / generated_path).read_bytes() == image_png)
        _, invalid = rpc('tools/call', {'name': 'images_generate', 'arguments': {'prompt': 'damaged'}}, extra=headers)
        check('invalid image response leaves no partial file',
              invalid['result']['isError'] and list((room_dir/'output').iterdir()) == [room_dir/generated_path])
        _, fast = rpc('tools/call', {'name': 'images_generate', 'arguments': {'prompt': '画一只猫', 'model': flare}},
                      extra={**headers, 'X-Aicat-Username': 'other-alias'})
        output = fast['result']['structuredContent']
        check('explicit Flare sends exactly one request and saves a second PNG in the Room',
              image_requests == [sunburst, sunburst, flare] and output['model'] == flare and
              Path(output['path']).parent == Path('output') and output['path'] != generated_path and
              all((room_dir / path).read_bytes() == image_png for path in (output['path'], generated_path)))
        check('MCP without token is rejected', rpc('tools/list', authorized=False)[0] == 401)
        check('MCP with browser Origin is rejected', rpc('tools/list', extra={'Origin': 'http://localhost'})[0] == 403)
        body = bytes(range(256)) * 8
        code, returned = request('POST', f'http://127.0.0.1:{upstream.server_port}/echo', body, {'Content-Type': 'application/octet-stream', 'X-Fixture': 'unchanged'})
        check('proxy forwards full binary body unchanged despite capture limit', code == 200 and returned == body and seen[-1]['body'] == body and seen[-1]['label'] == 'unchanged')
        page = wait_for(lambda: (value if (value := tool('traffic_list', {'limit': 20}))['items'] else None), 12)
        echo = next(value for value in page['items'] if value['url'].endswith('/echo'))
        record = wait_for(lambda: (value if (value := tool('traffic_get', {'id': echo['id']}))['state'] == 'completed' else None), 12)
        captured = tool('traffic_body', {'id': record['requestReceived']['body']['id']})
        check('MCP reads bounded body prefix without changing transit bytes', base64.b64decode(captured['data']) == body[:64] and captured['info']['captured'] == 64 and captured['info']['observed'] == len(body) and captured['info']['state'] == 'truncated' and not captured['returnedTruncated'])
        _, invalid = rpc('tools/call', {'name': 'traffic_list', 'arguments': {'limit': 201}})
        check('traffic tool rejects invalid limit', 'error' in invalid or invalid.get('result', {}).get('isError'))
        for target in ['/mcp', '/api/traffic']:
            code, value = request('POST', f'http://127.0.0.1:{upstream.server_port}{target}', b'upstream-route')
            check(f'upstream {target} is not intercepted as control API', code == 200 and value == b'upstream-route' and seen[-1]['path'] == target)
        c = http.client.HTTPConnection('127.0.0.1', port, timeout=3)
        c.request('GET', f'http://127.0.0.1:{upstream.server_port}/events')
        response = c.getresponse()
        check('SSE reaches client before upstream completes', response.read(len(b'data: first\n\n')) == b'data: first\n\n' and not release_stream.is_set())
        release_stream.set()
        check('SSE completes without modifying content', response.read() == b'data: last\n\n')
        c.close()
        stop()
        check('ordinary config bytes are preserved', cfg.read_bytes() == original_config)
        report['passed'] = True
    finally:
        release_stream.set()
        stop()
        upstream.shutdown()
        upstream.server_close()
        log.close()
        (root / 'go-dependencies.txt').write_bytes(subprocess.check_output(['go', 'version', '-m', binary]))
        report['livePid'] = None if process is None else process.pid
        (root / 'report.json').write_text(json.dumps(report, ensure_ascii=False, indent=2))
        print(json.dumps({'passed': report['passed'], 'checks': len(report['checks']), 'report': str(root / 'report.json')}, ensure_ascii=False))


if __name__ == '__main__':
    main()
