const fs = require("node:fs");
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

module.exports = { freePort, startDesktop, waitForPreview, launchBrowser };
