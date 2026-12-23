"""预检 mini 验收消息。默认不发送，只有用户明确要求时才可发送。"""
import argparse
import fcntl
from hashlib import sha256
import json
import re
from pathlib import Path
import subprocess
import sys
import tempfile

RULE = "AICAT-MSG-001"
CHANNEL = "wecom-local"
GROUP = "虾群"


def lint(request):
    if (not isinstance(request, dict) or set(request) != {"channel", "searchName", "text"}
            or request["channel"] != CHANNEL or request["searchName"] != GROUP):
        raise ValueError(f"仅允许通过企业微信脚本向{GROUP}发送一条文本消息")
    text = request["text"]
    if not isinstance(text, str) or not text.strip() or "\0" in text or len(text.encode()) > 4000:
        raise ValueError("消息必须是非空的单条文本，最多 4000 字节")


def plugin_request(text):
    script = Path(__file__).resolve().parents[2] / "aicat-wecom-local/send.applescript"
    if not script.is_file() or '"requireGroup"' not in script.read_text(encoding="utf-8"):
        sys.exit(f"{RULE} 需要同级 aicat-wecom-local 仓库中支持群校验的 send.applescript。未发送。")
    profiles = Path.home() / "Library/Containers/com.tencent.WeWorkMac/Data/Documents/Profiles"
    selection = json.loads((profiles / "setting.json").read_text(encoding="utf-8")).get("CurrentProfile")
    if not isinstance(selection, str) or not re.fullmatch(r"[0-9a-fA-F]{32}", selection):
        sys.exit(f"{RULE} 无法确认企业微信当前账号。未发送。")
    return script, json.dumps({
        "searchName": GROUP, "text": text, "requireGroup": True,
        "profile": {"profiles": str(profiles), "selection": selection},
    }, ensure_ascii=False)


def unique_fields(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("请求字段不能重复")
    return result


def checked_text(path, send, check_target=False):
    raw = path.read_bytes()
    request = json.loads(raw.decode("utf-8"), object_pairs_hook=unique_fields)
    lint(request)

    cache = Path.home() / "Library/Caches/aicat/mini-message"
    cache.mkdir(parents=True, mode=0o700, exist_ok=True)
    if check_target:
        return ""
    ticket = cache / sha256(bytes(path.resolve())).hexdigest()
    digest = sha256(raw).digest()
    # Rename before launching the client. Even a timeout must not make the same check reusable.
    with tempfile.TemporaryDirectory(dir=cache) as tmp:
        claim = Path(tmp) / "check"
        if not send:
            claim.write_bytes(digest)
            claim.replace(ticket)
            return
        try:
            ticket.replace(claim)
        except FileNotFoundError:
            sys.exit(f"{RULE} 缺少有效检查或已经尝试发送。先核对 mini 入站记录，勿重发。")
        if claim.read_bytes() != digest:
            sys.exit(f"{RULE} 请求已改变，请去掉 --send 重新检查")
    return request["text"]


def main():
    example = json.dumps({"channel": CHANNEL, "searchName": GROUP, "text": "测试内容"}, ensure_ascii=False)
    parser = argparse.ArgumentParser(
        description=__doc__, allow_abbrev=False, formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog=f"请求示例\n  {example}\n\n先不带 --send 预检，确认后对原文件加 --send 执行一次。\n"
               "超时也会消耗本次预检。回执不明先核对 mini 入站记录，勿重发。",
    )
    parser.add_argument("request", type=Path, metavar="请求.json", help="UTF-8 JSON 文件")
    action = parser.add_mutually_exclusive_group()
    action.add_argument("--send", action="store_true", help="提交已预检且内容未变的消息")
    action.add_argument("--check-target", action="store_true", help="通过插件打开并核对目标群和空输入框，不发送")
    args = parser.parse_args()
    try:
        text = checked_text(args.request, args.send, args.check_target)
    except (ValueError, OSError) as exc:
        sys.exit(f"{RULE} {exc}")
    if not args.send and not args.check_target:
        print(f"{RULE} OK · 企业微信 / {GROUP} · 未发送")
        return

    lock_path = Path.home() / "Library/Caches/aicat/desktop.lock"
    try:
        lock = lock_path.open("a")
    except OSError:
        sys.exit(f"{RULE} 无法独占桌面，工作屏或其他脚本可能正在运行。未发送。")
    uncertain = f"{RULE} 未确认发送结果，先核对 mini 入站记录，勿重发或切换客户端"
    if args.check_target:
        uncertain = f"{RULE} 未能确认目标群或空输入框，未发送"
    try:
        with lock:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except OSError:
                sys.exit(f"{RULE} 工作屏或其他脚本正在运行。未发送。")
            try:
                script, payload = plugin_request(text)
            except (OSError, ValueError):
                sys.exit(f"{RULE} 无法读取企业微信插件或账号配置。未发送。")
            result = subprocess.run(["/usr/bin/osascript", str(script)], input=payload,
                                    text=True, capture_output=True, timeout=30)
    except (OSError, subprocess.TimeoutExpired):
        sys.exit(uncertain)
    if result.returncode != 0 or result.stdout.strip() != "submitted":
        reason = re.search(r"\b[A-Z][A-Z_]{3,}\b|\(-?\d+\)", result.stderr or "")
        sys.exit(f"{uncertain}（{reason[0]}）" if reason else uncertain)
    if args.check_target:
        print(f"{RULE} 已核对企业微信 / {GROUP} 和空输入框，未发送")
    else:
        print(f"{RULE} 已提交给企业微信，送达以 mini 入站记录为准")


if __name__ == "__main__":
    main()
