const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { execFileSync } = require("node:child_process");
const { runE2E } = require("./lib/harness.cjs");

const bundle = "ai.netcat.aicat.workscreen-fixture";
runE2E(
  {
    scenario: "work-screen",
    config:
      "systemProxy:\n  enabled: false\nextensions:\n  codex:\n    enabled: false\n",
  },
  async ({ page, rpc, shot, wait, check, root }) => {
    assert.equal(
      await rpc("WorkScreenTarget", bundle),
      null,
      "requires an idle workscreencheck build",
    );
    const app = path.join(root, "Fixture.app");
    const executable = path.join(app, "Contents/MacOS/Fixture");
    const pidfile = path.join(root, "pid");
    fs.mkdirSync(path.dirname(executable), { recursive: true });
    fs.writeFileSync(
      path.join(app, "Contents/Info.plist"),
      `<plist version="1.0"><dict>
      <key>CFBundleIdentifier</key><string>${bundle}</string>
      <key>CFBundleName</key><string>WorkScreen Fixture</string>
      <key>CFBundleExecutable</key><string>Fixture</string>
      <key>CFBundlePackageType</key><string>APPL</string><key>LSUIElement</key><true/>
    </dict></plist>`,
    );
    execFileSync("clang", [
      "-fobjc-arc",
      "-framework",
      "AppKit",
      "e2e/fixtures/work-screen.m",
      "-o",
      executable,
    ]);
    execFileSync("/usr/bin/open", [
      "-g",
      "-n",
      "--env",
      "FIXTURE_PID=" + pidfile,
      app,
    ]);
    const pid = await wait(() => Number(fs.readFileSync(pidfile)));
    const read = () =>
      JSON.parse(
        execFileSync("/usr/bin/osascript", [
          "-l",
          "JavaScript",
          "e2e/fixtures/work-screen-info.js",
          String(pid),
        ]),
      );
    try {
      const before = await wait(() => {
        const state = read();
        return state.bounds.Width === 360 && state.bounds.X === 150 && state;
      });
      const initial = await rpc("WorkScreen");
      assert(initial.accessibility && initial.supported);
      assert.deepEqual(
        initial.apps.map((a) => a.bundleID),
        [bundle],
      );
      await page.keyboard.press("Meta+,");
      await page.locator("#work-screen-app").selectOption(bundle);
      await shot("before");
      const toggle = page.locator("#work-screen-toggle");
      await toggle.click();
      await wait(async () => !(await toggle.isDisabled()), 20000);
      const state = await rpc("WorkScreen");
      assert(
        state.ready && state.session && state.windows === 1 && !state.problem,
        JSON.stringify(state),
      );
      await shot("after");
      await rpc("ChangeWorkScreen", "move", bundle);
      const moved = read();
      assert.equal(moved.screens.length, before.screens.length + 1);
      const work = moved.screens.find((s) => !before.screens.some((b) => b.id === s.id));
      assert(work, "missing newly created virtual display");
      assert.equal(moved.bounds.Y - work.bounds.origin.y, 30);
      assert.notDeepEqual(moved.bounds, before.bounds);
      assert.equal(moved.clip, before.clip);
      assert.equal(moved.front, before.front);
      check("Moved selected window to the virtual display without changing foreground or clipboard");
      await toggle.click();
      await wait(async () => !(await toggle.isDisabled()), 20000);
      assert.equal((await rpc("WorkScreen")).session, false);
      assert.deepEqual(read(), before);
      check("Restored window ID, bounds, focus, clipboard counter and display inventory");
    } finally {
      try {
        await rpc("ChangeWorkScreen", "stop", "");
      } finally {
        process.kill(pid);
      }
    }
  },
);
