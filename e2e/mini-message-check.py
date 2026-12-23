"""Check the mini acceptance route without opening any messaging client."""
from concurrent.futures import ThreadPoolExecutor
import contextlib
import fcntl
import io
import json
import os
from pathlib import Path
import re
import runpy
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts/mini-message.py"
VALID = {"channel": "wecom-local", "searchName": "虾群", "text": "验收"}
RULE = "AICAT-MSG-001"


# Scope these checks to acceptance code and instructions, not the product's channel implementations.
PERSONAL = re.compile(
    r"""com\.tencent\.(?:xinWeChat|WeChat)(?:\b|\.)|(?:WeChat|微信)\.app\b|"""
    r"""(?:tell\s+application|process|open\s+-a)\s+['"]?(?:WeChat|微信)\b|"""
    r"""aicat\s+messages\s+send\b[^\n]*--agent[=\s]+['"]?(?:ipad|wechat(?:-linux|-ipad)?)\b""",
    re.I,
)
ALTERNATE = re.compile(r"""虾群|webox\.test|(?:searchName|search_name|--search-name)['":=\s]+测试群|"""
                       r"""(?:tell\s+application|process)\s+['"]企业微信['"]|com\.tencent\.WeWorkMac""", re.I)


def route_errors(path, source):
    for number, line in enumerate(source.splitlines(), 1):
        if PERSONAL.search(line) or (path == SCRIPT and 'tell application "System Events"' in line) or (
                path != SCRIPT and path.suffix != ".md" and ALTERNATE.search(line)):
            yield f"{RULE} {path}:{number} 请使用 scripts/mini-message.py 预检，禁止另写验收发送路径"


class AcceptanceRoutes(unittest.TestCase):
    def test_no_alternate_sender(self):
        files = [ROOT / "Makefile", *ROOT.glob("*.md"), *(ROOT / "docs").rglob("*.md")]
        for folder in ("scripts", "e2e", ".github/workflows"):
            for parent, dirs, names in os.walk(ROOT / folder):
                dirs[:] = [d for d in dirs if d not in {"node_modules", "artifacts", "__pycache__"}]
                for name in names:
                    path = Path(parent) / name
                    if path.suffix in {".py", ".cjs", ".mjs", ".js", ".ts", ".go", ".sh", ".zsh",
                                       ".applescript", ".ps1", ".yml", ".yaml"}:
                        files.append(path)
        errors = [error for path in files if path != Path(__file__).resolve() and not path.is_symlink()
                  for error in route_errors(path, path.read_text(encoding="utf-8"))]
        self.assertFalse(errors, "\n".join(errors))

    def test_old_personal_route_and_duplicate_sender(self):
        for command in ("aicat messages send --agent ipad --room '<roomid>' --search-name '测试群' --stdin",
                        'tell application "微信" to activate', 'open -a WeChat', 'searchName = "虾群"'):
            with self.subTest(command=command):
                self.assertTrue(list(route_errors(Path("scripts/other.sh"), command)))
        self.assertFalse(list(route_errors(Path("e2e/fixture.cjs"), 'channels = ["wechat-linux", "wecom-local"]')))


class MiniMessageLint(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.path = Path(tmp.name) / "request.json"
        self.script = self.path.parent / "aicat/scripts/mini-message.py"
        self.script.parent.mkdir(parents=True)
        self.script.write_bytes(SCRIPT.read_bytes())
        self.plugin = self.path.parent / "aicat-wecom-local/send.applescript"
        self.plugin.parent.mkdir()
        self.plugin.write_text('"requireGroup"')
        self.profiles = self.path.parent / "Library/Containers/com.tencent.WeWorkMac/Data/Documents/Profiles"
        self.profiles.mkdir(parents=True)
        (self.profiles / "setting.json").write_text(json.dumps({"CurrentProfile": "1" * 32}))
        self.path.write_text(json.dumps(VALID), encoding="utf-8")
        home = patch.object(Path, "home", return_value=self.path.parent)
        home.start()
        self.addCleanup(home.stop)
        mock = patch("subprocess.run", return_value=subprocess.CompletedProcess([], 0, "submitted\n"))
        self.launch = mock.start()
        self.addCleanup(mock.stop)

    def invoke(self, *args):
        with patch.object(sys, "argv", [str(SCRIPT), str(self.path), *args]), contextlib.redirect_stdout(io.StringIO()):
            runpy.run_path(str(self.script), run_name="__main__")

    def test_invalid_routes_are_rejected_at_preflight(self):
        for change in ({"channel": "wechat-linux"}, {"searchName": "webox.test"}, {"searchName": "测试群"},
                       {"searchName": "虾群 "}, {"text": ""}, {"text": "\0"}, {"text": "虾" * 1334},
                       {"client": "WeChat"}, {"text": ["a", "b"]}):
            with self.subTest(change=list(change)), self.assertRaisesRegex(SystemExit, RULE):
                self.path.write_text(json.dumps({**VALID, **change}), encoding="utf-8")
                self.invoke()
        self.launch.assert_not_called()

    def test_exact_flag_and_checked_file_required(self):
        with self.assertRaisesRegex(SystemExit, RULE):
            self.invoke("--send")
        self.invoke()
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            self.invoke("--s")
        self.path.write_text(json.dumps({**VALID, "text": "不同的内容"}), encoding="utf-8")
        with self.assertRaisesRegex(SystemExit, RULE):
            self.invoke("--send")
        self.launch.assert_not_called()

    def test_duplicate_fields_and_copied_request(self):
        self.path.write_text('{"channel":"wechat-linux",' + json.dumps(VALID)[1:], encoding="utf-8")
        with self.assertRaisesRegex(SystemExit, RULE):
            self.invoke()
        self.path.write_text(json.dumps(VALID), encoding="utf-8")
        self.invoke()
        self.path = self.path.rename(self.path.with_name("other.json"))
        with self.assertRaisesRegex(SystemExit, RULE):
            self.invoke("--send")
        self.launch.assert_not_called()

    def test_one_attempt_per_check(self):
        self.invoke()
        self.launch.assert_not_called()
        self.invoke("--send")
        with self.assertRaisesRegex(SystemExit, RULE):
            self.invoke("--send")
        self.launch.assert_called_once()
        self.assertEqual(self.launch.call_args.args[0], ["/usr/bin/osascript", str(self.plugin.resolve())])
        self.assertEqual(json.loads(self.launch.call_args.kwargs["input"]), {
            "searchName": VALID["searchName"], "text": VALID["text"], "requireGroup": True,
            "profile": {"profiles": str(self.profiles), "selection": "1" * 32},
        })

    def test_unprotected_plugin_is_rejected(self):
        self.plugin.write_text("old version")
        self.invoke()
        with self.assertRaisesRegex(SystemExit, "未发送"):
            self.invoke("--send")
        self.launch.assert_not_called()

    def test_draft_error_is_identifiable_without_disclosing_input(self):
        self.invoke()
        self.launch.return_value = subprocess.CompletedProcess([], 1, "", "EXISTING_DRAFT: private draft")
        with self.assertRaisesRegex(SystemExit, "EXISTING_DRAFT") as result:
            self.invoke("--send")
        self.assertNotIn("private draft", str(result.exception))

    def test_check_target_has_no_message(self):
        self.invoke("--check-target")
        payload = json.loads(self.launch.call_args.kwargs["input"])
        self.assertEqual(payload["text"], "")
        self.assertTrue(payload["requireGroup"])
        self.assertNotIn("filePath", payload)
        with self.assertRaisesRegex(SystemExit, "缺少有效检查"):
            self.invoke("--send")
        self.launch.assert_called_once()

    def test_concurrent_attempts_cannot_share_a_check(self):
        checked_text = runpy.run_path(str(SCRIPT))["checked_text"]
        checked_text(self.path, False)

        def claim(_):
            try:
                return checked_text(self.path, True)
            except SystemExit as exc:
                self.assertIn(RULE, str(exc))
                return None

        with ThreadPoolExecutor(max_workers=4) as pool:
            self.assertCountEqual(pool.map(claim, range(4)), [VALID["text"], None, None, None])
        self.launch.assert_not_called()

    def test_work_screen_blocks_foreground_script(self):
        self.invoke()
        with (Path.home() / "Library/Caches/aicat/desktop.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            with self.assertRaisesRegex(SystemExit, "工作屏"):
                self.invoke("--send")
        self.launch.assert_not_called()

    def test_uncertain_delivery_consumes_check(self):
        self.launch.side_effect = [
            subprocess.TimeoutExpired("osascript", 30),
            subprocess.CompletedProcess([], 1, "", "EXISTING_DRAFT"),
            subprocess.CompletedProcess([], 0, "unknown"),
        ]
        for attempt in range(1, 4):
            self.invoke()
            with self.assertRaisesRegex(SystemExit, "入站"):
                self.invoke("--send")
            with self.assertRaisesRegex(SystemExit, RULE):
                self.invoke("--send")
            self.assertEqual(self.launch.call_count, attempt)


if __name__ == "__main__":
    unittest.main()
