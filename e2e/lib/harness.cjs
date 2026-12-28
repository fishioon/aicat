const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const net = require("node:net");
const path = require("node:path");
const { execFileSync, spawn } = require("node:child_process");
const { once } = require("node:events");
const { setTimeout: pause } = require("node:timers/promises");
const { gitEnv } = require("./cli-env.cjs");
const { textRequest } = require("../fixtures/http.cjs");
const { settled, setLocale, pbpaste, expectClipboard, openRoom } = require("./ui.cjs");

const sha256 = (file) => crypto.createHash("sha256").update(fs.readFileSync(file)).digest("hex");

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

function startDesktop(binary, {
  home, previewFile, osState, env, args = [], parentEnv = process.env,
  logFile = "app.log", append = false,
}) {
  const log = fs.openSync(path.join(path.dirname(previewFile), logFile), append ? "a" : "w");
  try {
    return spawn(binary, ["--home", home, ...args], {
      env: {
        ...parentEnv, ...env, ...gitEnv, AICAT_TEST_PROVIDER_KEY: undefined,
        AICAT_E2E_BACKGROUND: "1", AICAT_E2E_PREVIEW: previewFile, AICAT_E2E_OS_STATE: osState,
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

function launchBrowser() {
  const { chromium } = require(process.env.AICAT_PLAYWRIGHT || "playwright");
  return chromium.launch({
    headless: true,
    executablePath: process.env.AICAT_CHROMIUM || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  });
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

function updateFixture(stateFile, update) {
  return JSON.parse(
    execFileSync("python3", [path.join(__dirname, "..", "os-fixture.py"), stateFile], {
      input: JSON.stringify(update),
      encoding: "utf8",
      timeout: 5000,
    }),
  );
}

async function runE2E(opts, verify) {
  const {
    scenario = path.basename(process.argv[1], ".cjs"),
    fixture = { services: [], trusted: false, recordProxyWrites: true },
    config,
    upstream: withUpstream = false,
    browser: withBrowser = true,
    viewport = { width: 1180, height: 900 },
    env,
    autoLaunch = true,
    timeout = 30000,
  } = opts || {};

  const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
  const root = path.resolve(process.argv[3] || fs.mkdtempSync(`build/${scenario}-`));
  fs.rmSync(root, { recursive: true, force: true });
  const home = path.join(root, "home");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  const stateFile = path.join(root, "os-state.json");
  const previewFile = path.join(root, "preview-url");
  fs.writeFileSync(stateFile, JSON.stringify(fixture), { mode: 0o600 });

  const proxyPort = await freePort();
  if (config !== undefined) {
    fs.writeFileSync(
      path.join(home, "aicat.yaml"),
      `gateway:\n  addr: 127.0.0.1:${proxyPort}\n${config}ui:\n  language: zh-Hans\n  theme: light\n`,
      { mode: 0o600 },
    );
  }

  const report = { passed: false, scenario, binary, binarySHA256: sha256(binary), checks: [], errors: [] };
  const check = (label) => report.checks.push(label);
  let proc, browser, page, upstream, fixturePort, callRPC;

  const request = (target, reqOpts) => textRequest(proxyPort, target, { timeout: 5000, ...reqOpts });
  const preview = (pathname, body) => {
    const addr = new URL(fs.readFileSync(previewFile, "utf8"));
    return textRequest(addr.port, pathname, {
      host: addr.hostname,
      method: body ? "POST" : "GET",
      headers: { "X-Aicat-Preview": addr.searchParams.get("token"), "Content-Type": "application/json" },
      body: body ? JSON.stringify(body) : undefined,
      timeout: 5000,
    });
  };
  const stop = async () => {
    if (!proc) return;
    const child = proc;
    proc = undefined;
    await stopDesktop(child, 15000);
    assert.equal(child.exitCode, 0, "background application exits cleanly");
  };
  const launch = async ({ configuredListener = config !== undefined, extraEnv, waitOverview = true } = {}) => {
    fs.rmSync(previewFile, { force: true });
    const parentEnv = { ...process.env };
    delete parentEnv.MYGO_AUTOMATION;
    proc = startDesktop(binary, {
      home, previewFile, osState: stateFile, append: true, parentEnv,
      env: { ...env, ...extraEnv },
      args: configuredListener ? [] : ["--addr", "127.0.0.1:" + proxyPort],
    });
    const url = await waitForPreview(proc, previewFile, timeout);
    callRPC = desktopRPC(url);
    await wait(async () => (await callRPC("State")).gateway.state === "ready", timeout);
    if (page) {
      await page.goto(url);
      await page.waitForFunction(() => !!window.desktop?.state());
      if (waitOverview) await page.locator("#overview").waitFor();
    }
    return url;
  };

  try {
    if (withUpstream) {
      const handler = typeof withUpstream === "function" ? withUpstream : (req, res) => {
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ path: req.url, ok: true }));
      };
      upstream = http.createServer(handler);
      await new Promise((r) => upstream.listen(0, "127.0.0.1", r));
      fixturePort = upstream.address().port;
    }
    if (withBrowser) {
      browser = await launchBrowser();
      page = await browser.newPage({ viewport });
      page.on("pageerror", (e) => report.errors.push(e.message));
    }
    let url;
    if (autoLaunch) url = await launch();

    const ctx = {
      binary, root, home, stateFile, previewFile, proxyPort, fixturePort,
      browser, page, url, report, check, errors: report.errors,
      launch, stop, preview, wait,
      rpc: (method, ...args) => callRPC(method, args),
      request: (_port, target) => request(target ?? _port),
      navigate: (route) => page.locator("#nav-" + route).click(),
      settled: () => settled(page),
      shot: (name) => page.screenshot({ path: path.join(root, name + ".png") }),
      current: () => page.evaluate(() => window.desktop.state()),
      state: () => page.evaluate(() => window.desktop.state()),
      fixture: (update) => updateFixture(stateFile, update),
      setLocale: (lang, theme) => setLocale(page, lang, theme),
      expectClipboard: (trigger, expected) => expectClipboard(page, trigger, expected, wait),
      openRoom: (id) => openRoom(page, id),
      api: async () => {
        const res = await request("/api/traffic?limit=2000");
        assert.equal(res.status, 200);
        return JSON.parse(res.data).items;
      },
      send: async (p) => {
        const res = await request(`http://127.0.0.1:${fixturePort}${p}`);
        assert.equal(res.status, 200);
        return res;
      },
    };
    const result = await verify(ctx);
    if (result && typeof result === "object") Object.assign(report, { result });
    assert.deepEqual(report.errors, []);
    report.passed = true;
  } catch (error) {
    report.error = error.stack;
    if (page) await page.screenshot({ path: path.join(root, "failure.png") }).catch(() => {});
  } finally {
    await stop().catch((e) => { report.passed = false; report.cleanupError = e.stack; });
    if (browser) await browser.close().catch(() => {});
    if (upstream) await new Promise((r) => upstream.close(r));
    fs.writeFileSync(path.join(root, "report.json"), JSON.stringify(report, null, 2) + "\n");
    console.log(JSON.stringify({ passed: report.passed, artifacts: root, error: report.error }));
    if (!report.passed) process.exitCode = 1;
  }
}

module.exports = {
  runE2E, roomDesktop, freePort, wait, sleep: pause, sha256,
  startDesktop, waitForPreview, stopDesktop, desktopRPC, launchBrowser, updateFixture,
  settled, setLocale, pbpaste, expectClipboard, openRoom,
};
