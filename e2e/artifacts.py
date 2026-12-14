import argparse, contextlib, fcntl, json, os, shutil, subprocess, sys, time, uuid
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
BUILD = REPO / 'build'
REGISTRY = BUILD / 'e2e-runs'
FORMAT = 'aicat-e2e-run-v1'
RETENTION_SECONDS = 14 * 86400
BUILD_OUTPUTS = {'go.mod', 'app-icon', 'desktop', 'e2e-runs'}
EXCLUDED_DIRS = {'node_modules', 'home', '.aicat', 'state', 'extensions', 'credentials', '__pycache__', '.git'}
EVIDENCE_NAMES = {'report.json', 'dependencies.txt', 'desktop-dependencies.txt', 'cli-dependencies.txt', 'go-version.txt', 'platform-frames.json', 'captures.json', 'request-counts.json', 'codex-trace.jsonl', 'provider-models.json'}
EVIDENCE_SUFFIXES = {'.log', '.png', '.jpg', '.webp'}


def write_json(path, value):
    tmp = path.with_suffix('.tmp')
    tmp.write_text(json.dumps(value, ensure_ascii=False, indent=2))
    tmp.chmod(0o600)
    tmp.replace(path)


@contextlib.contextmanager
def locked():
    REGISTRY.mkdir(parents=True, exist_ok=True, mode=0o700)
    with (REGISTRY / '.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        yield


def active_paths():
    res = subprocess.run(['lsof', '-nP', '-u', str(os.getuid()), '-Fpn'], capture_output=True, text=True)
    if res.returncode not in (0, 1):
        raise RuntimeError('Cannot inspect open files; cleanup skipped')
    paths, pid, me = [], None, os.getpid()
    for line in res.stdout.splitlines():
        if line.startswith('p'):
            pid = int(line[1:])
        elif line.startswith('n') and pid != me and line[1:].startswith('/'):
            paths.append(line[1:])
    ps = subprocess.check_output(['ps', '-axo', 'pid=,command='], text=True)
    cmds = [p[1] for l in ps.splitlines() if len(p := l.strip().split(None, 1)) == 2 and int(p[0]) != me]
    return paths, cmds


def busy(root, snapshot):
    prefix, rel = str(root), str(root.relative_to(REPO))
    paths, cmds = snapshot
    return any(p == prefix or p.startswith(prefix + '/') for p in paths) or any(prefix in c or rel in c for c in cmds)


def process_exists(pid):
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False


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
    work, evidence, count = root / 'work', root / 'evidence', 0
    evidence.mkdir(mode=0o700, exist_ok=True)
    for base, dirs, files in os.walk(work, followlinks=False):
        dirs[:] = [d for d in dirs if d not in EXCLUDED_DIRS and not d.endswith('.app') and not d.startswith('home') and not (Path(base) / d).is_symlink()]
        for name in files:
            src = Path(base) / name
            if (name in EVIDENCE_NAMES or name.endswith(('-report.json', '-dependencies.txt')) or src.suffix in EVIDENCE_SUFFIXES) and not src.is_symlink() and src.is_file():
                dst = evidence / src.relative_to(work)
                dst.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
                shutil.copyfile(src, dst)
                dst.chmod(0o600)
                count += 1
    summary, report = evidence / 'report.json', None
    if summary.exists():
        try:
            report = json.loads(summary.read_text())
        except json.JSONDecodeError:
            if not meta.get('interrupted'):
                raise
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
        snapshot, finished, managed, removed, now = active_paths(), [], set(), [], time.time()
        for record in REGISTRY.glob('*.json'):
            meta = json.loads(record.read_text())
            root = Path(meta.get('root', ''))
            if meta.get('format') != FORMAT or root.is_symlink() or root.resolve() != root or not root.is_relative_to(BUILD) or root in {BUILD, REGISTRY}:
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
                last = newest_modified(root)
                meta['interrupted'] = True
                complete(meta, False)
                meta['finishedAt'] = last
                save(meta)
            if meta['state'] == 'finished':
                finished.append((record, root, meta))
        failures = sorted((e for e in finished if not e[2]['passed'] and not e[2]['archive']), key=lambda e: e[2]['finishedAt'], reverse=True)
        keep = {m['id'] for _, _, m in failures[:3]}
        for record, root, meta in finished:
            work, expired = root / 'work', now - meta['finishedAt'] > RETENTION_SECONDS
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
            if any(r.is_relative_to(path) for r in managed):
                for child in path.iterdir():
                    prune_loose(child)
            elif now - newest_modified(path) > RETENTION_SECONDS:
                shutil.rmtree(path) if path.is_dir() and not path.is_symlink() else path.unlink()
                removed.append(str(path))

        for path in [p for p in BUILD.iterdir() if p.name not in BUILD_OUTPUTS] + [p for p in REGISTRY.iterdir() if p.name != '.lock' and p.suffix != '.json']:
            prune_loose(path)
        return removed


class Run:
    def __init__(self, output=None, archive=False):
        prune()
        self.id = time.strftime('%Y%m%d-%H%M%S') + '-' + uuid.uuid4().hex[:8]
        self.root = Path(output).absolute() if output else REGISTRY / self.id
        if self.root.resolve() != self.root or not self.root.is_relative_to(BUILD) or self.root in {BUILD, REGISTRY} or self.root.relative_to(BUILD).parts[0] in BUILD_OUTPUTS - {'e2e-runs'}:
            raise ValueError('Output must be a new directory inside build, without symlinks')
        self.work, self.evidence = self.root / 'work', self.root / 'evidence'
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
    rp = sub.add_parser('run')
    rp.add_argument('--output')
    rp.add_argument('--archive', action='store_true')
    rp.add_argument('command', nargs=argparse.REMAINDER)
    args = parser.parse_args()
    if args.action == 'prune':
        return print(json.dumps({'removed': prune()}, ensure_ascii=False))
    cmd = args.command[1:] if args.command[:1] == ['--'] else args.command
    if not cmd or not any('{work}' in a for a in cmd):
        parser.error('Command must contain {work} for its isolated output directory')
    run, passed = Run(args.output, args.archive), False
    try:
        with (run.work / 'command.log').open('w') as log:
            res = subprocess.run([a.replace('{work}', str(run.work)) for a in cmd], cwd=REPO, stdout=log, stderr=subprocess.STDOUT)
        passed = res.returncode == 0
    finally:
        run.finish(passed)
    raise SystemExit(res.returncode)


if __name__ == '__main__':
    main()
