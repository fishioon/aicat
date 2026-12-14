import json, os, shutil, signal, subprocess, sys, time
from pathlib import Path
from artifacts import Run

DRIVER = Path(__file__).resolve().parents[1] / 'e2e/artifacts.py'
FIXTURE_SRC = (
    "import json,pathlib,subprocess,sys\nr,m=pathlib.Path(sys.argv[1]),sys.argv[2]\n"
    "(r/'home/node_modules/package').mkdir(parents=True);(r/'home/node_modules/package/index.js').write_text('fixture')\n"
    "(r/'report.json').write_text(json.dumps({'passed':m in('pass','active-pass')}));(r/'app.log').write_text('fixture log')\n"
    "(r/'aicat-macos.zip').write_bytes(b'disposable archive');(r/'dependencies.txt').write_text('fixture dependencies')\n"
    "(r/'outside-link.log').symlink_to(sys.argv[3])\n"
    "if m in('active','active-pass'):\n"
    " p=subprocess.Popen([sys.executable,'-c','import time;time.sleep(120)',str(r)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)\n"
    " (r/'child.pid').write_text(str(p.pid))\nsys.exit(0 if m in('pass','active-pass') else 1)\n"
)
CRASH_SRC = "import os,sys\nfrom artifacts import Run\nr=Run(sys.argv[1])\n(r.work/'app.log').write_text('before interruption')\n(r.work/'report.json').write_text('{\"passed\":')\nos._exit(9)\n"


def main():
    artifacts = Run()
    root = artifacts.work
    sandbox = root / 'sandbox'
    (sandbox / 'e2e').mkdir(parents=True)
    (sandbox / 'build').mkdir()
    driver, registry = sandbox / 'e2e/artifacts.py', sandbox / 'build/e2e-runs'
    shutil.copyfile(DRIVER, driver)
    checks, runs, child = [], [], None
    fixture, outside = root / 'fixture.py', root / 'outside.txt'
    fixture.write_text(FIXTURE_SRC)
    outside.write_text('must stay untouched')
    py = sys.executable

    def run(name, mode, archive=False):
        out = sandbox / 'build' / name
        cmd = [py, str(driver), 'run', '--output', str(out)] + (['--archive'] if archive else []) + ['--', py, str(fixture), '{work}', mode, str(outside)]
        res = subprocess.run(cmd, cwd=sandbox, capture_output=True, text=True)
        assert res.returncode == (0 if mode in ('pass', 'active-pass') else 1), res.stderr
        runs.append(out)
        return out

    def prune():
        subprocess.run([py, str(driver), 'prune'], cwd=sandbox, check=True, capture_output=True)

    def reclaimed(pred):
        end = time.monotonic() + 10
        while not pred():
            if time.monotonic() >= end:
                raise AssertionError('Cleanup did not converge after file handles were released')
            time.sleep(0.2)
            prune()

    def age(out):
        meta = json.loads((out / 'run.json').read_text())
        meta['finishedAt'] = time.time() - 15 * 86400
        for p in (out / 'run.json', registry / (meta['id'] + '.json')):
            p.write_text(json.dumps(meta))

    def age_tree(out):
        old = time.time() - 15 * 86400
        for p in ([*out.rglob('*'), out] if out.is_dir() else [out]):
            os.utime(p, (old, old), follow_symlinks=False)

    def mk(path, text=None, old=True):
        if text is None:
            path.mkdir(parents=True, exist_ok=True)
        else:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text)
        if old:
            age_tree(path)
        return path

    try:
        success = run('success', 'pass')
        reclaimed(lambda: not (success / 'work').exists())
        assert (success / 'evidence/report.json').is_file() and (success / 'evidence/app.log').is_file()
        assert not (success / 'evidence/home').exists() and not (success / 'evidence/outside-link.log').exists()
        assert (success / 'evidence/dependencies.txt').read_text() == 'fixture dependencies' and not list(success.rglob('*.zip'))
        checks.append('successful command retains evidence and dependencies, removes environment and ZIP, skips symlinks')

        failures = [run(f'failure-{i}', 'fail') for i in range(4)]
        reclaimed(lambda: not (failures[0] / 'work').exists())
        assert all((p / 'work').exists() for p in failures[1:])
        checks.append('failed commands preserve only the latest three environments')

        active = run('active', 'active')
        child = int((active / 'work/child.pid').read_text())
        age(active); prune(); assert (active / 'work').exists()
        checks.append('live child prevents reclamation')
        os.kill(child, signal.SIGTERM); child = None

        archived = run('archived', 'pass', archive=True)
        age(archived); age(success); prune()
        reclaimed(lambda: not success.exists())
        assert (archived / 'evidence/report.json').is_file() and outside.read_text() == 'must stay untouched'
        reclaimed(lambda: not (archived / 'work').exists())
        checks.append('14-day expiry removes ordinary evidence and preserves archives')

        assert subprocess.run([py, str(driver), 'run', '--output', str(archived), '--', py, str(fixture), '{work}', 'pass', str(outside)], cwd=sandbox, capture_output=True).returncode != 0
        checks.append('existing output cannot be overwritten')

        deferred = run('deferred-success', 'active-pass')
        child = int((deferred / 'work/child.pid').read_text())
        assert (deferred / 'work').exists()
        os.kill(child, signal.SIGTERM); child = None
        run('after-deferred-success', 'pass')
        reclaimed(lambda: not (deferred / 'work').exists())
        assert (deferred / 'evidence/report.json').is_file()
        checks.append('next run reclaims successful work once a lingering child has exited')

        crash = mk(sandbox / 'e2e/crash.py', CRASH_SRC, old=False)
        interrupted = sandbox / 'build/interrupted'
        assert subprocess.run([py, str(crash), str(interrupted)], cwd=sandbox).returncode == 9
        prune()
        meta = json.loads((interrupted / 'run.json').read_text())
        assert meta['state'] == 'finished' and meta['interrupted'] and not meta['passed']
        assert (interrupted / 'evidence/app.log').read_text() == 'before interruption' and (interrupted / 'work').exists()
        age(interrupted); prune(); assert not interrupted.exists()
        checks.append('interrupted process with partial report is recovered; even latest failure expires after 14 days')

        abandoned = sandbox / 'build/abandoned'
        assert subprocess.run([py, str(crash), str(abandoned)], cwd=sandbox).returncode == 9
        age_tree(abandoned); prune(); assert not abandoned.exists()
        checks.append('old interrupted run expires immediately instead of restarting its retention period')

        mk(sandbox / 'build/go.mod', 'module fixture-build')
        for n in ('desktop', 'app-icon'):
            mk(sandbox / 'build' / n / 'output', 'keep')
            age_tree(sandbox / 'build' / n)
        loose = mk(sandbox / 'build/old-review/probe.go', 'package main').parent
        age_tree(loose)
        log = mk(sandbox / 'build/old-build.log', 'old log')
        linked = sandbox / 'build/old-symlink'
        linked.symlink_to(outside); age_tree(linked)
        fresh = mk(sandbox / 'build/recent-review')
        (fresh / 'recent.patch').write_text('new work')
        prune()
        assert not loose.exists() and not log.exists() and not linked.is_symlink() and outside.read_text() == 'must stay untouched'
        assert (fresh / 'recent.patch').exists() and (sandbox / 'build/go.mod').exists()
        assert all((sandbox / 'build' / n / 'output').exists() for n in ('desktop', 'app-icon'))
        checks.append('loose files expire by latest nested modification; fresh files and build outputs survive; symlink target is untouched')

        held = mk(sandbox / 'build/held-review')
        proc = subprocess.Popen([py, '-c', 'import time;time.sleep(120)', 'build/held-review'], cwd=sandbox)
        try:
            prune(); assert held.exists()
        finally:
            proc.terminate(); proc.wait(timeout=10)
        prune(); assert not held.exists()
        checks.append('relative-path active command protects loose output until the process exits')

        nested = run('group/nested', 'pass', archive=True)
        age(nested)
        obsolete = mk(nested.parent / 'obsolete.log', 'expired sibling')
        prune(); assert nested.exists() and not obsolete.exists()
        checks.append('nested managed archive survives while loose siblings expire')

        orphan = run('removed-externally', 'pass')
        orphan_id = json.loads((orphan / 'run.json').read_text())['id']
        shutil.rmtree(orphan); prune()
        assert not (registry / (orphan_id + '.json')).exists()
        checks.append('registry entries are removed when their output has already been deleted')

        startup_log = mk(sandbox / 'build/old-startup.log', 'expired before next run')
        run('startup', 'pass'); assert not startup_log.exists()
        checks.append('starting a run reclaims expired loose output without a separate cleanup command')

        unreg = mk(registry / 'unregistered-run/partial.log', 'crashed before registration').parent
        age_tree(unreg)
        partial = mk(registry / 'interrupted-write.tmp', '{')
        prune()
        assert not unreg.exists() and not partial.exists() and (registry / '.lock').exists()
        checks.append('registry also reclaims expired unregistered directories and interrupted atomic writes')

        before = sorted(str(p.relative_to(sandbox)) for p in (sandbox / 'build').rglob('*'))
        prune()
        assert before == sorted(str(p.relative_to(sandbox)) for p in (sandbox / 'build').rglob('*'))
        checks.append('repeated cleanup is idempotent')
    finally:
        if child:
            os.kill(child, signal.SIGTERM)
        for out in runs:
            if out.exists() and out.name != 'archived':
                age(out)
        prune()
        report = {'passed': len(checks) == 15, 'checks': checks, 'command': 'make artifacts-check', 'artifacts': str(root)}
        (root / 'report.json').write_text(json.dumps(report, indent=2))
        artifacts.finish(report['passed'])


if __name__ == '__main__':
    main()
