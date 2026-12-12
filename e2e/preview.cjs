const fs = require("node:fs");
const path = require("node:path");
const crypto = require("node:crypto");
const assert = require("node:assert/strict");
const net = require("node:net");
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

function startDesktop(binary, { home, previewFile, osState, log }) {
  return spawn(binary, ["--home", home], {
    env: {
      ...process.env,
      AICAT_E2E_BACKGROUND: "1",
      AICAT_E2E_PREVIEW: previewFile,
      AICAT_E2E_OS_STATE: osState,
    },
    stdio: ["ignore", log, log],
  });
}

async function waitForPreview(proc, previewFile, timeout) {
  const deadline = Date.now() + timeout;
  while (!fs.existsSync(previewFile)) {
    if (proc.exitCode !== null || Date.now() > deadline)
      throw Error("Preview unavailable");
    await pause(100);
  }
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
  const log = fs.openSync(path.join(root, "app.log"), "w");
  let proc, browser;
  try {
    try {
      proc = startDesktop(binary, { home, previewFile, osState, log });
    } finally {
      fs.closeSync(log);
    }
    await waitForPreview(proc, previewFile, 30000);
    browser = await launchBrowser();
    const url = fs.readFileSync(previewFile, "utf8");
    await check({ browser, url, root, report });
    assert.deepEqual(report.errors, []);
    report.passed = true;
  } catch (error) {
    report.error = error.stack;
  } finally {
    await browser?.close().catch((error) => {
      report.passed = false;
      report.error ??= error.stack;
    });
    if (proc && proc.exitCode === null && proc.signalCode === null) {
      const exited = new Promise((resolve) => proc.once("exit", resolve));
      proc.kill("SIGTERM");
      await Promise.race([exited, pause(5000, undefined, { ref: false })]);
      if (proc.exitCode === null) proc.kill("SIGKILL");
    }
    fs.writeFileSync(
      path.join(root, "report.json"),
      JSON.stringify(report, null, 2) + "\n",
    );
    console.log(JSON.stringify({ root, ...report }, null, 2));
    process.exitCode = report.passed ? 0 : 1;
  }
}

module.exports = { freePort, startDesktop, waitForPreview, launchBrowser, runPreview };
