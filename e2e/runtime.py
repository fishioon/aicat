"""Production-entry acceptance: package install, bundled Bun, Room persistence,
attachment rejection and clean shutdown/restart. Uses only local fixtures.
"""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import tarfile
import threading
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = Path(__file__).resolve().parents[1]
CHANNEL = 'fixture.runtime'


def filesystem_path(path):
    """Use extended-length paths for Python's own Windows file operations."""
    if os.name != 'nt':
        return path
    absolute = os.path.abspath(path)
    if absolute.startswith(('\\\\?\\', '\\\\.\\')):
        return Path(absolute)
    if absolute.startswith('\\\\'):
        return Path('\\\\?\\UNC\\' + absolute[2:])
    return Path('\\\\?\\' + absolute)


def wait(fn, timeout=30):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        try:
            result = fn()
            if result:
                return result
        except (OSError, ValueError):
            pass
        time.sleep(0.1)
    raise AssertionError('Timed out: ' + repr(fn))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--installer', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    output = args.output.resolve()
    root = filesystem_path(output)
    root.mkdir(parents=True, exist_ok=False)
    # Pass an ordinary path to AiCat and its installer, just as a user would.
    app_home = output / '测试 home'
    home = filesystem_path(app_home)
    home.mkdir()
    report = {'passed': False, 'platform': os.name, 'checks': [], 'binarySHA256': hashlib.sha256(filesystem_path(args.binary).read_bytes()).hexdigest()}
    proc = None
    server = None
    log = (root / 'app.log').open('w', encoding='utf-8')
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    control_file = home / 'state' / CHANNEL / 'fixture-control.json'

    def stop():
        nonlocal proc
        if proc is None:
            return
        proc.send_signal(signal.CTRL_BREAK_EVENT if os.name == 'nt' else signal.SIGTERM)
        assert proc.wait(timeout=15) == 0
        proc = None
        wait(lambda: not control_file.exists())
        assert not list((home / 'state').rglob('host.lock'))

    def start():
        nonlocal proc
        proc = subprocess.Popen([str(args.binary.resolve()), 'serve', '--home', str(app_home)], stdout=log, stderr=log,
                                creationflags=subprocess.CREATE_NEW_PROCESS_GROUP if os.name == 'nt' else 0)
        wait(lambda: json.load(opener.open(f'http://127.0.0.1:{port}/api/traffic', timeout=1)))
        return wait(lambda: json.loads(control_file.read_text()))

    def send(control, value):
        request = urllib.request.Request(f'http://127.0.0.1:{control["port"]}', json.dumps(value).encode(),
                                         {'Content-Type': 'application/json', 'Authorization': control['token']})
        return json.load(opener.open(request, timeout=10))

    try:
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        (home / 'aicat.yaml').write_text(json.dumps({'gateway': {'addr': f'127.0.0.1:{port}'},
            'roomDefaults': {'automatic': False}, 'systemProxy': {'enabled': False}}), encoding='utf-8')
        package = {'name': '@fixture/runtime', 'version': '1.0.0', 'type': 'module', 'aicat': {
            'api': 3, 'id': CHANNEL, 'entry': 'index.mjs', 'capabilities': {'send': True}, 'fields': [], 'identityFields': []}}
        entry = """import {fixtureChannel} from './control.cjs';
import fs from 'node:fs';import path from 'node:path';
export function createChannel(api){return fixtureChannel(api,{
open(){return {}},
async receive(query){
 if(query.prepare){fs.writeFileSync(path.join(api.attachmentDirectory,'image.png'),Buffer.from(query.prepare,'base64'));return {directory:api.attachmentDirectory};}
 if(query.presentation)await api.updateRoom(query.presentation);
 if(query.messages)await api.publish(query.messages);
 return {};
},send(){return {confirmation:'fixture'}}});}
"""
        archive = io.BytesIO()
        with tarfile.open(fileobj=archive, mode='w:gz') as tar:
            for name, data in {'package.json': json.dumps(package).encode(), 'index.mjs': entry.encode(),
                               'control.cjs': filesystem_path(ROOT / 'e2e/fixtures/channel-control.cjs').read_bytes()}.items():
                info = tarfile.TarInfo('package/' + name)
                info.size = len(data)
                tar.addfile(info, io.BytesIO(data))

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(200)
                self.end_headers()
                self.wfile.write(archive.getvalue())

            def log_message(self, *_):
                pass

        server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        installed = subprocess.run([str(args.installer.resolve()), str(app_home), f'http://127.0.0.1:{server.server_port}/channel.tgz'],
                                   capture_output=True, text=True, timeout=120)
        (root / 'install.log').write_text(installed.stdout + installed.stderr, encoding='utf-8')
        assert installed.returncode == 0, installed.stderr
        report['checks'].append('source package installs through the real Store and bundled Bun into a Unicode/spaced Home')
        control = start()
        message = {'msgid': 'runtime-1', 'from': 'peer', 'roomid': 'runtime-room', 'msgtime': int(time.time()*1000),
                   'msgtype': 'text', 'text': {'content': 'Windows 运行资源验证'}, 'room_type': 'direct'}
        send(control, {'presentation': {'roomid': 'runtime-room', 'name': '运行资源', 'kind': 'direct'}, 'messages': [message]})
        files = list((home / 'rooms').glob('*/context/messages.log'))
        assert len(files) == 1
        room = files[0].parent.parent
        assert json.loads(files[0].read_text(encoding='utf-8').strip())['text'] == message['text']
        report['checks'].append('production CLI starts its bundled channel host and persists a Room and presentation')
        import base64
        image = base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/l1kAAAAASUVORK5CYII=')
        attachment = send(control, {'prepare': base64.b64encode(image).decode()})
        image_message = {**message, 'msgid': 'runtime-image', 'msgtype': 'image', 'image': {
            'path': 'image.png', 'md5sum': hashlib.md5(image).hexdigest()}}
        image_message.pop('text')
        send(control, {'messages': [image_message]})
        assert (room / 'attachments' / hashlib.md5(image).hexdigest() / 'image.png').read_bytes() == image
        report['checks'].append('regular image is copied and persisted through the production attachment path')
        directory = filesystem_path(Path(attachment['directory']))
        (directory / 'invalid').mkdir()
        for name in ['invalid', '../outside']:
            invalid = {**image_message, 'msgid': 'invalid-' + name, 'image': {**image_message['image'], 'path': name}}
            try:
                send(control, {'messages': [invalid]})
                raise AssertionError('invalid attachment accepted: ' + name)
            except urllib.error.HTTPError as error:
                assert error.code == 500
        if os.name != 'nt':
            (directory / 'link').symlink_to(directory / 'image.png')
            os.mkfifo(directory / 'pipe')
            for name in ['link', 'pipe']:
                invalid = {**image_message, 'msgid': name, 'image': {**image_message['image'], 'path': name}}
                try:
                    send(control, {'messages': [invalid]})
                    raise AssertionError('special file accepted: ' + name)
                except urllib.error.HTTPError as error:
                    assert error.code == 500
        report['checks'].append('directories and traversal are rejected; Unix also rejects symlinks and FIFOs without hanging')
        stop()
        control = start()
        assert len(files[0].read_text(encoding='utf-8').splitlines()) == 2
        send(control, {'messages': [{**message, 'msgid': 'runtime-2'}]})
        assert len(files[0].read_text(encoding='utf-8').splitlines()) == 3
        stop()
        report['checks'].append('clean shutdown closes Bun; restart preserves data and receives new messages')
        report['passed'] = True
    finally:
        if proc and proc.poll() is None:
            try:
                stop()
            except Exception:
                if proc is not None and proc.poll() is None:
                    proc.kill()
                    proc.wait()
        if server:
            server.shutdown()
        log.close()
        (root / 'report.json').write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding='utf-8')
        print(json.dumps(report, ensure_ascii=False, indent=2))


if __name__ == '__main__':
    main()
