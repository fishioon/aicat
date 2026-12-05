const fs = require("node:fs");
const path = require("node:path");
const { freePort, launchBrowser, startDesktop } = require("../preview.cjs");

const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
async function wait(fn) {
  const deadline = Date.now() + 15000;
  let last;
  while (Date.now() < deadline) {
    try {
      const result = await fn();
      if (result) return result;
    } catch (error) {
      last = error;
    }
    await delay(50);
  }
  throw Error("timeout: " + (last?.stack || fn.toString()));
}

async function runExtensionPage(binary, root, report, verify) {
  const home = path.join(root, "home");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  const previewFile = path.join(root, "preview-url");
  let proc, browser, page, origin, token;
  const errors = [],
    external = [];
  async function rpc(method, args = []) {
    const response = await fetch(origin + "/rpc", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Aicat-Preview": token },
      body: JSON.stringify({ method: "Desktop." + method, args }),
    });
    if (!response.ok) throw Error(await response.text());
    return response.json();
  }
  try {
    const port = await freePort();
    fs.writeFileSync(
      path.join(home, "aicat.yaml"),
      `ui:\n  language: zh-Hans\n  theme: light\ngateway:\n  addr: 127.0.0.1:${port}\n`,
    );
    const osState = path.join(root, "os-state.json");
    fs.writeFileSync(
      osState,
      JSON.stringify({
        trusted: false,
        proxy: { http: { enabled: false }, https: { enabled: false } },
      }),
    );
    const log = fs.openSync(path.join(root, "app.log"), "a");
    proc = startDesktop(binary, { home, previewFile, osState, log });
    fs.closeSync(log);
    await wait(() => fs.existsSync(previewFile));
    const url = new URL(fs.readFileSync(previewFile, "utf8"));
    origin = url.origin;
    token = url.searchParams.get("token");
    await wait(() => rpc("State"));
    browser = await launchBrowser();
    page = await browser.newPage({ viewport: { width: 1180, height: 1000 } });
    page.on("pageerror", (error) => errors.push(error.message));
    page.on("request", (request) => {
      if (
        !request.url().startsWith(origin) &&
        !request.url().startsWith("data:")
      )
        external.push(request.url());
    });
    await page.goto(url.href);
    await page.waitForFunction(() => !!window.desktop?.state());
    await page.locator("#nav-extensions").click();
    await verify({ page, home, rpc, errors, external });
    report.passed = true;
  } catch (error) {
    report.error = error.stack;
    if (page)
      await page
        .screenshot({ path: path.join(root, "failure.png") })
        .catch(() => {});
  } finally {
    await browser?.close();
    if (proc && proc.exitCode === null && proc.signalCode === null) {
      const exited = new Promise((resolve) => proc.once("exit", resolve));
      proc.kill("SIGTERM");
      await exited;
    }
    report.errors = errors;
    report.external = external;
    fs.writeFileSync(
      path.join(root, "report.json"),
      JSON.stringify(report, null, 2),
    );
    console.log(JSON.stringify({ ...report, artifacts: root }, null, 2));
    process.exitCode = report.passed ? 0 : 1;
  }
}

module.exports = { runExtensionPage, wait };
