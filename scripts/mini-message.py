"""预检 mini 验收消息。默认不发送，只有用户明确要求时才可发送。"""
import argparse
import fcntl
from hashlib import sha256
import json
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


SCRIPT = f'property targetGroup : "{GROUP}"\n' + r'''
on checkTarget()
    tell application "System Events" to tell process "企业微信"
        if bundle identifier is not "com.tencent.WeWorkMac" or not frontmost then error "NOT_WECOM"
        if name of front window is not "企业微信" then error "WRONG_WINDOW"
        set pane to last splitter group of splitter group 1 of front window
        if value of text field 2 of pane is not my targetGroup then error "WRONG_GROUP"
        if value of static text 1 of pane does not contain "群主" then error "NOT_GROUP"
        set box to value of attribute "AXFocusedUIElement"
        if role of box is not "AXTextArea" then error "NOT_COMPOSER"
        return value of box as text
    end tell
end checkTarget

on run argv
    set msg to item 1 of argv
    tell application id "com.tencent.WeWorkMac" to activate
    delay 0.5
    tell application "System Events" to tell process "企业微信"
        if bundle identifier is not "com.tencent.WeWorkMac" or not frontmost then error "NOT_WECOM"
        if name of front window is not "企业微信" then error "WRONG_WINDOW"
        set pane to last splitter group of splitter group 1 of front window
        if value of text field 2 of pane is not my targetGroup then
            keystroke "f" using command down
            delay 0.5
            if not frontmost or name of front window is not "企业微信" or not focused of text field 1 of pane then error "NO_SEARCH_FOCUS"
            set value of text field 1 of pane to my targetGroup
            delay 1
            if not frontmost or name of front window is not "企业微信" or not focused of text field 1 of pane or value of text field 1 of pane is not my targetGroup then error "SEARCH_MISMATCH"
            key code 36
            delay 1.5
        end if
    end tell
    if my checkTarget() is not "" then error "EXISTING_DRAFT"
    set previousClip to the clipboard
    try
        set the clipboard to msg
        if my checkTarget() is not "" then error "EXISTING_DRAFT"
        tell application "System Events" to tell process "企业微信" to keystroke "v" using command down
        delay 0.6
        considering case, diacriticals, punctuation and white space
            if my checkTarget() is not msg then error "DRAFT_MISMATCH"
        end considering
        tell application "System Events" to tell process "企业微信" to key code 36
    on error e
        set the clipboard to previousClip
        error e
    end try
    set the clipboard to previousClip
    return "submitted"
end run
'''


def unique_fields(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("请求字段不能重复")
    return result


def checked_text(path, send):
    raw = path.read_bytes()
    request = json.loads(raw.decode("utf-8"), object_pairs_hook=unique_fields)
    lint(request)

    cache = Path.home() / "Library/Caches/aicat/mini-message"
    cache.mkdir(parents=True, mode=0o700, exist_ok=True)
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
    parser.add_argument("--send", action="store_true", help="提交已预检且内容未变的消息")
    args = parser.parse_args()
    try:
        text = checked_text(args.request, args.send)
    except (ValueError, OSError) as exc:
        sys.exit(f"{RULE} {exc}")
    if not args.send:
        print(f"{RULE} OK · 企业微信 / {GROUP} · 未发送")
        return

    lock_path = Path.home() / "Library/Caches/aicat/desktop.lock"
    try:
        lock = lock_path.open("a")
    except OSError:
        sys.exit(f"{RULE} 无法独占桌面，工作屏或其他脚本可能正在运行。未发送。")
    uncertain = f"{RULE} 未确认发送结果，先核对 mini 入站记录，勿重发或切换客户端"
    try:
        with lock:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except OSError:
                sys.exit(f"{RULE} 工作屏或其他脚本正在运行。未发送。")
            result = subprocess.run(["/usr/bin/osascript", "-", text], input=SCRIPT,
                                    text=True, capture_output=True, timeout=30)
    except (OSError, subprocess.TimeoutExpired):
        sys.exit(uncertain)
    if result.returncode != 0 or result.stdout.strip() != "submitted":
        sys.exit(uncertain)
    print(f"{RULE} 已提交给企业微信，送达以 mini 入站记录为准")


if __name__ == "__main__":
    main()
