import argparse
import base64
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import threading
import time
import urllib.error
import urllib.request

from support import free_port, start_cli, stop_proc, wait_for

ROOT = Path(__file__).resolve().parents[1]
CHANNEL = 'fixture.runtime'


def filesystem_path(path):
    if os.name != 'nt':
        return path
    absolute = os.path.abspath(path)
    if absolute.startswith(('\\\\?\\', '\\\\.\\')):
        return Path(absolute)
    if absolute.startswith('\\\\'):
        return Path('\\\\?\\UNC\\' + absolute[2:])
    return Path('\\\\?\\' + absolute)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--installer', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    output = args.output.resolve()
    root = filesystem_path(output)
    root.mkdir(parents=True, exist_ok=False)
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
        stop_proc(proc, timeout=15)
        proc = None
        wait_for(lambda: not control_file.exists(), 30, 0.1)
        assert not list((home / 'state').rglob('host.lock'))

    def start():
        nonlocal proc
        proc = start_cli(args.binary.resolve(), app_home, log)
        wait_for(lambda: json.load(opener.open(f'http://127.0.0.1:{port}/api/traffic', timeout=1)), 30, 0.1)
        return wait_for(lambda: json.loads(control_file.read_text()), 30, 0.1)

    def send(control, value):
        request = urllib.request.Request(
            f'http://127.0.0.1:{control["port"]}', json.dumps(value).encode(),
            {'Content-Type': 'application/json', 'Authorization': control['token']},
        )
        return json.load(opener.open(request, timeout=10))

    try:
        port = free_port()
        (home / 'aicat.yaml').write_text(
            json.dumps({'gateway': {'addr': f'127.0.0.1:{port}'}, 'roomDefaults': {'automatic': False}, 'systemProxy': {'enabled': False}}),
            encoding='utf-8',
        )
        package = {
            'name': '@fixture/runtime', 'version': '1.0.0', 'type': 'module',
            'aicat': {'api': 3, 'id': CHANNEL, 'entry': 'index.mjs', 'capabilities': {'send': True}, 'fields': [], 'identityFields': []},
        }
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
            for name, data in {
                'package.json': json.dumps(package).encode(),
                'index.mjs': entry.encode(),
                'control.cjs': filesystem_path(ROOT / 'e2e/fixtures/channel-control.cjs').read_bytes(),
            }.items():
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
        message = {'msgid': 'runtime-1', 'from': 'peer', 'roomid': 'runtime-room', 'msgtime': int(time.time() * 1000),
                   'msgtype': 'text', 'text': {'content': 'Windows 运行资源验证'}, 'room_type': 'direct'}
        send(control, {'presentation': {'roomid': 'runtime-room', 'name': '运行资源', 'kind': 'direct'}, 'messages': [message]})
        files = list((home / 'rooms').glob('*/context/messages.log'))
        assert len(files) == 1
        room = files[0].parent.parent
        assert json.loads(files[0].read_text(encoding='utf-8').strip())['text'] == message['text']
        report['checks'].append('production CLI starts its bundled channel host and persists a Room and presentation')
        image = base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/l1kAAAAASUVORK5CYII=')
        attachment = send(control, {'prepare': base64.b64encode(image).decode()})
        image_message = {**message, 'msgid': 'runtime-image', 'msgtype': 'image', 'image': {'path': 'image.png', 'md5sum': hashlib.md5(image).hexdigest()}}
        image_message.pop('text')
        send(control, {'messages': [image_message]})
        assert (room / 'attachments' / hashlib.md5(image).hexdigest() / 'image.png').read_bytes() == image
        report['checks'].append('regular image is copied and persisted through the production attachment path')
        directory = filesystem_path(Path(attachment['directory']))
        (directory / 'invalid').mkdir()
        bad_names = ['invalid', '../outside']
        if os.name != 'nt':
            (directory / 'link').symlink_to(directory / 'image.png')
            os.mkfifo(directory / 'pipe')
            bad_names += ['link', 'pipe']
        for name in bad_names:
            invalid = {**image_message, 'msgid': 'invalid-' + name, 'image': {**image_message['image'], 'path': name}}
            try:
                send(control, {'messages': [invalid]})
                raise AssertionError('invalid attachment accepted: ' + name)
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
                stop_proc(proc, check_zero=False)
        if server:
            server.shutdown()
        log.close()
        (root / 'report.json').write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding='utf-8')
        print(json.dumps(report, ensure_ascii=False, indent=2))


if __name__ == '__main__':
    main()
