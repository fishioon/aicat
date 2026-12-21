import argparse
import hashlib
import json
from pathlib import Path
import struct
import zipfile


def main():
    parser = argparse.ArgumentParser(description='Inspect the actual Windows release archive without running it')
    parser.add_argument('archive', type=Path)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    report = {'passed': False, 'archive': str(args.archive.resolve()), 'checks': []}
    try:
        with zipfile.ZipFile(args.archive) as bundle:
            manifest = json.loads(bundle.read('aicat/build-manifest.json'))
            arch = manifest['target'].split('/')[1]
            machine = {'amd64': 0x8664, 'arm64': 0xaa64}[arch]
            expected = ['aicat/' + name for name in manifest['files']] + ['aicat/build-manifest.json']
            assert sorted(bundle.namelist()) == sorted(expected)
            for name, digest in manifest['files'].items():
                assert hashlib.sha256(bundle.read('aicat/' + name)).hexdigest() == digest, name
            report['checks'].append('all packaged files match the build manifest')
            for name, subsystem in [('aicat.exe', 2), ('aicat-cli.exe', 3), ('channel-host/bun.exe', 3)]:
                data = bundle.read('aicat/' + name)
                offset = struct.unpack_from('<I', data, 0x3c)[0]
                assert data[:2] == b'MZ' and data[offset:offset + 4] == b'PE\0\0', name
                assert struct.unpack_from('<H', data, offset + 4)[0] == machine, name
                assert struct.unpack_from('<H', data, offset + 24)[0] == 0x20b, name
                assert struct.unpack_from('<H', data, offset + 24 + 68)[0] == subsystem, name
            report['checks'].append('desktop GUI, console CLI and Bun are PE64 executables of the same target architecture')
            runtime = json.loads(bundle.read('aicat/channel-host/manifest.json'))
            assert runtime['platform'] == 'win32'
            assert runtime['arch'] == {'amd64': 'x64', 'arm64': 'arm64'}[arch]
            assert not any(name.endswith(('.dylib', '.tgz', '/bun')) for name in bundle.namelist())
            for name in ['shim/package.json', 'shim/sdk.mjs', 'shim/text.mjs']:
                assert bundle.read('aicat/channel-host/' + name), name
            report['checks'].append('Windows runtime and channel SDK shim are present, with no macOS Bun or plugin archives')
            report.update(passed=True, target=manifest['target'], version=manifest['version'], runtime=runtime,
                          archiveSHA256=hashlib.sha256(args.archive.read_bytes()).hexdigest())
    finally:
        (args.output / 'report.json').write_text(json.dumps(report, indent=2), encoding='utf-8')
        print(json.dumps(report, indent=2))


if __name__ == '__main__':
    main()
