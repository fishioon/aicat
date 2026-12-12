const fs = require("node:fs");
const path = require("node:path");
const crypto = require("node:crypto");
const assert = require("node:assert/strict");
const net = require("node:net");
const { once } = require("node:events");
const { spawn } = require("node:child_process");
const { setTimeout: pause } = require("node:timers/promises");

async function freePort() {
  const server = net.createServer();
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  const port = server.address().port;
  await new Promise((resolve) => server.close(resolve));
  return port;
}

function startDesktop(binary, {
  home, previewFile, osState, env, args = [], parentEnv = process.env,
  logFile = "app.log", append = false,
}) {
  const log = fs.openSync(path.join(path.dirname(previewFile), logFile), append ? "a" : "w");
  try {
    return spawn(binary, ["--home", home, ...args], {
      env: {
        ...parentEnv,
        ...env,
        AICAT_E2E_BACKGROUND: "1",
        AICAT_E2E_PREVIEW: previewFile,
        AICAT_E2E_OS_STATE: osState,
      },
      stdio: ["ignore", log, log],
    });
  } finally {
    fs.closeSync(log);
  }
}

async function waitForPreview(proc, previewFile, timeout = 15000) {
  if (!proc.pid) await once(proc, "spawn");
  const deadline = Date.now() + timeout;
  while (Date.now() <= deadline) {
    if (proc.exitCode !== null || proc.signalCode !== null)
      throw Error("App exited before preview: " + (proc.exitCode ?? proc.signalCode));
    if (fs.existsSync(previewFile)) {
      const url = fs.readFileSync(previewFile, "utf8").trim();
      if (url) return url;
    }
    await pause(100);
  }
  throw Error("Preview unavailable");
}

function desktopRPC(preview) {
  const url = new URL(preview);
  const token = url.searchParams.get("token");
  return async (method, args = []) => {
    const response = await fetch(url.origin + "/rpc", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Aicat-Preview": token },
      body: JSON.stringify({ method: "Desktop." + method, args }),
    });
    const value = await response.json();
    if (!response.ok) throw Error(value?.error || JSON.stringify(value));
    return value;
  };
}

async function stopDesktop(proc, timeout = 5000) {
  if (!proc?.pid || proc.exitCode !== null || proc.signalCode !== null) return;
  const exited = new Promise((resolve) => proc.once("exit", resolve));
  proc.kill("SIGTERM");
  await Promise.race([exited, pause(timeout, undefined, { ref: false })]);
  if (proc.exitCode === null && proc.signalCode === null) {
    proc.kill("SIGKILL");
    await exited;
    throw Error("Desktop did not stop within " + timeout + "ms");
  }
}

function roomDesktop(binary, root, home, timeout = 25000) {
  const previewFile = path.join(root, "preview-url");
  const osState = path.join(root, "os-state.json");
  const poll = (fn, ms = timeout) => wait(fn, ms, 70);
  let proc, call;
  async function start(parentEnv) {
    fs.rmSync(previewFile, { force: true });
    proc = startDesktop(binary, { home, previewFile, osState, parentEnv, append: true });
    const preview = await waitForPreview(proc, previewFile, timeout);
    call = desktopRPC(preview);
    await poll(async () => (await call("State")).gateway.state === "ready");
    return preview;
  }
  async function stop() {
    if (!proc) return;
    await stopDesktop(proc, timeout);
    assert.equal(proc.exitCode, 0);
    proc = undefined;
  }
  return { start, stop, wait: poll, rpc: (method, ...args) => call(method, args) };
}

function launchBrowser() {
  const { chromium } = require(process.env.AICAT_PLAYWRIGHT || "playwright");
  return chromium.launch({
    headless: true,
    executablePath: process.env.AICAT_CHROMIUM ||
      "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  });
}

const sha256 = (file) =>
  crypto.createHash("sha256").update(fs.readFileSync(file)).digest("hex");

async function runPreview({ files, config = "" }, check) {
  const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
  const name = path.basename(process.argv[1], ".cjs");
  const root = path.resolve(process.argv[3] || "build/" + name + "-" + Date.now());
  const home = path.join(root, "home");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  const previewFile = path.join(root, "preview-url");
  const osState = path.join(root, "os-state.json");
  const port = await freePort();
  fs.writeFileSync(
    path.join(home, "aicat.yaml"),
    `gateway:\n  addr: 127.0.0.1:${port}\n${config}ui:\n  language: zh-Hans\n  theme: light\n`,
  );
  fs.writeFileSync(osState, JSON.stringify({ services: [], trusted: false }));
  const report = {
    passed: false,
    command: process.argv,
    coverage:
      "Headless Chromium with real Desktop service and hidden native app. Native windows are outside this check.",
    hashes: Object.fromEntries(
      [binary, ...files, path.relative(process.cwd(), process.argv[1]), "e2e/preview.cjs"]
        .map((file) => [file, sha256(file)]),
    ),
    checks: [],
    errors: [],
  };
  return runDesktop({ binary, root, home, previewFile, osState, report }, check);
}

async function wait(fn, ms = 15000, interval = 50) {
  const until = Date.now() + ms;
  let last;
  while (Date.now() < until) {
    try {
      const v = await fn();
      if (v) return v;
    } catch (e) {
      last = e;
    }
    await pause(interval);
  }
  throw new Error("timeout " + (last?.stack || fn));
}
function scenario(name) {
  const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
  const root = path.resolve(process.argv[3] || "build/" + name + "-e2e");
  const home = path.join(root, "home");
  const previewFile = path.join(root, "preview-url");
  const stateFile = path.join(root, "os-state.json");
  fs.rmSync(root, { recursive: true, force: true });
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  const report = {
    passed: false,
    command: process.argv.slice(1),
    binarySHA256: sha256(binary),
    checks: [],
    errors: [],
  };
  const check = (label) => report.checks.push(label);
  function run(test, env) {
    return runDesktop(
      { binary, root, home, previewFile, osState: stateFile, env, report },
      async ({ browser, url }) => {
        const page = await browser.newPage({ viewport: { width: 1180, height: 820 } });
        page.on("pageerror", (error) => report.errors.push(error.message));
        await page.goto(url);
        await page.waitForFunction(() => !!window.desktop?.state());
        const shot = (name) => page.screenshot({ path: path.join(root, name + ".png") });
        const state = () => page.evaluate(() => window.desktop.state());
        await test({ page, shot, state });
      },
    );
  }
  return { root, home, stateFile, check, run };
}

async function runDesktop({ binary, root, home, previewFile, osState, report, env, timeout = 30000 }, check) {
  let proc, browser;
  try {
    proc = startDesktop(binary, { home, previewFile, osState, env });
    const url = await waitForPreview(proc, previewFile, timeout);
    browser = await launchBrowser();
    await check({ browser, url, root, report });
    assert.deepEqual(report.errors, []);
    report.passed = true;
  } catch (error) {
    report.error = error.stack;
  } finally {
    const cleanupError = (error) => {
      report.passed = false;
      report.error ??= error.stack;
    };
    await browser?.close().catch(cleanupError);
    await stopDesktop(proc).catch(cleanupError);
    fs.writeFileSync(
      path.join(root, "report.json"),
      JSON.stringify(report, null, 2) + "\n",
    );
    console.log(JSON.stringify({ root, ...report }, null, 2));
    process.exitCode = report.passed ? 0 : 1;
  }
}

module.exports = {
  scenario, runPreview, runDesktop, roomDesktop,
  launchBrowser, startDesktop, waitForPreview, desktopRPC, stopDesktop,
  wait, sleep: pause, freePort, sha256,
};
