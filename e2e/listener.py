#!/usr/bin/env python3
import argparse
import hashlib
import http.client
import http.server
import json
import os
from pathlib import Path
import re
import ssl
import subprocess
import threading

from support import Fixture, free_port, http_req, make_home, start_cli, stop_proc, wait_for


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', default='bin/aicat-listener-e2e')
    parser.add_argument('--output')
    parser.add_argument('--transport-only', action='store_true')
    opts = parser.parse_args()
    if not opts.transport_only:
        parser.error('UI listener scenarios moved to desktop.cjs; use --transport-only for CLI transport')
    root, home = make_home(opts.output, 'listener-e2e-')
    binary = Path(opts.binary).resolve()
    report = {
        'passed': False,
        'checks': [],
        'binary': str(binary),
        'binarySHA256': hashlib.sha256(binary.read_bytes()).hexdigest(),
        'replay': f'python3 e2e/listener.py --binary {binary} --transport-only',
        'buildCommand': 'go build -race -tags e2e -o bin/aicat-listener-e2e ./cmd/aicat',
        'artifacts': str(root),
        'renderMode': 'transport-only',
    }
    (root / 'go-version.txt').write_bytes(subprocess.check_output(['go', 'version', '-m', str(binary)]))
    endpoint = {'host': '127.0.0.1', 'port': free_port(), 'bind': '127.0.0.1'}
    cfg = home / 'aicat.yaml'
    cfg.write_text(
        f'traffic:\n  recording: true\nextensions:\n  traffic:\n    enabled: true\n'
        f'ui:\n  language: zh-Hans\n  theme: light\ngateway:\n  addr: 127.0.0.1:{endpoint["port"]}\n'
        f'  interceptHosts: [localhost]\n# listener-fixture-preserve\n'
    )
    env = dict(os.environ, AICAT_E2E_ROOT=str(root / 'root.pem'), GODEBUG='x509usefallbackroots=1')
    env.pop('MYGO_AUTOMATION', None)
    log = (root / 'app.log').open('w')
    proc = None
    tls_server = None
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Fixture)
    server.daemon_threads = True
    threading.Thread(target=server.serve_forever, daemon=True).start()

    def api(path='/api/traffic'):
        status, _, data = http_req(endpoint['host'], endpoint['port'], path, timeout=3)
        return status, data

    def records():
        code, data = api()
        assert code == 200, (code, data)
        return json.loads(data)['items']

    def launch():
        nonlocal proc
        log_offset = (root / 'app.log').stat().st_size
        proc = start_cli(binary, home, log, env=env)
        wait_for(lambda: proc.poll() is None and api()[0] == 200, 15)
        wait_for(lambda: 'aicat ready at' in (root / 'app.log').read_text()[log_offset:], 15)

    def send(path):
        code, _, data = http_req(
            endpoint['host'], endpoint['port'],
            f'http://127.0.0.1:{server.server_port}{path}',
            method='POST', body=b'listener-fixture', headers={'Content-Type': 'text/plain'}, timeout=4,
        )
        assert code == 200, (code, data)
        return wait_for(lambda: next((r for r in records() if r['url'].endswith(path) and r['state'] == 'completed'), None))

    def send_tls(path):
        trust = ssl.create_default_context(cafile=str(home / 'ca' / 'mitmproxy-ca-cert.pem'))
        conn = http.client.HTTPSConnection(endpoint['host'], endpoint['port'], context=trust, timeout=7)
        conn.set_tunnel('localhost', tls_server.server_port)
        conn.connect()
        assert conn.sock.getpeercert(binary_form=True) != ssl.PEM_cert_to_DER_cert((root / 'leaf.pem').read_text())
        conn.request('POST', path, b'tls-listener-fixture')
        res = conn.getresponse()
        data = res.read()
        conn.close()
        assert res.status == 200, (res.status, data)
        record = wait_for(lambda: next((r for r in records() if r['url'].endswith(path) and r['state'] == 'completed'), None))
        assert not record.get('tunnel')

    try:
        def openssl(*args):
            subprocess.run(['openssl', *args], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        (root / 'root.cnf').write_text('[req]\ndistinguished_name=dn\nx509_extensions=v3_ca\nprompt=no\n[dn]\nCN=AICat Listener E2E Root\n[v3_ca]\nbasicConstraints=critical,CA:true\nkeyUsage=critical,keyCertSign,cRLSign\nsubjectKeyIdentifier=hash\n')
        openssl('req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', str(root / 'root.key'), '-out', str(root / 'root.pem'), '-days', '2', '-config', str(root / 'root.cnf'))
        openssl('req', '-newkey', 'rsa:2048', '-nodes', '-keyout', str(root / 'leaf.key'), '-out', str(root / 'leaf.csr'), '-subj', '/CN=localhost')
        (root / 'leaf.ext').write_text('subjectAltName=DNS:localhost,IP:127.0.0.1\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\n')
        openssl('x509', '-req', '-in', str(root / 'leaf.csr'), '-CA', str(root / 'root.pem'), '-CAkey', str(root / 'root.key'), '-CAcreateserial', '-out', str(root / 'leaf.pem'), '-days', '2', '-extfile', str(root / 'leaf.ext'))
        tls_server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Fixture)
        tls_server.daemon_threads = True
        tls_context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls_context.load_cert_chain(root / 'leaf.pem', root / 'leaf.key')
        tls_server.socket = tls_context.wrap_socket(tls_server.socket, server_side=True)
        threading.Thread(target=tls_server.serve_forever, daemon=True).start()
        ca = None
        for bind in ('127.0.0.1', '0.0.0.0', '::1'):
            port = free_port()
            address = f'[{bind}]:{port}' if ':' in bind else f'{bind}:{port}'
            cfg.write_text(re.sub(r'^(\s+addr:).+$', lambda m: m.group(1) + ' ' + json.dumps(address), cfg.read_text(), flags=re.M))
            endpoint.update(bind=bind, host='127.0.0.1' if bind == '0.0.0.0' else bind, port=port)
            launch()
            send('/http-transport')
            send_tls('/tls-transport')
            current = (home / 'ca' / 'mitmproxy-ca-cert.pem').read_bytes()
            if ca is None:
                ca = current
            assert ca == current
            stop_proc(proc)
            proc = None
        report['checks'].append('CLI startup and real HTTP/TLS MITM on loopback, wildcard and IPv6; CA preserved across process restarts; no native display claim')
        report['passed'] = True
    except Exception as err:
        report['error'] = repr(err)
        raise
    finally:
        stop_proc(proc, check_zero=False)
        server.shutdown()
        server.server_close()
        if tls_server:
            tls_server.shutdown()
            tls_server.server_close()
        log.close()
        (root / 'report.json').write_text(json.dumps(report, ensure_ascii=False, indent=2))
        print(json.dumps(report, ensure_ascii=False, indent=2))


if __name__ == '__main__':
    main()
