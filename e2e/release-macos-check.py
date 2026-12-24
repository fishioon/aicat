"""Check the macOS command paths without accessing the keychain or contacting Apple."""
import importlib.util
import io
import json
from contextlib import redirect_stdout
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location(
    "release_macos", Path(__file__).resolve().parents[1] / "scripts/release-macos.py")
release = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release)


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.directory = Path(temp.name) / "build"
        self.metadata = dict(team="TESTTEAM01", build="2612.14.2", revision="abc", version="0.1.0")
        self.commands = []
        for obj, name, implementation in [
            (release, "build_signed", self.signed_app),
            (release, "verify_app", lambda *args: self.metadata),
            (subprocess, "run", self.tool),
        ]:
            replacement = patch.object(obj, name, implementation)
            replacement.start()
            self.addCleanup(replacement.stop)

    def signed_app(self, directory, app, team, build):
        self.assertEqual((team, build), (self.metadata["team"], self.metadata["build"]))
        app.mkdir(parents=True)
        (directory / "revision.txt").write_text(self.metadata["revision"])
        return self.metadata, "A" * 40, "Developer ID Application: Example"

    def tool(self, args, **kwargs):
        self.commands.append(tuple(args[:2]))
        stdout = ""
        if args[0] == "ditto":
            args[-1].write_bytes(b"archive")
        elif args[1] == "-exportNotarizedApp":
            (self.directory / "notarized/aicat.app").mkdir(parents=True)
        elif args[0] == "spctl":
            stdout = self.assessment
        elif args[1] not in ("-exportArchive", "stapler"):
            self.fail(args)
        return subprocess.CompletedProcess(args, 0, stdout=stdout)

    def cli(self, action):
        args = [action, str(self.directory)]
        if action != "finish":
            args.extend(["--team", self.metadata["team"], "--build", self.metadata["build"]])
        with redirect_stdout(io.StringIO()):
            release.execute(release.parse_args(args))

    def test_daily_only_packages_the_signed_app(self):
        self.cli("daily")
        self.assertEqual(self.commands, [("ditto", "-c")])
        data = json.loads((self.directory / "daily.json").read_text())
        self.assertIs(data["notarized"], False)
        self.assertEqual(data["archive"], release.digest(self.directory / "daily.zip"))
        self.assertFalse((self.directory / "release.zip").exists())
        with self.assertRaisesRegex(SystemExit, "public submission"):
            self.cli("finish")

    def test_macos_target_follows_more_demanding_executable(self):
        app = self.directory / 'aicat.app'
        (app / 'Contents').mkdir(parents=True)
        for main, bun, expected in [('13.0', '13.0.0', '13.0'), ('14.0', '13.0', '14.0'),
                                    ('13.0', '14.1', '14.1'), ('15.2.1', '15.2', '15.2.1')]:
            with self.subTest(main=main, bun=bun), patch.object(release, 'output', side_effect=[
                    'arm64', f'platform MACOS\n minos {main}\n sdk 27.2',
                    'arm64', f'platform MACOS\n minos {bun}\n sdk 26.5']):
                release.bundle_info(app, '0.1.0')
                info = release.plist(app / 'Contents/Info.plist')
                self.assertEqual(info['LSMinimumSystemVersion'], expected)
                self.assertEqual(info['CFBundleVersion'], '0.1.0')

    def test_dmg_requires_ticket_before_export(self):
        self.directory.mkdir()
        (self.directory / "release.json").write_text(json.dumps(dict(self.metadata, notarized=True)))
        pending = self.directory / "pending/AICat-0.1.0.dmg"
        pending.parent.mkdir()
        pending.write_bytes(b"signed")
        final = self.directory / pending.name
        with patch.object(release, "run", side_effect=[None, None, RuntimeError("invalid ticket")]):
            with self.assertRaisesRegex(RuntimeError, "invalid ticket"):
                release.disk_image(self.directory, True)
        self.assertTrue(pending.exists())
        self.assertFalse(final.exists())
        with patch.object(release, "run") as command, redirect_stdout(io.StringIO()):
            release.disk_image(self.directory, True)
            self.assertEqual(command.call_args.args[0], 'spctl')
        self.assertFalse(pending.exists())
        self.assertEqual(final.with_suffix(".dmg.sha256").read_text().split()[0], release.digest(final))

    def test_public_requires_gatekeeper_and_resume_does_not_resubmit(self):
        self.assessment = "rejected"
        with self.assertRaisesRegex(SystemExit, "rejected"):
            self.cli("submit")
        self.assertEqual(release.plist(self.directory / "Export.plist")["destination"], "upload")
        self.assertFalse((self.directory / "release.zip").exists())
        self.assessment = "accepted\nsource=Notarized Developer ID"
        self.cli("finish")
        self.assertIs(json.loads((self.directory / "release.json").read_text())["notarized"], True)
        self.assertTrue((self.directory / "release.zip").is_file())
        self.assertEqual(self.commands.count(("xcodebuild", "-exportArchive")), 1)
        self.assertIn(("xcrun", "stapler"), self.commands)


if __name__ == "__main__":
    unittest.main()
