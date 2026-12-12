import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser(description='Build a portable Windows desktop and CLI bundle')
    parser.add_argument('--arch', choices=['amd64', 'arm64'], default='amd64')
    parser.add_argument('--skip-frontend', action='store_true', help='reuse the frontend built earlier in this run')
    args = parser.parse_args()
    out = ROOT / 'build' / ('windows-' + args.arch)
    out.mkdir(parents=True, exist_ok=True)
    report = {'passed': False, 'target': 'windows/' + args.arch, 'invocation': sys.argv, 'commands': []}
    host_env = {k: v for k, v in os.environ.items() if k not in ('GOOS', 'GOARCH', 'CGO_ENABLED')}

    def run(command, env=host_env):
        command = [str(x) for x in command]
        report['commands'].append(command)
        print(subprocess.list2cmdline(command), flush=True)
        with (out / 'build.log').open('a', encoding='utf-8') as log:
            log.write(subprocess.list2cmdline(command) + '\n')
            log.flush()
            subprocess.run(command, cwd=ROOT, env=env, check=True, stdout=log, stderr=subprocess.STDOUT)

    try:
        go = shutil.which('go')
        node = shutil.which('node')
        npm = shutil.which('npm')
        if not all([go, node, npm]):
            raise RuntimeError('Go, Node.js and npm are required on the build machine')
        (out / 'build.log').write_text('', encoding='utf-8')
        config = json.loads((ROOT / 'mygo.json').read_text())
        runtime = json.loads((ROOT / 'runtime/channel-host/bun.json').read_text())
        version = config['version']
        asset = runtime['windows'][args.arch]
        archive = out / asset['asset']
        if not archive.exists() or hashlib.sha256(archive.read_bytes()).hexdigest() != asset['sha256']:
            url = f'https://github.com/oven-sh/bun/releases/download/bun-v{runtime["version"]}/{asset["asset"]}'
            print('Downloading ' + url, flush=True)
            with urllib.request.urlopen(url, timeout=120) as response, archive.with_suffix('.download').open('wb') as target:
                shutil.copyfileobj(response, target)
            archive.with_suffix('.download').replace(archive)
        if hashlib.sha256(archive.read_bytes()).hexdigest() != asset['sha256']:
            raise RuntimeError('Bun archive checksum does not match the pinned release')
        report['bunArchiveSHA256'] = asset['sha256']
        run([go, 'run', './scripts/icon', 'window', 'assets/logo.svg', 'assets/window-icon.png'])
        if not args.skip_frontend:
            run([go, 'tool', 'mygo', 'generate'])
            stamp = ROOT / 'ui/node_modules/.aicat-install'
            if not stamp.exists() or any(p.stat().st_mtime > stamp.stat().st_mtime for p in [ROOT / 'ui/package.json', ROOT / 'ui/package-lock.json']):
                run([npm, '--prefix', 'ui', 'ci', '--ignore-scripts'])
                stamp.touch()
            run([npm, '--prefix', 'ui', 'run', 'build'])
        if not (ROOT / 'ui/dist/index.html').is_file():
            raise RuntimeError('Build the frontend before using --skip-frontend')
        with tempfile.TemporaryDirectory(prefix='stage-', dir=out) as temporary:
            stage = Path(temporary)
            with zipfile.ZipFile(archive) as package:
                bun = stage / 'bun.exe'
                bun.write_bytes(package.read(asset['asset'].removesuffix('.zip') + '/bun.exe'))
            bundle = stage / 'aicat'
            bundle.mkdir()
            run([node, 'runtime/channel-host/prepare.mjs', '--target', report['target'], '--bun', bun,
                 '--output', bundle / 'channel-host'])
            env = {**host_env, 'GOOS': 'windows', 'GOARCH': args.arch, 'CGO_ENABLED': '0'}
            flags = f'-s -w -X main.version={version}'
            run([go, 'build', '-tags', 'aicat_embed,mygo_noinspector', '-trimpath', '-ldflags',
                 flags + ' -X github.com/egoist/mygo.production=1 -H=windowsgui',
                 '-o', bundle / 'aicat.exe', './cmd/aicat'], env)
            run([go, 'build', '-tags', 'nogui', '-trimpath', '-ldflags', flags,
                 '-o', bundle / 'aicat-cli.exe', './cmd/aicat'], env)
            report['files'] = {str(p.relative_to(bundle)).replace('\\', '/'): hashlib.sha256(p.read_bytes()).hexdigest()
                               for p in sorted(bundle.rglob('*')) if p.is_file()}
            (bundle / 'build-manifest.json').write_text(json.dumps({'target': report['target'], 'version': version, 'files': report['files']}, indent=2), encoding='utf-8')
            destination = out / f'aicat-{version}-windows-{args.arch}.zip'
            with zipfile.ZipFile(destination, 'w', zipfile.ZIP_DEFLATED) as zipped:
                for file in sorted(bundle.rglob('*')):
                    if file.is_file():
                        zipped.write(file, file.relative_to(stage))
            report.update(passed=True, archive=str(destination), archiveSHA256=hashlib.sha256(destination.read_bytes()).hexdigest())
            print(destination, flush=True)
    finally:
        (out / 'build-report.json').write_text(json.dumps(report, indent=2), encoding='utf-8')


if __name__ == '__main__':
    main()
