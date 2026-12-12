#!/usr/bin/env python3
"""Unified acceptance: real WebView + browser UI, CLI HTTP/TLS, traffic/MCP.
Each stage uses an isolated Home, local fixtures, fake OS adapters and artifacts.
Run only after the migration is complete; --only scopes later focused work.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor, as_completed
import hashlib
import json
import os
from pathlib import Path
import subprocess
import threading
import time
from artifacts import Run

CLIPBOARD_STAGES = frozenset({
    'busy-state', 'connect', 'extension-details', 'inspector-copy',
    'shell', 'traffic-content', 'traffic-events',
})


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', default='bin/aicat-e2e')
    parser.add_argument('--cli', default='bin/aicat-cli-e2e')
    parser.add_argument('--output')
    parser.add_argument('--archive', action='store_true')
    parser.add_argument('--only', choices=('desktop', 'transport', 'mcp'))
    parser.add_argument('--background', action='store_true')
    parser.add_argument('--scenarios', nargs='+')
    parser.add_argument('-j', '--jobs', type=int)
    args = parser.parse_args()
    if args.scenarios and not args.background:
        parser.error('--scenarios requires --background')
    if args.background and args.only:
        parser.error('--background runs the complete background suite; do not combine with --only')
    if args.jobs is not None and args.jobs < 1:
        parser.error('--jobs must be >= 1')
    run = Run(args.output, args.archive)
    passed = False
    try:
        passed = run_suite(args, run.work)
    finally:
        run.finish(passed)
    if not passed:
        raise SystemExit(1)


def run_suite(args, root):
    report = {'passed': False, 'stages': {}, 'arguments': vars(args), 'startedAt': time.strftime('%Y-%m-%dT%H:%M:%S%z'), 'scope': 'complete WebView desktop, HTTP/TLS transport, traffic/MCP'}
    stages = {
        'desktop': ['node', 'e2e/desktop.cjs', args.binary, str(root / 'desktop')],
        'transport': ['python3', 'e2e/listener.py', '--binary', args.cli, '--transport-only', '--output', str(root / 'transport')],
        'mcp': ['python3', 'e2e/mcp.py', '--binary', args.cli, '--output', str(root / 'mcp')],
    }
    if args.background:
        report['scope'] = 'headless Chromium with hidden desktop app, HTTP/TLS, MCP, extensions and message fixtures'
        report['excluded'] = ['native window and WKWebView interaction', 'real Keychain and system proxy authorization', 'live accounts and real message delivery']
        stages.pop('desktop')
        for name, script in (
            ('tray', 'tray'), ('traffic-default', 'traffic-default'), ('tunnel', 'tunnel'),
            ('shell', 'redesign'), ('provider', 'provider'), ('codex', 'codex'), ('mcp-aggregate', 'mcp-aggregate'),
            ('branding', 'branding'), ('titlebar-navigation', 'titlebar-navigation'), ('sidebar-resize', 'sidebar-resize'), ('follow-traffic', 'follow-traffic'),
            ('extension-icons', 'extension-icons'), ('extension-categories', 'extension-categories'),
            ('extension-lifecycle', 'extension-lifecycle'), ('settings-navigation', 'settings-navigation'),
            ('extension-source', 'extension-source'),
            ('wecom', 'wecom'), ('wecom-agent', 'wecom'),
            ('rooms', 'rooms'), ('messages', 'messages'), ('schedules', 'schedules'),
        ):
            stages[name] = ['node', f'e2e/{script}.cjs', args.binary, str(root / name)]
        for name in ('overview', 'connect', 'provider-lifecycle', 'provider-model-state', 'inspector-copy', 'proxy-settings', 'certificate', 'certificate-entries', 'traffic-browse', 'traffic-content', 'traffic-events', 'traffic-lifecycle', 'http-origins', 'agent-traffic', 'control-traffic', 'busy-state', 'desktop-shell', 'navigation', 'extension-details', 'ipv6-tunnel', 'system-proxy'):
            stages[name] = ['node', f'e2e/{name}.cjs', args.binary, str(root / name)]
        for name in ('app-tree', 'list-selection'):
            stages[name] = ['node', f'e2e/{name}-headless.cjs', args.binary, str(root / name)]
        for name, flag in (('provider-appearance', '--appearance'), ('provider-model-path', '--model-path'), ('overview-provider', '--overview-provider')):
            stages[name] = ['node', 'e2e/provider.cjs', args.binary, str(root / name), flag]
        stages['wecom-agent'].append('agent')
        stages['room-background'] = ['node', 'e2e/room-attachments.cjs', args.binary, str(root / 'room-background'), 'background-tasks']
        stages['tray-assets'] = ['node', 'e2e/tray-assets.cjs', str(root / 'tray-assets')]
        stages['websocket'] = [str(Path(args.binary).resolve().parent / 'websocket-e2e'), str(root / 'websocket'), args.cli]
        stages['channel-install-failure'] = ['node', 'e2e/channel-install-failure.cjs', args.binary, str(root / 'channel-install-failure')]
    if args.scenarios:
        unknown = set(args.scenarios) - stages.keys()
        if unknown:
            raise ValueError('Unknown scenarios: ' + ', '.join(sorted(unknown)))
        stages = {name: command for name, command in stages.items() if name in args.scenarios}
    selected = [(name, command) for name, command in stages.items() if not args.only or name == args.only]
    jobs = args.jobs if args.jobs is not None else (min(4, os.cpu_count() or 1) if args.background else 1)
    if not args.background:
        jobs = 1
    clipboard_lock = threading.Lock()
    print_lock = threading.Lock()

    def execute(name, command):
        with print_lock:
            print(f'E2E: {name}', flush=True)
        log = root / f'{name}.log'
        env = {**os.environ, **({'AICAT_E2E_BACKGROUND': '1'} if args.background else {})}
        uses_clipboard = args.background and name in CLIPBOARD_STAGES
        if uses_clipboard:
            with clipboard_lock:
                clipboard = subprocess.check_output(['/usr/bin/pbpaste'])
                try:
                    with log.open('w') as output:
                        completed = subprocess.run(command, stdout=output, stderr=subprocess.STDOUT, env=env)
                finally:
                    subprocess.run(['/usr/bin/pbcopy'], input=clipboard, check=True)
        else:
            with log.open('w') as output:
                completed = subprocess.run(command, stdout=output, stderr=subprocess.STDOUT, env=env)
        sub = root / name / 'report.json'
        result = json.loads(sub.read_text()) if sub.exists() else {'passed': False}
        stage = {'passed': completed.returncode == 0 and result.get('passed', False), 'report': str(sub), 'log': str(log), 'command': command}
        if not stage['passed']:
            with print_lock:
                print(f'FAIL: {name}\n{log.read_text()[-5000:]}', flush=True)
        return name, stage

    try:
        results = {}
        if jobs == 1 or len(selected) <= 1:
            for name, command in selected:
                _, stage = execute(name, command)
                results[name] = stage
                if not stage['passed'] and not args.background:
                    raise RuntimeError(f"{name} failed: {stage['report']}")
        else:
            with ThreadPoolExecutor(max_workers=min(jobs, len(selected))) as pool:
                futures = [pool.submit(execute, name, command) for name, command in selected]
                for future in as_completed(futures):
                    name, stage = future.result()
                    results[name] = stage
        for name, _ in selected:
            if name in results:
                report['stages'][name] = results[name]
        report['passed'] = all(stage['passed'] for stage in report['stages'].values())
    finally:
        report['sources'] = {str(p): hashlib.sha256(p.read_bytes()).hexdigest() for folder in ('cmd', 'internal', 'ui', 'e2e', 'runtime', 'assets', 'scripts', 'packaging') for p in Path(folder).rglob('*') if p.is_file() and p.suffix in ('.go', '.js', '.ts', '.vue', '.cjs', '.css', '.html', '.py', '.json', '.mjs', '.plist') and not {'node_modules', 'dist', 'dist-e2e'}.intersection(p.parts)}
        for p in map(Path, ('Makefile', 'go.mod', 'go.sum')):
            report['sources'][str(p)] = hashlib.sha256(p.read_bytes()).hexdigest()
        report['binaries'] = {}
        for name, binary in [('desktop', args.binary), ('cli', args.cli)]:
            path = Path(binary)
            if path.exists():
                report['binaries'][name] = {'path': str(path.resolve()), 'sha256': hashlib.sha256(path.read_bytes()).hexdigest()}
                (root / f'{name}-dependencies.txt').write_bytes(subprocess.check_output(['go', 'version', '-m', str(path)]))
        (root / 'report.json').write_text(json.dumps(report, ensure_ascii=False, indent=2))
    return report['passed']


if __name__ == '__main__':
    main()
