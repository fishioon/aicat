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
RETENTION_SECONDS = 14 * 86400
BUILD_OUTPUTS = {'go.mod', 'app-icon', 'desktop', 'e2e-runs'}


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
    relative = str(root.relative_to(REPO))
    return any(p == prefix or p.startswith(prefix + '/') for p in paths) or any(prefix in c or relative in c for c in commands)


def process_exists(pid):
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    return True


def newest_modified(root):
    newest = root.lstat().st_mtime
    if root.is_dir() and not root.is_symlink():
        for base, dirs, files in os.walk(root, followlinks=False):
            for name in dirs + files:
                newest = max(newest, (Path(base) / name).lstat().st_mtime)
    return newest


def save(meta):
    write_json(Path(meta['root']) / 'run.json', meta)
    write_json(REGISTRY / (meta['id'] + '.json'), meta)


def complete(meta, passed):
    root = Path(meta['root'])
    work, evidence = root / 'work', root / 'evidence'
    evidence.mkdir(mode=0o700, exist_ok=True)
    excluded = {'node_modules', 'home', '.aicat', 'state', 'extensions', 'credentials', '__pycache__', '.git'}
    count = 0
    for base, dirs, files in os.walk(work, followlinks=False):
        dirs[:] = [name for name in dirs if name not in excluded and not name.endswith('.app') and not name.startswith('home') and not (Path(base) / name).is_symlink()]
        for name in files:
            source = Path(base) / name
            selected = name == 'report.json' or name.endswith('-report.json') or name.endswith('-dependencies.txt') or source.suffix in {'.log', '.png', '.jpg', '.webp'} or name in {'dependencies.txt', 'desktop-dependencies.txt', 'cli-dependencies.txt', 'go-version.txt', 'platform-frames.json', 'captures.json', 'request-counts.json', 'codex-trace.jsonl', 'provider-models.json'}
            if not selected or source.is_symlink() or not source.is_file():
                continue
            target = evidence / source.relative_to(work)
            target.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            shutil.copyfile(source, target)
            target.chmod(0o600)
            count += 1
    summary = evidence / 'report.json'
    if summary.exists():
        try:
            report = json.loads(summary.read_text())
        except json.JSONDecodeError:
            if not meta.get('interrupted'):
                raise
            report = None
    else:
        report = None
    if report is not None:
        for stage in report.get('stages', {}).values():
            for key in ('report', 'log'):
                if key in stage:
                    stage[key] = stage[key].replace(str(work) + '/', str(evidence) + '/', 1)
        write_json(summary, report)
    meta.update(state='finished', passed=passed, finishedAt=time.time(), evidenceFiles=count, originalWork=str(work), evidence=str(evidence))
    save(meta)


def prune():
    with locked():
        snapshot = active_paths()
        finished = []
        managed = set()
        for record in REGISTRY.glob('*.json'):
            meta = json.loads(record.read_text())
            if meta.get('format') != FORMAT:
                continue
            root = Path(meta['root'])
            if root.is_symlink() or root.resolve() != root or not root.is_relative_to(BUILD) or root in {BUILD, REGISTRY}:
                continue
            if not root.exists():
                record.unlink()
                continue
            marker = root / 'run.json'
            if not marker.is_file() or json.loads(marker.read_text()).get('id') != meta['id']:
                continue
            managed.add(root)
            if busy(root, snapshot):
                continue
            if meta['state'] == 'running' and not process_exists(meta['pid']):
                last_activity = newest_modified(root)
                meta['interrupted'] = True
                complete(meta, False)
                meta['finishedAt'] = last_activity
                save(meta)
            if meta['state'] != 'finished':
                continue
            finished.append((record, root, meta))
        failures = sorted((entry for entry in finished if not entry[2]['passed'] and not entry[2]['archive']), key=lambda entry: entry[2]['finishedAt'], reverse=True)
        keep = {meta['id'] for _, _, meta in failures[:3]}
        removed = []
        for record, root, meta in finished:
            work = root / 'work'
            expired = time.time() - meta['finishedAt'] > RETENTION_SECONDS
            if work.exists() and not work.is_symlink() and (meta['passed'] or meta['id'] not in keep or expired):
                shutil.rmtree(work)
                removed.append(str(work))
            if not meta['archive'] and expired and not work.exists():
                shutil.rmtree(root)
                record.unlink()
                removed.append(str(root))

        def prune_loose(path):
            if path in managed or busy(path, snapshot):
                return
            if any(root.is_relative_to(path) for root in managed):
                for child in path.iterdir():
                    prune_loose(child)
            elif time.time() - newest_modified(path) > RETENTION_SECONDS:
                if path.is_dir() and not path.is_symlink():
                    shutil.rmtree(path)
                else:
                    path.unlink()
                removed.append(str(path))

        for path in BUILD.iterdir():
            if path.name not in BUILD_OUTPUTS:
                prune_loose(path)
        for path in REGISTRY.iterdir():
            if path.name != '.lock' and path.suffix != '.json':
                prune_loose(path)
        return removed


class Run:
    def __init__(self, output=None, archive=False):
        prune()
        self.id = time.strftime('%Y%m%d-%H%M%S') + '-' + uuid.uuid4().hex[:8]
        self.root = Path(output).absolute() if output else REGISTRY / self.id
        if self.root.resolve() != self.root or not self.root.is_relative_to(BUILD) or self.root in {BUILD, REGISTRY} or self.root.relative_to(BUILD).parts[0] in BUILD_OUTPUTS - {'e2e-runs'}:
            raise ValueError('Output must be a new directory inside build, without symlinks')
        self.work = self.root / 'work'
        self.evidence = self.root / 'evidence'
        with locked():
            self.root.mkdir(parents=True, mode=0o700)
            self.work.mkdir(mode=0o700)
            self.meta = {'format': FORMAT, 'id': self.id, 'root': str(self.root), 'state': 'running', 'pid': os.getpid(), 'archive': archive, 'startedAt': time.time(), 'command': sys.argv}
            save(self.meta)

    def finish(self, passed):
        with locked():
            complete(self.meta, passed)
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
