import argparse
import contextlib
import fcntl
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time
import uuid

REPO = Path(__file__).resolve().parents[1]
BUILD = REPO / 'build'
REGISTRY = BUILD / 'e2e-runs'
FORMAT = 'aicat-e2e-run-v1'


def write_json(path, value):
    temporary = path.with_suffix('.tmp')
    temporary.write_text(json.dumps(value, ensure_ascii=False, indent=2))
    temporary.chmod(0o600)
    temporary.replace(path)


@contextlib.contextmanager
def locked():
    REGISTRY.mkdir(parents=True, exist_ok=True, mode=0o700)
    with (REGISTRY / '.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        yield


def active_paths():
    result = subprocess.run(['lsof', '-nP', '-u', str(os.getuid()), '-Fpn'], capture_output=True, text=True)
    if result.returncode not in (0, 1):
        raise RuntimeError('Cannot inspect open files; cleanup skipped')
    paths = []
    pid = None
    for line in result.stdout.splitlines():
        if line.startswith('p'):
            pid = int(line[1:])
        elif line.startswith('n') and pid != os.getpid() and line[1:].startswith('/'):
            paths.append(line[1:])
    processes = subprocess.check_output(['ps', '-axo', 'pid=,command='], text=True)
    commands = [line.strip().split(None, 1)[1] for line in processes.splitlines()
                if len(line.strip().split(None, 1)) == 2 and int(line.strip().split(None, 1)[0]) != os.getpid()]
    return paths, commands


def busy(root, snapshot):
    prefix = str(root)
    paths, commands = snapshot
    return any(p == prefix or p.startswith(prefix + '/') for p in paths) or any(prefix in c for c in commands)


def prune():
    with locked():
        snapshot = active_paths()
        finished = []
        for record in REGISTRY.glob('*.json'):
            meta = json.loads(record.read_text())
            if meta.get('format') != FORMAT or meta.get('state') != 'finished':
                continue
            root = Path(meta['root'])
            if root.is_symlink() or root.resolve() != root or not root.is_relative_to(BUILD) or root == BUILD:
                continue
            marker = root / 'run.json'
            if not marker.is_file() or json.loads(marker.read_text()).get('id') != meta['id']:
                continue
            if busy(root, snapshot):
                continue
            finished.append((record, root, meta))
        failures = sorted((entry for entry in finished if not entry[2]['passed'] and not entry[2]['archive']), key=lambda entry: entry[2]['finishedAt'], reverse=True)
        keep = {meta['id'] for _, _, meta in failures[:3]}
        removed = []
        for record, root, meta in finished:
            work = root / 'work'
            if work.exists() and not work.is_symlink() and (meta['passed'] or (not meta['archive'] and meta['id'] not in keep)):
                shutil.rmtree(work)
                removed.append(str(work))
            if not meta['archive'] and time.time() - meta['finishedAt'] > 14 * 86400 and not work.exists():
                shutil.rmtree(root)
                record.unlink()
                removed.append(str(root))
        return removed


class Run:
    def __init__(self, output=None, archive=False):
        self.id = time.strftime('%Y%m%d-%H%M%S') + '-' + uuid.uuid4().hex[:8]
        self.root = Path(output).absolute() if output else REGISTRY / self.id
        if self.root.resolve() != self.root or not self.root.is_relative_to(BUILD) or self.root == BUILD or self.root == REGISTRY:
            raise ValueError('Output must be a new directory inside build, without symlinks')
        self.work = self.root / 'work'
        self.evidence = self.root / 'evidence'
        with locked():
            self.root.mkdir(parents=True, mode=0o700)
            self.work.mkdir(mode=0o700)
            self.meta = {'format': FORMAT, 'id': self.id, 'root': str(self.root), 'state': 'running', 'pid': os.getpid(), 'archive': archive, 'startedAt': time.time(), 'command': sys.argv}
            self.save()

    def save(self):
        write_json(self.root / 'run.json', self.meta)
        write_json(REGISTRY / (self.id + '.json'), self.meta)

    def finish(self, passed):
        self.evidence.mkdir(mode=0o700)
        excluded = {'node_modules', 'home', '.aicat', 'state', 'extensions', 'credentials', '__pycache__', '.git'}
        count = 0
        for base, dirs, files in os.walk(self.work, followlinks=False):
            dirs[:] = [name for name in dirs if name not in excluded and not name.endswith('.app') and not name.startswith('home') and not (Path(base) / name).is_symlink()]
            for name in files:
                source = Path(base) / name
                selected = name == 'report.json' or name.endswith('-report.json') or name.endswith('-dependencies.txt') or source.suffix in {'.log', '.png', '.jpg', '.webp'} or name in {'desktop-dependencies.txt', 'cli-dependencies.txt', 'go-version.txt', 'platform-frames.json', 'captures.json', 'request-counts.json', 'codex-trace.jsonl', 'provider-models.json'}
                if not selected or source.is_symlink() or not source.is_file():
                    continue
                target = self.evidence / source.relative_to(self.work)
                target.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
                shutil.copyfile(source, target)
                target.chmod(0o600)
                count += 1
        summary = self.evidence / 'report.json'
        if summary.exists():
            report = json.loads(summary.read_text())
            for stage in report.get('stages', {}).values():
                for key in ('report', 'log'):
                    if key in stage:
                        stage[key] = stage[key].replace(str(self.work) + '/', str(self.evidence) + '/', 1)
            write_json(summary, report)
        self.meta.update(state='finished', passed=passed, finishedAt=time.time(), evidenceFiles=count, originalWork=str(self.work), evidence=str(self.evidence))
        with locked():
            self.save()
        prune()
        if passed and self.work.exists():
            time.sleep(0.5)
            prune()
        print(json.dumps({'passed': passed, 'artifacts': str(self.evidence), 'workRetained': self.work.exists(), 'archive': self.meta['archive']}, ensure_ascii=False), flush=True)


def main():
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest='action', required=True)
    sub.add_parser('prune')
    run_parser = sub.add_parser('run')
    run_parser.add_argument('--output')
    run_parser.add_argument('--archive', action='store_true')
    run_parser.add_argument('command', nargs=argparse.REMAINDER)
    args = parser.parse_args()
    if args.action == 'prune':
        print(json.dumps({'removed': prune()}, ensure_ascii=False))
        return
    command = args.command[1:] if args.command[:1] == ['--'] else args.command
    if not command or not any('{work}' in argument for argument in command):
        parser.error('Command must contain {work} for its isolated output directory')
    run = Run(args.output, args.archive)
    passed = False
    try:
        with (run.work / 'command.log').open('w') as log:
            result = subprocess.run([argument.replace('{work}', str(run.work)) for argument in command], cwd=REPO, stdout=log, stderr=subprocess.STDOUT)
        passed = result.returncode == 0
    finally:
        run.finish(passed)
    raise SystemExit(result.returncode)


if __name__ == '__main__':
    main()
