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
(root/'report.json').write_text(json.dumps({'passed':mode=='pass'}))
(root/'app.log').write_text('fixture log')
(root/'outside-link.log').symlink_to(sys.argv[3])
if mode=='active':
 p=subprocess.Popen([sys.executable,'-c','import time;time.sleep(120)',str(root)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
 (root/'child.pid').write_text(str(p.pid))
sys.exit(0 if mode=='pass' else 1)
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
        assert result.returncode == (0 if mode == 'pass' else 1), result.stderr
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

    try:
        success = run('success', 'pass')
        reclaimed(lambda: not (success / 'work').exists())
        assert (success / 'evidence/report.json').is_file()
        assert (success / 'evidence/app.log').is_file()
        assert not (success / 'evidence/home').exists()
        assert not (success / 'evidence/outside-link.log').exists()
        checks.append('successful command retains evidence, removes environment, skips symlinks')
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
    finally:
        if child:
            os.kill(child, signal.SIGTERM)
        for output in runs:
            if output.exists() and output.name != 'archived':
                age(output)
        prune()
        report = {'passed': len(checks) == 5, 'checks': checks, 'command': 'python3 e2e/artifacts-check.py', 'artifacts': str(root)}
        (root / 'report.json').write_text(json.dumps(report, indent=2))
        artifacts.finish(report['passed'])


if __name__ == '__main__':
    main()
