#!/usr/bin/env python3
"""Sign a daily macOS build or submit and finish a notarized public release."""
import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import plistlib
import re
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
APP_ID = "ai.netcat.aicat"
MAIN = "Contents/MacOS/aicat"
BUN = "Contents/Resources/channel-host/bun"
ENTITLEMENTS = {
    MAIN: {"com.apple.security.automation.apple-events": True},
    BUN: {
        "com.apple.security.cs.allow-jit": True,
        "com.apple.security.cs.disable-library-validation": True,
    },
}


def check(condition, message):
    if not condition:
        raise SystemExit(message)


def output(*args):
    return subprocess.check_output(args, stderr=subprocess.STDOUT, text=True).strip()


def run(*args, **options):
    subprocess.run(args, check=True, **options)


def plist(path):
    return plistlib.loads(path.read_bytes())


def write_plist(path, value):
    path.write_bytes(plistlib.dumps(value))


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def minimum_system(app):
    versions = []
    for relative in (MAIN, BUN):
        binary = app / relative
        check(output("lipo", "-archs", binary) == "arm64", f"Unexpected architecture: {relative}")
        build = output("xcrun", "vtool", "-show-build", binary)
        minimum = re.search(r"platform\s+MACOS\s+minos\s+([\d.]+)", build)
        check(minimum, f"Missing macOS version on {relative}")
        versions.append(tuple(map(int, minimum[1].split("."))))
    major, minor, patch, *_ = (*max(versions), 0, 0)
    return f"{major}.{minor}" + (f".{patch}" if patch else "")


def bundle_info(app, version):
    info = plist(ROOT / "packaging/darwin/Info.plist")
    info.update(CFBundleVersion=version, CFBundleShortVersionString=version,
                LSMinimumSystemVersion=minimum_system(app))
    write_plist(app / "Contents/Info.plist", info)


def verify_app(app, revision, team, build):
    info = plist(app / "Contents/Info.plist")
    check(info["CFBundleIdentifier"] == APP_ID and info["CFBundleVersion"] == build
          and info["AicatRevision"] == revision, "Unexpected app identity or revision")
    check(info["LSMinimumSystemVersion"] == minimum_system(app), "Deployment target mismatch")
    result = {}
    for relative, expected in ENTITLEMENTS.items():
        binary = app / relative
        run("codesign", "--verify", "--strict", binary)
        signature = output("codesign", "-dv", "--verbose=4", binary)
        for field in ("Authority=Developer ID Application:", f"TeamIdentifier={team}",
                      "Timestamp=", "(runtime)"):
            check(field in signature, f"{relative} lacks {field}")
        permissions = subprocess.check_output(
            ["codesign", "-d", "--xml", "--entitlements", "-", binary], stderr=subprocess.DEVNULL)
        check(plistlib.loads(permissions) == expected, f"Unexpected entitlements on {relative}")
        result[relative] = digest(binary)
    run("codesign", "--verify", "--deep", "--strict", app)
    check(output(app / MAIN, "--version") == "aicat " + info["CFBundleShortVersionString"],
          "Executable version mismatch")
    check(output(app / BUN, "-p", "Bun.version") ==
          json.loads((app / BUN).with_name("manifest.json").read_text())["bun"],
          "Bun version mismatch")
    result.update(revision=revision, version=info["CFBundleShortVersionString"], build=build, team=team)
    return result


def build_signed(directory, app, team, build):
    check(re.fullmatch(r"[A-Z0-9]{10}", team), "Specify the Apple team ID")
    check(re.fullmatch(r"[1-9][0-9]{0,3}(?:\.[0-9]{1,2}){2}", build), "Invalid build number")
    identities = re.findall(
        r'([A-Fa-f0-9]{40}) "(Developer ID Application: [^"]+ \(' + team + r'\))"',
        output("security", "find-identity", "-v", "-p", "codesigning"))
    check(len(identities) == 1, "Expected one valid Developer ID Application identity for this team")
    fingerprint, name = identities[0]
    initial_status = output("git", "status", "--porcelain")
    revision = output("git", "rev-parse", "HEAD")
    directory.mkdir(parents=True, exist_ok=False)
    print(f"Build directory: {directory}", flush=True)
    (directory / "revision.txt").write_text(revision + "\n")
    # Rebuild even if an earlier developer build left a .ready stamp.
    run("node", "runtime/channel-host/prepare.mjs", env={k: v for k, v in os.environ.items() if k != "AICAT_BUILD_BUN"})
    run("make", "verify")
    check(initial_status == output("git", "status", "--porcelain") and revision == output("git", "rev-parse", "HEAD"),
          "Sources changed during build")
    app.parent.mkdir(parents=True, exist_ok=True)
    run("ditto", "build/desktop/aicat.app", app)
    check(not any(f.is_symlink() for f in app.rglob("*")), "Unexpected symlink in bundle")
    executables = {f for f in app.rglob("*") if f.is_file() and f.stat().st_mode & 0o111}
    check(executables == {app / MAIN, app / BUN}, "Unexpected executables in bundle")
    check(f"vcs.revision={revision}" in output("go", "version", "-m", app / MAIN),
          "Binary was built from another commit")
    path = app / "Contents/Info.plist"
    info = plist(path)
    check(info["CFBundleIdentifier"] == APP_ID, "Unexpected product")
    info.update(CFBundleVersion=build, CFBundleSupportedPlatforms=["MacOSX"],
                DTPlatformName="macosx", AicatRevision=revision)
    write_plist(path, info)
    for relative, identifier, target in [(BUN, APP_ID + ".channel-host.bun", app / BUN),
                                         (MAIN, APP_ID, app)]:
        entitlements = directory / (Path(relative).name + ".plist")
        write_plist(entitlements, ENTITLEMENTS[relative])
        run("codesign", "--force", "--options", "runtime", "--timestamp",
            "--entitlements", entitlements, "--identifier", identifier, "--sign", fingerprint, target)
    metadata = verify_app(app, revision, team, build)
    return metadata, fingerprint, name


def daily(directory, team, build):
    app = directory / "aicat.app"
    metadata, _, _ = build_signed(directory, app, team, build)
    package(directory, app, metadata, notarized=False)


def submit(directory, team, build):
    archive = directory / "aicat.xcarchive"
    app = archive / "Products/Applications/aicat.app"
    metadata, fingerprint, name = build_signed(directory, app, team, build)
    write_plist(archive / "Info.plist", {
        "ApplicationProperties": {
            "ApplicationPath": "Applications/aicat.app", "Architectures": ["arm64"],
            "CFBundleIdentifier": APP_ID, "CFBundleShortVersionString": metadata["version"],
            "CFBundleVersion": build, "SigningIdentity": name, "Team": team,
        },
        "ArchiveVersion": 2, "Name": "aicat", "SchemeName": "aicat",
        "CreationDate": datetime.datetime.now(datetime.timezone.utc).replace(tzinfo=None),
    })
    options = directory / "Export.plist"
    write_plist(options, dict(method="developer-id", destination="upload", signingStyle="manual",
                              signingCertificate=fingerprint, teamID=team, uploadSymbols=False,
                              stripSwiftSymbols=False))
    run("xcodebuild", "-exportArchive", "-archivePath", archive,
        "-exportPath", directory / "export", "-exportOptionsPlist", options)


def finish(directory, wait):
    archive = directory / "aicat.xcarchive"
    check((archive / "Info.plist").is_file() and (directory / "Export.plist").is_file(),
          "finish requires a public submission directory created by submit")
    revision = (directory / "revision.txt").read_text().strip()
    options = plist(directory / "Export.plist")
    team = options["teamID"]
    properties = plist(archive / "Info.plist")["ApplicationProperties"]
    check(properties["Team"] == team and properties["CFBundleIdentifier"] == APP_ID,
          "Archive metadata mismatch")
    build = properties["CFBundleVersion"]
    dest = directory / "notarized"
    app = dest / "aicat.app"
    deadline = time.monotonic() + wait
    while not app.exists():
        result = subprocess.run(["xcodebuild", "-exportNotarizedApp", "-archivePath", archive,
                                 "-exportPath", dest], text=True, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT)
        (directory / "notarization.log").write_text(result.stdout)
        if result.returncode == 0:
            check(app.is_dir(), f"Expected {app}")
            break
        check("processing and not ready" in result.stdout.lower(), result.stdout)
        if time.monotonic() >= deadline:
            print(f"Apple is processing the upload. Resume with finish {directory}", file=sys.stderr)
            sys.exit(2)
        time.sleep(min(30, max(0, deadline - time.monotonic())))
    if subprocess.run(["xcrun", "stapler", "validate", app], capture_output=True).returncode:
        run("xcrun", "stapler", "staple", app)
    run("xcrun", "stapler", "validate", app)
    assessment = output("spctl", "-a", "-vv", "-t", "execute", app)
    check("accepted" in assessment and "Notarized Developer ID" in assessment, assessment)
    metadata = verify_app(app, revision, team, build)
    package(directory, app, metadata, notarized=True)


def package(directory, app, metadata, *, notarized):
    stem = "release" if notarized else "daily"
    bundle = directory / f"{stem}.zip"
    manifest = directory / f"{stem}.json"
    if bundle.exists() and manifest.is_file():
        old = json.loads(manifest.read_text())
        if (old.get("archive") == digest(bundle) and old.get("notarized", True) is notarized
                and all(old.get(key) == value for key, value in metadata.items())):
            print(f"{bundle}\nSHA-256 {old['archive']}")
            return
    temp = directory / f"{stem}.tmp.zip"
    run("ditto", "-c", "-k", "--sequesterRsrc", "--keepParent", app, temp)
    temp.replace(bundle)
    metadata = dict(metadata, notarized=notarized, archive=digest(bundle))
    manifest.write_text(json.dumps(metadata, indent=2) + "\n")
    print(f"{bundle}\nSHA-256 {metadata['archive']}")


def disk_image(directory, finish):
    release = json.loads((directory / "release.json").read_text())
    check(release["notarized"] is True, "Expected a notarized app")
    app = directory / "notarized/aicat.app"
    metadata = verify_app(app, release["revision"], release["team"], release["build"])
    check(all(release[k] == v for k, v in metadata.items()), "App differs from release.json")
    version = metadata["version"]
    check(re.fullmatch(r"\d+\.\d+\.\d+", version), "Unexpected version")
    final = directory / f"AICat-{version}.dmg"
    pending = directory / "pending" / final.name
    check(not final.exists(), f"Already exported: {final}")
    if finish:
        check(pending.is_file(), "No signed image awaiting notarization")
        run("codesign", "--verify", "--strict", pending)
        run("xcrun", "stapler", "staple", pending)
        run("xcrun", "stapler", "validate", pending)
        run("codesign", "--verify", "--strict", pending)
        run("spctl", "--assess", "-vv", "-t", "open", "--context", "context:primary-signature", pending)
        pending.rename(final)
        final.with_suffix(".dmg.sha256").write_text(f"{digest(final)}  {final.name}\n")
        print(final)
        return

    import dmgbuild
    check(not pending.exists(), f"Reuse the signed image: {pending}")
    run("xcrun", "stapler", "validate", app)
    signing = plist(directory / "Export.plist")
    check(signing["teamID"] == metadata["team"], "Unexpected signing team")
    pending.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=directory) as tmp:
        work = Path(tmp)
        copy = work / app.name
        run("ditto", app, copy)
        run("chmod", "-R", "u+rwX,go+rX,go-w", copy)
        run("codesign", "--verify", "--deep", "--strict", copy)
        run("xcrun", "swift", ROOT / "packaging/darwin/dmg-background.swift", cwd=work)
        image = work / final.name
        dmgbuild.build_dmg(str(image), "AICat", settings={
            "format": "UDZO", "files": [str(copy)], "symlinks": {"Applications": "/Applications"},
            "icon": str(copy / "Contents/Resources/aicat.icns"), "background": str(work / "drag.png"),
            "window_rect": ((180, 150), (600, 340)), "icon_size": 120, "text_size": 14,
            "icon_locations": {app.name: (146, 128), "Applications": (454, 128)},
        })
        run("codesign", "--sign", signing["signingCertificate"], "--timestamp",
            "--identifier", APP_ID + ".dmg", image)
        run("codesign", "--verify", "--strict", image)
        image.rename(pending)
    print(f"Submit this image to Apple for notarization: {pending}")


def parse_args(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    internal = commands.add_parser("daily", help="Sign for local and mini use without notarization")
    public = commands.add_parser("submit", help="Sign and submit a public release to Apple")
    resume = commands.add_parser("finish", help="Export an existing public submission without uploading again")
    for command in (internal, public):
        command.add_argument("--team", required=True)
        command.add_argument("--build", required=True)
    bundle = commands.add_parser("bundle-info", help="Generate Info.plist from the built executables")
    bundle.add_argument("--version", required=True)
    dmg = commands.add_parser("dmg", help="Prepare a signed DMG from a notarized release")
    export = commands.add_parser("finish-dmg", help="Staple and verify a DMG accepted by Apple")
    for command in (internal, public, resume, bundle, dmg, export):
        command.add_argument("directory", type=Path)
    for command in (public, resume):
        command.add_argument("--wait", default=900, type=int, help="Maximum seconds to poll Apple")
    args = parser.parse_args(argv)
    args.directory = args.directory.resolve()
    return args


def execute(args):
    directory = args.directory
    if args.action == "bundle-info":
        return bundle_info(directory, args.version)
    if args.action in ("dmg", "finish-dmg"):
        return disk_image(directory, args.action == "finish-dmg")
    if args.action == "daily":
        return daily(directory, args.team, args.build)
    if args.action == "submit":
        submit(directory, args.team, args.build)
    finish(directory, args.wait)


if __name__ == "__main__":
    options = parse_args()
    check(sys.platform == "darwin" and os.uname().machine == "arm64", "Run on Apple silicon")
    os.chdir(ROOT)
    os.umask(0o077)
    os.environ.pop("SDKROOT", None)
    execute(options)
