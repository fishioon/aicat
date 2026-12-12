// Usage: node e2e/tunnel.cjs bin/aicat-e2e build/tunnel-<run>
const { textRequest } = require("./fixtures/http.cjs");
const { freePort, launchBrowser, wait, startDesktop, waitForPreview, stopDesktop, sha256: hash } = require("./preview.cjs");
const { setTheme } = require("./fixtures/appearance.cjs");
const assert = require("node:assert/strict");
const net = require("node:net");
const fs = require("node:fs");
const path = require("node:path");
async function verifyTunnel({
  page,
  root,
  proxyPort,
  fixturePort,
  send,
  api,
  wait,
}) {
  const checks = [];
  await new Promise((resolve, reject) => {
    const socket = net.connect(proxyPort, "127.0.0.1", () =>
      socket.write(
        `CONNECT localhost:${fixturePort} HTTP/1.1\r\nHost: localhost:${fixturePort}\r\nProxy-Connection: keep-alive\r\n\r\n`,
      ),
    );
    socket.setTimeout(5000, () => socket.destroy(new Error("CONNECT timeout")));
    socket.once("data", (data) => {
      assert.match(data.toString(), /200/);
      socket.end();
      resolve();
    });
    socket.once("error", reject);
  });
  const record = await wait(async () => (await api()).find((r) => r.tunnel));
  const row = `.traffic-row[data-id="${record.id}"]`;
  await page.locator(row).click();
  const request = page.locator('[data-side="request"]');
  const response = page.locator('[data-side="response"]');
  await response.locator("#enable-decryption").waitFor();
  assert.match(await request.locator(".kv").innerText(), /Host\s+localhost:/);
  assert.match(
    await request.locator(".kv").innerText(),
    /Proxy-Connection\s+keep-alive/i,
  );
  assert.equal(await response.locator(".ptabs").count(), 0);
  assert.equal(await request.locator("#enable-decryption").count(), 0);
  const left = await request.boundingBox(),
    right = await response.boundingBox();
  assert(left.x + left.width <= right.x && Math.abs(left.y - right.y) <= 1);
  await page.screenshot({ path: path.join(root, "tunnel-light.png") });
  await request.locator('[data-view="raw"]').click();
  assert.match(await request.locator(".raw").innerText(), /CONNECT localhost:/);
  await page.locator("#enable-decryption").click();
  await page.locator("#dialog").getByText("取消", { exact: true }).click();
  await page.locator("#enable-decryption").waitFor();
  checks.push(
    "CONNECT keeps request headers/Raw and side-by-side response prompt; cancel preserves entry",
  );

  await setTheme(page, "dark", { returnToPage: true });
  await page.screenshot({ path: path.join(root, "tunnel-dark.png") });
  await page.locator("#nav-settings").click();
  await page.locator("#settings-general").click();
  await page.locator("#preference-language-en").click();
  await page.waitForFunction(() => document.documentElement.lang === "en");
  await page.locator("#nav-traffic").click();
  await page.locator("#enable-decryption").waitFor();
  assert.match(
    await response.innerText(),
    /HTTPS Response\s+This connection is encrypted; response content is unavailable\./,
  );
  assert.equal(
    await page.locator("#enable-decryption").innerText(),
    "Enable only this domain",
  );
  await page.screenshot({ path: path.join(root, "tunnel-en-dark.png") });
  await page.locator("#enable-decryption").click();
  await page
    .locator("#dialog")
    .getByText("Client trusts the CA separately", { exact: true })
    .click();
  await response.locator("#decryption-covered").waitFor();
  assert.equal(await page.locator("#enable-decryption").count(), 0);
  assert((await api()).find((r) => r.id === record.id).tunnel);
  checks.push(
    "Concise English copy; enabling domain keeps old tunnel encrypted and replaces button with new-connection notice",
  );

  await send("/tunnel-http-regression");
  await page
    .locator(".traffic-row", { hasText: "/tunnel-http-regression" })
    .click();
  await response.locator('[data-view="headers"]').waitFor();
  assert.equal(await page.locator("#tunnel-detail").count(), 0);
  await page.locator(row).click();
  await response.locator("#decryption-covered").waitFor();
  await request.locator('[data-view="raw"][aria-selected="true"]').waitFor();
  checks.push(
    "HTTP response inspector restored; request Raw preference survives tunnel/HTTP switches",
  );
  return { passed: true, checks };
}

const http = require("node:http");
const request = (port, url) => textRequest(port, url, { timeout: 5000 });
async function main() {
  const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
  const root = path.resolve(
    process.argv[3] || `build/tunnel-headless-${Date.now()}`,
  );
  fs.mkdirSync(root, { mode: 0o700 });
  const home = path.join(root, "home");
  fs.mkdirSync(home, { mode: 0o700 });
  const previewFile = path.join(root, "preview-url");
  const stateFile = path.join(root, "os-state.json");
  const report = {
    passed: false,
    scenario: "tunnel",
    command: [process.execPath, ...process.argv.slice(1)],
    binary,
    binarySHA256: hash(binary),
    sourceSHA256: hash(__filename),
    mode: {
      browser: "headless",
      AICAT_E2E_BACKGROUND: "1",
      coverage:
        "Chromium preview with real Desktop services and proxy; OS trust fixture",
      nativeWindow: "not exercised",
      systemAuthorization: "not exercised",
    },
    checks: [],
    errors: [],
  };
  let proc, browser, page;
  const upstream = http.createServer((req, res) => {
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ path: req.url }));
  });
  try {
    await new Promise((resolve) => upstream.listen(0, "127.0.0.1", resolve));
    const fixturePort = upstream.address().port;
    const proxyPort = await freePort();
    fs.writeFileSync(
      path.join(home, "aicat.yaml"),
      `traffic:\n  recording: true\nextensions:\n  traffic:\n    enabled: true\ngateway:\n  addr: 127.0.0.1:${proxyPort}\nui:\n  language: zh-Hans\n  theme: light\n`,
    );
    fs.writeFileSync(
      stateFile,
      JSON.stringify({ services: [], trusted: false, recordProxyWrites: true }),
      { mode: 0o600 },
    );
    const parentEnv = { ...process.env };
    delete parentEnv.MYGO_AUTOMATION;
    proc = startDesktop(binary, { home, previewFile, osState: stateFile, append: true, parentEnv });
    const url = await waitForPreview(proc, previewFile);
    browser = await launchBrowser();
    report.browserVersion = browser.version();
    page = await browser.newPage({ viewport: { width: 1180, height: 900 } });
    page.on("pageerror", (error) => report.errors.push(error.message));
    await page.goto(url);
    await page.waitForFunction(() => !!window.desktop?.state());
    await page.locator("#nav-traffic").click();
    const api = async () =>
      JSON.parse((await request(proxyPort, "/api/traffic?limit=2000")).data)
        .items;
    const send = async (pathname) => {
      assert.equal(
        (await request(proxyPort, `http://127.0.0.1:${fixturePort}${pathname}`))
          .status,
        200,
      );
    };
    const result = await verifyTunnel({
      page,
      root,
      proxyPort,
      fixturePort,
      send,
      api,
      wait,
    });
    report.checks = result.checks;
    assert.deepEqual(report.errors, []);
    report.passed = true;
  } catch (error) {
    report.error = error.stack;
    if (page) {
      await page
        .screenshot({ path: path.join(root, "failure.png") })
        .catch(() => {});
      fs.writeFileSync(
        path.join(root, "failure.html"),
        await page.content().catch(() => ""),
      );
    }
  } finally {
    if (browser) await browser.close();
    await stopDesktop(proc, 15000).catch((error) => {
      report.cleanupError = error.stack;
      report.passed = false;
    });
    if (proc) {
      report.exitCode = proc.exitCode;
      report.signalCode = proc.signalCode;
      if (proc.exitCode !== 0) report.passed = false;
    }
    upstream.closeAllConnections();
    await new Promise((resolve) => upstream.close(resolve));
    fs.writeFileSync(
      path.join(root, "report.json"),
      JSON.stringify(report, null, 2),
    );
    console.log(
      JSON.stringify({
        passed: report.passed,
        artifacts: root,
        error: report.error,
      }),
    );
    process.exitCode = report.passed ? 0 : 1;
  }
}
main().catch((error) => {
  console.error(error.message);
  process.exitCode = 1;
});
