import json
import os
from pathlib import Path
import signal
import shutil
import subprocess
import sys
import time
from artifacts import Run

REPO = Path(__file__).resolve().parents[1]
DRIVER = REPO / 'e2e/artifacts.py'


def main():
    artifacts = Run()
    root = artifacts.work
    sandbox = root / 'sandbox'
    (sandbox / 'e2e').mkdir(parents=True)
    (sandbox / 'build').mkdir()
    driver = sandbox / 'e2e/artifacts.py'
    shutil.copyfile(DRIVER, driver)
    registry = sandbox / 'build/e2e-runs'
    checks = []
    runs = []
    child = None
    fixture = root / 'fixture.py'
    fixture.write_text('''import json, pathlib, subprocess, sys
root=pathlib.Path(sys.argv[1]);mode=sys.argv[2]
(root/'home/node_modules/package').mkdir(parents=True)
(root/'home/node_modules/package/index.js').write_text('fixture')
(root/'report.json').write_text(json.dumps({'passed':mode in ('pass', 'active-pass')}))
(root/'app.log').write_text('fixture log')
(root/'aicat-macos.zip').write_bytes(b'disposable archive')
(root/'dependencies.txt').write_text('fixture dependencies')
(root/'outside-link.log').symlink_to(sys.argv[3])
if mode in ('active', 'active-pass'):
 p=subprocess.Popen([sys.executable,'-c','import time;time.sleep(120)',str(root)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
 (root/'child.pid').write_text(str(p.pid))
sys.exit(0 if mode in ('pass', 'active-pass') else 1)
''')
    outside = root / 'outside.txt'
    outside.write_text('must stay untouched')

    def run(name, mode, archive=False):
        output = sandbox / 'build' / name
        command = [sys.executable, str(driver), 'run', '--output', str(output)]
        if archive:
            command.append('--archive')
        command += ['--', sys.executable, str(fixture), '{work}', mode, str(outside)]
        result = subprocess.run(command, cwd=sandbox, capture_output=True, text=True)
        assert result.returncode == (0 if mode in ('pass', 'active-pass') else 1), result.stderr
        runs.append(output)
        return output

    def prune():
        subprocess.run([sys.executable, str(driver), 'prune'], cwd=sandbox, check=True, capture_output=True)

    def reclaimed(predicate):
        deadline = time.monotonic() + 10
        while not predicate():
            if time.monotonic() >= deadline:
                raise AssertionError('Cleanup did not converge after file handles were released')
            time.sleep(0.2)
            prune()

    def age(output):
        meta = json.loads((output / 'run.json').read_text())
        meta['finishedAt'] = time.time() - 15 * 86400
        for path in (output / 'run.json', registry / (meta['id'] + '.json')):
            path.write_text(json.dumps(meta))

    def age_tree(output):
        old = time.time() - 15 * 86400
        for path in [*output.rglob('*'), output] if output.is_dir() else [output]:
            os.utime(path, (old, old), follow_symlinks=False)

    try:
        success = run('success', 'pass')
        reclaimed(lambda: not (success / 'work').exists())
        assert (success / 'evidence/report.json').is_file()
        assert (success / 'evidence/app.log').is_file()
        assert not (success / 'evidence/home').exists()
        assert not (success / 'evidence/outside-link.log').exists()
        assert (success / 'evidence/dependencies.txt').read_text() == 'fixture dependencies'
        assert not list(success.rglob('*.zip'))
        checks.append('successful command retains evidence and dependencies, removes environment and ZIP, skips symlinks')
        failures = [run('failure-' + str(index), 'fail') for index in range(4)]
        reclaimed(lambda: not (failures[0] / 'work').exists())
        assert all((p / 'work').exists() for p in failures[1:])
        checks.append('failed commands preserve only the latest three environments')
        active = run('active', 'active')
        child = int((active / 'work/child.pid').read_text())
        age(active)
        prune()
        assert (active / 'work').exists()
        checks.append('live child prevents reclamation')
        os.kill(child, signal.SIGTERM)
        child = None
        archived = run('archived', 'pass', archive=True)
        age(archived)
        age(success)
        prune()
        reclaimed(lambda: not success.exists())
        assert (archived / 'evidence/report.json').is_file()
        reclaimed(lambda: not (archived / 'work').exists())
        assert outside.read_text() == 'must stay untouched'
        checks.append('14-day expiry removes ordinary evidence and preserves archives')
        reused = subprocess.run([sys.executable, str(driver), 'run', '--output', str(archived), '--', sys.executable, str(fixture), '{work}', 'pass', str(outside)], cwd=sandbox, capture_output=True)
        assert reused.returncode != 0
        checks.append('existing output cannot be overwritten')

        deferred = run('deferred-success', 'active-pass')
        child = int((deferred / 'work/child.pid').read_text())
        assert (deferred / 'work').exists()
        os.kill(child, signal.SIGTERM)
        child = None
        run('after-deferred-success', 'pass')
        reclaimed(lambda: not (deferred / 'work').exists())
        assert (deferred / 'evidence/report.json').is_file()
        checks.append('next run reclaims successful work once a lingering child has exited')

        crash_script = sandbox / 'e2e/crash.py'
        crash_script.write_text('''import os, sys
from artifacts import Run
run = Run(sys.argv[1])
(run.work/'app.log').write_text('before interruption')
(run.work/'report.json').write_text('{"passed":')
os._exit(9)
''')
        interrupted = sandbox / 'build/interrupted'
        result = subprocess.run([sys.executable, str(crash_script), str(interrupted)], cwd=sandbox)
        assert result.returncode == 9
        prune()
        meta = json.loads((interrupted / 'run.json').read_text())
        assert meta['state'] == 'finished' and meta['interrupted'] and not meta['passed']
        assert (interrupted / 'evidence/app.log').read_text() == 'before interruption'
        assert (interrupted / 'work').exists()
        age(interrupted)
        prune()
        assert not interrupted.exists()
        checks.append('interrupted process with partial report is recovered; even latest failure expires after 14 days')

        abandoned = sandbox / 'build/abandoned'
        result = subprocess.run([sys.executable, str(crash_script), str(abandoned)], cwd=sandbox)
        assert result.returncode == 9
        age_tree(abandoned)
        prune()
        assert not abandoned.exists()
        checks.append('old interrupted run expires immediately instead of restarting its retention period')

        (sandbox / 'build/go.mod').write_text('module fixture-build')
        for name in ('desktop', 'app-icon'):
            (sandbox / 'build' / name).mkdir()
            (sandbox / 'build' / name / 'output').write_text('keep')
            age_tree(sandbox / 'build' / name)
        age_tree(sandbox / 'build/go.mod')
        loose = sandbox / 'build/old-review'
        loose.mkdir()
        (loose / 'probe.go').write_text('package main')
        age_tree(loose)
        log = sandbox / 'build/old-build.log'
        log.write_text('old log')
        age_tree(log)
        linked = sandbox / 'build/old-symlink'
        linked.symlink_to(outside)
        age_tree(linked)
        fresh = sandbox / 'build/recent-review'
        fresh.mkdir()
        age_tree(fresh)
        (fresh / 'recent.patch').write_text('new work')
        prune()
        assert not loose.exists() and not log.exists() and not linked.is_symlink()
        assert outside.read_text() == 'must stay untouched'
        assert (fresh / 'recent.patch').exists()
        assert (sandbox / 'build/go.mod').exists()
        assert all((sandbox / 'build' / name / 'output').exists() for name in ('desktop', 'app-icon'))
        checks.append('loose files expire by latest nested modification; fresh files and build outputs survive; symlink target is untouched')

        held = sandbox / 'build/held-review'
        held.mkdir()
        age_tree(held)
        process = subprocess.Popen([sys.executable, '-c', 'import time;time.sleep(120)', 'build/held-review'], cwd=sandbox)
        try:
            prune()
            assert held.exists()
        finally:
            process.terminate()
            process.wait(timeout=10)
        prune()
        assert not held.exists()
        checks.append('relative-path active command protects loose output until the process exits')

        nested = run('group/nested', 'pass', archive=True)
        age(nested)
        obsolete = nested.parent / 'obsolete.log'
        obsolete.write_text('expired sibling')
        age_tree(obsolete)
        prune()
        assert nested.exists() and not obsolete.exists()
        checks.append('nested managed archive survives while loose siblings expire')

        orphan = run('removed-externally', 'pass')
        orphan_id = json.loads((orphan / 'run.json').read_text())['id']
        shutil.rmtree(orphan)
        prune()
        assert not (registry / (orphan_id + '.json')).exists()
        checks.append('registry entries are removed when their output has already been deleted')

        startup_log = sandbox / 'build/old-startup.log'
        startup_log.write_text('expired before next run')
        age_tree(startup_log)
        run('startup', 'pass')
        assert not startup_log.exists()
        checks.append('starting a run reclaims expired loose output without a separate cleanup command')

        unregistered = registry / 'unregistered-run'
        unregistered.mkdir()
        (unregistered / 'partial.log').write_text('crashed before registration')
        age_tree(unregistered)
        partial = registry / 'interrupted-write.tmp'
        partial.write_text('{')
        age_tree(partial)
        prune()
        assert not unregistered.exists() and not partial.exists()
        assert (registry / '.lock').exists()
        checks.append('registry also reclaims expired unregistered directories and interrupted atomic writes')

        before = sorted(str(p.relative_to(sandbox)) for p in (sandbox / 'build').rglob('*'))
        prune()
        after = sorted(str(p.relative_to(sandbox)) for p in (sandbox / 'build').rglob('*'))
        assert before == after
        checks.append('repeated cleanup is idempotent')
    finally:
        if child:
            os.kill(child, signal.SIGTERM)
        for output in runs:
            if output.exists() and output.name != 'archived':
                age(output)
        prune()
        report = {'passed': len(checks) == 15, 'checks': checks, 'command': 'make artifacts-check', 'artifacts': str(root)}
        (root / 'report.json').write_text(json.dumps(report, indent=2))
        artifacts.finish(report['passed'])


if __name__ == '__main__':
    main()
