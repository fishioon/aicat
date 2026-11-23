import argparse
import hashlib
import http.client
import http.server
import json
import shlex
import socket
import subprocess
import tempfile
import threading
from pathlib import Path

from support import wait_for


class Upstream(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        data = ('upstream ' + self.path).encode()
        self.send_response(200)
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    options = parser.parse_args()
    binary = options.binary.resolve()
    options.output.mkdir(parents=True, exist_ok=True)
    run = Path(tempfile.mkdtemp(prefix='run-', dir=options.output.resolve()))
    home = run / 'home'
    home.mkdir()
    public = run / 'public'
    assets = public / 'report-a7f3' / 'assets'
    assets.mkdir(parents=True)
    html = b'<link rel="stylesheet" href="assets/report.css"><h1>Published report</h1>'
    css = b'h1 { color: teal; }'
    (assets.parent / 'index.html').write_bytes(html)
    (assets / 'report.css').write_bytes(css)
    (run / 'outside.txt').write_text('outside fixture')
    (assets / 'outside.txt').symlink_to('../../../outside.txt')

    with socket.socket() as reserve:
        reserve.bind(('127.0.0.1', 0))
        port = reserve.getsockname()[1]
    upstream = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Upstream)
    threading.Thread(target=upstream.serve_forever, daemon=True).start()

    report = {
        'passed': False,
        'binary_sha256': hashlib.sha256(binary.read_bytes()).hexdigest(),
        'listener': f'127.0.0.1:{port}',
        'replay': shlex.join(['python3', 'e2e/public-files.py', '--binary', str(binary), '--output', str(options.output)]),
        'checks': [],
    }

    def request(target, host='ai.cat', method='GET', headers=None):
        conn = http.client.HTTPConnection('127.0.0.1', port, timeout=4)
        try:
            conn.request(method, target, headers={'Host': host, **(headers or {})})
            response = conn.getresponse()
            return response.status, response.headers, response.read()
        finally:
            conn.close()

    def launch(publishing, log):
        config = f'gateway:\n  addr: 127.0.0.1:{port}\n'
        if publishing:
            config += f'  publicFiles:\n    directory: {json.dumps(str(public))}\n'
        (home / 'aicat.yaml').write_text(config)
        return subprocess.Popen([str(binary), 'serve', '--home', str(home)], stdout=log, stderr=log)

    def stop(process):
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=8)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()

    def ready():
        return 'aicat ready at' in (home / 'logs' / 'aicat.log').read_text() and request('/api/traffic')[0] == 200

    item = '/public/report-a7f3/'
    asset = item + 'assets/report.css'
    process = None
    try:
        with (run / 'enabled.log').open('w') as log:
            process = launch(True, log)
            wait_for(ready)
            status, headers, body = request(item)
            assert (status, body) == (200, html)
            assert headers['Content-Security-Policy'] == 'sandbox allow-scripts allow-downloads'
            assert request(item + 'index.html')[::2] == (200, html)
            assert request(asset, 'AI.CAT:9981')[::2] == (200, css)
            assert request('http://ai.cat' + asset)[::2] == (200, css)
            assert request(asset, headers={'Origin': 'null'})[1]['Access-Control-Allow-Origin'] == '*'
            assert request(item[:-1] + '?v=1')[1]['Location'] == item + '?v=1'
            assert request(asset, method='HEAD')[::2] == (200, b'')
            assert request(asset, headers={'Range': 'bytes=0-1'})[::2] == (206, css[:2])
            report['checks'].append('ai.cat serves an HTML report and nested asset over the same HTTP listener, with HEAD and Range')

            assert request('/public/')[0] == 404
            assert request(item + 'assets/')[0] == 404
            assert request('/public/%2e%2e/outside.txt')[0] == 404
            assert request(item + 'assets/outside.txt')[0] == 404
            assert request(item, method='POST')[0] == 405
            assert request(item, 'webox.tiny.yun')[0] == 403
            assert request(item, f'127.0.0.1:{port}')[0] == 404
            report['checks'].append('published paths stay inside the configured directory and require the reserved host')

            assert request('ai.cat:443', method='CONNECT')[0] == 407
            target = f'http://127.0.0.1:{upstream.server_port}{asset}'
            assert request(target, f'127.0.0.1:{upstream.server_port}')[::2] == (200, ('upstream ' + asset).encode())
            assert request('/api/traffic', f'127.0.0.1:{port}')[0] == 200
            assert request('http://ai.cat/api/traffic', headers={'Origin': 'https://elsewhere.invalid'})[0] == 403
            assert request('/mcp', method='POST')[0] == 401
            report['checks'].append('foreign /public/ still forwards and local API/MCP authorization still applies')
            stop(process)

        with (run / 'disabled.log').open('w') as log:
            process = launch(False, log)
            wait_for(ready)
            assert request(item)[0] == 404
            report['checks'].append('static publication is disabled without gateway.publicFiles')
        report['passed'] = True
    except Exception as error:
        report['error'] = repr(error)
        raise
    finally:
        if process is not None:
            stop(process)
        upstream.shutdown()
        upstream.server_close()
        result = run / 'report.json'
        result.write_text(json.dumps(report, indent=2) + '\n')
        print(result)


if __name__ == '__main__':
    main()
