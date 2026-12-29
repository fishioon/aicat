const { textRequest } = require("./fixtures/http.cjs");
const { freePort, launchBrowser, wait: poll } = require("./lib/harness.cjs");
const { verifyListSelection, verifyIcons, verifyAppTree } = require("./suites/shell/_helpers.cjs");
const verify = { "list-selection": verifyListSelection, icons: verifyIcons, "app-tree": verifyAppTree }[process.argv[4]];
if (process.argv[4] && !verify) throw Error("Unknown native scenario " + process.argv[4]);
const fs = require("node:fs"),
  path = require("node:path"),
  http = require("node:http"),
  net = require("node:net"),
  os = require("node:os"),
  crypto = require("node:crypto"),
  assert = require("node:assert/strict");
const { spawn, execFileSync } = require("node:child_process");
const wait = (fn, ms) => poll(fn, ms, 40);
const root = path.resolve(process.argv[3] || fs.mkdtempSync("build/desktop-e2e-")),
  binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
fs.mkdirSync(root, { recursive: true, mode: 0o700 });
const home = path.join(root, "home"),
  stateFile = path.join(root, "os-state.json"),
  previewFile = path.join(root, "preview-url"),
  sockFile = path.join(os.tmpdir(), "aicat-desktop-" + process.pid + ".sock");
fs.mkdirSync(home, { mode: 0o700 });
const report = {
  passed: false,
  checks: [],
  binary,
  binarySHA256: crypto.createHash("sha256").update(fs.readFileSync(binary)).digest("hex"),
  artifacts: root,
};
let proc, browser, page, auto, upstream, proxyPort, fixturePort, log;
const errors = [];

const fixture = (update) => {
  const s = Object.assign(JSON.parse(fs.readFileSync(stateFile)), update);
  fs.writeFileSync(stateFile + ".next", JSON.stringify(s), { mode: 0o600 });
  fs.renameSync(stateFile + ".next", stateFile);
  return s;
};
const request = (port, url, method = "GET", body = "", headers = {}) =>
  textRequest(port, url, { method, body, headers: { ...headers, "Content-Length": Buffer.byteLength(body) } });
const api = async () => JSON.parse((await request(proxyPort, "/api/traffic?limit=2000")).data).items;
async function send(name, body = "") {
  const r = await request(proxyPort, `http://127.0.0.1:${fixturePort}${name}`, body ? "POST" : "GET", body, { "X-Multi": "one" });
  assert.equal(r.status, 200);
  return r;
}

function connectAuto() {
  return new Promise((resolve, reject) => {
    const socket = net.connect(sockFile);
    socket.once("error", reject);
    socket.once("connect", () => {
      let buffer = "", pending;
      socket.on("data", (b) => {
        buffer += b;
        let n;
        while ((n = buffer.indexOf("\n")) >= 0) {
          const msg = JSON.parse(buffer.slice(0, n));
          buffer = buffer.slice(n + 1);
          const p = pending;
          pending = null;
          if (msg.error) p.reject(new Error(JSON.stringify(msg.error)));
          else p.resolve(msg.result);
        }
      });
      resolve({
        socket,
        call: (method, params = {}) => new Promise((res, rej) => {
          assert(!pending);
          pending = { resolve: res, reject: rej };
          socket.write(JSON.stringify({ id: 1, method, params }) + "\n");
        }),
      });
    });
  });
}

const evaluate = async (script) => (await auto.call("eval", { script })).value;
const check = (name) => { report.checks.push(name); console.log(JSON.stringify({ check: name })); };
const click = async (id) => page.locator("#" + id).click();
const current = () => page.evaluate(() => window.desktop.state());
const settled = () => wait(async () => !((await page.locator("body").getAttribute("class")) || "").includes("busy"));
const navigate = (route) => page.evaluate((r) => window.desktop.navigate(r), route);

async function stop() {
  if (auto) { auto.socket.destroy(); auto = null; }
  if (proc) {
    proc.kill("SIGTERM");
    await wait(() => proc.exitCode !== null, 15000);
    assert.equal(proc.exitCode, 0);
    proc = null;
  }
}

async function launch() {
  fs.rmSync(previewFile, { force: true });
  fs.rmSync(sockFile, { force: true });
  proc = spawn(binary, ["--home", home], {
    env: {
      ...process.env,
      ...require("./lib/cli-env.cjs").gitEnv,
      MYGO_AUTOMATION: sockFile,
      AICAT_E2E_OS_STATE: stateFile,
      AICAT_E2E_PREVIEW: previewFile,
      MYGO_ENV: "development",
      MYGO_DEV_URL: "http://127.0.0.1:1/must-not-load",
    },
    stdio: ["ignore", log, log],
  });
  await wait(() => fs.existsSync(previewFile) && fs.existsSync(sockFile));
  auto = await connectAuto();
  await wait(async () => await evaluate("!!window.desktop?.state()"));
  await page.goto(fs.readFileSync(previewFile, "utf8"));
  await page.waitForFunction(() => !!window.desktop?.state());
  await page.locator("#overview").waitFor();
  await navigate("traffic");
  await evaluate("(window.desktop.navigate('traffic'),true)");
}

(async () => {
  try {
    if (execFileSync("ioreg", ["-n", "Root", "-d1"], { encoding: "utf8" }).includes('"CGSSessionScreenIsLocked"=Yes')) {
      throw new Error("macOS locked; unlock before desktop E2E");
    }
    upstream = http.createServer((req, res) => {
      const chunks = [];
      req.on("data", (b) => chunks.push(b));
      req.on("end", () => {
        const payload = JSON.stringify({ path: req.url, body: Buffer.concat(chunks).toString() });
        res.writeHead(200, { "Content-Type": "text/plain; charset=utf-8", "Content-Length": Buffer.byteLength(payload) });
        res.end(payload);
      });
    });
    await new Promise((r) => upstream.listen(0, "127.0.0.1", r));
    fixturePort = upstream.address().port;
    proxyPort = await freePort();
    fs.writeFileSync(
      path.join(home, "aicat.yaml"),
      `extensions:\n  traffic:\n    enabled: true\ngateway:\n  addr: 127.0.0.1:${proxyPort}\nui:\n  language: zh-Hans\n  theme: light\ntraffic:\n  recording: true\n  maxRecords: 2000\n`,
    );
    const original = [{
      id: "wifi",
      name: "Wi-Fi",
      proxies: {
        HTTPEnable: 0, HTTPProxy: "", HTTPPort: 0,
        HTTPSEnable: 0, HTTPSProxy: "", HTTPSPort: 0,
        ExceptionsList: ["localhost"], CustomValue: "keep",
      },
    }];
    fs.writeFileSync(stateFile, JSON.stringify({ services: original, trusted: false, recordProxyWrites: true }), { mode: 0o600 });
    log = fs.openSync(path.join(root, "app.log"), "a");
    browser = await launchBrowser();
    page = await browser.newPage({ viewport: { width: 1180, height: 900 } });
    page.on("pageerror", (e) => errors.push(e.message));
    await launch();

    report.windows = await auto.call("windows");
    assert.equal(report.windows.windows[0].kind, "page");
    assert.equal(await page.evaluate(() => window.__aicatPreview), true);
    assert.equal((await current()).production, true);
    assert.equal(await evaluate("window.desktop.state().production"), true);
    assert.equal(await evaluate("location.origin"), "mygo://localhost");
    assert.equal(await evaluate("!!window.__aicatPreview"), false);
    const url = new URL(fs.readFileSync(previewFile, "utf8"));
    assert.equal((await request(Number(url.port), "/rpc")).status, 403);
    const denied = await request(
      Number(url.port), "/rpc", "POST",
      '{"method":"Desktop.SetExtensionEnabled","args":["traffic",false]}',
      { "X-Aicat-Preview": url.searchParams.get("token"), Origin: "https://evil.invalid" },
    );
    assert.equal(denied.status, 403);
    check("real MyGo WebView, portable browser frontend, authenticated preview and cross-origin denial");

    const ctx = { page, root, send, request, api, fixturePort, proxyPort, navigate, settled, evaluate, wait, auto, click };
    if (verify) {
      report[process.argv[4]] = await verify(ctx);
      assert.deepEqual(errors, []);
      report.scenario = process.argv[4];
      report.passed = true;
      return;
    }

    await evaluate("(window.desktop.navigate('extensions'),true)");
    await wait(async () => await evaluate("!!document.querySelector('.main-header #channel-package-add')"));
    assert(await evaluate(`(() => {
      const fields = ["npm-mirror", "extension-search", "channel-package-add"].map(id => document.getElementById(id));
      return fields.every((el, i) => el.closest(".main-header") && el.offsetWidth &&
        (!i || fields[i-1].getBoundingClientRect().right <= el.getBoundingClientRect().left));
    })()`));
    fs.writeFileSync(path.join(root, "wkwebview-extensions.png"), Buffer.from((await auto.call("capture")).png, "base64"));
    await evaluate("(window.desktop.navigate('traffic'),true)");
    check("native WebView shows mirror, search and add together in the extension title bar");

    await auto.call("menu", { path: ["E2E", "关闭窗口"] });
    assert.equal((await auto.call("windows")).windows[0].visible, false);
    await send("/while-hidden");
    await auto.call("menu", { path: ["E2E", "打开窗口"] });
    await wait(async () => (await auto.call("windows")).windows[0].visible);
    await wait(async () => await evaluate("window.trafficView.state().total>0"));
    await evaluate('(() => { const el = document.querySelector("#search"); el.value="while-hidden"; el.dispatchEvent(new Event("input")); return true; })()');
    const shot = await auto.call("capture");
    fs.writeFileSync(path.join(root, "wkwebview.png"), Buffer.from(shot.png, "base64"));
    assert.deepEqual(await evaluate("window.trafficView.metrics.errors"), []);
    check("native close hides to tray, gateway keeps running, WebView restores with eval and screenshot");

    await auto.call("menu", { path: ["E2E", "暂停或继续"] });
    await wait(async () => await evaluate("window.desktop.state().recording===false"));
    const pausedMax = Math.max(...(await api()).map((r) => r.id));
    await send("/native-tray-paused");
    assert.equal(Math.max(...(await api()).map((r) => r.id)), pausedMax);
    await auto.call("menu", { path: ["E2E", "暂停或继续"] });
    await wait(async () => await evaluate("window.desktop.state().recording===true"));
    check("native tray pause/resume toggles recording state");

    await stop();
    assert.deepEqual(fixture({}).services, original);
    assert.deepEqual(errors, []);
    check("clean shutdown exits 0 and preserves OS proxy state");
    report.browserVersion = browser.version();
    report.passed = true;
  } catch (error) {
    report.error = error.stack;
    report.browserErrors = errors;
    if (auto) {
      try {
        report.webviewFailure = await evaluate('({state:window.trafficView?.state(),metrics:window.trafficView?.metrics,visibility:document.visibilityState})');
      } catch (e) { report.webviewError = String(e); }
    }
    if (page) {
      try {
        await page.screenshot({ path: path.join(root, "failure.png") });
        fs.writeFileSync(path.join(root, "failure.html"), await page.content());
      } catch {}
    }
    process.exitCode = 1;
  } finally {
    if (proc) { try { await stop(); } catch { proc?.kill("SIGKILL"); } }
    if (browser) await browser.close();
    if (upstream) await new Promise((r) => upstream.close(r));
    if (log) fs.closeSync(log);
    fs.writeFileSync(path.join(root, "report.json"), JSON.stringify(report, null, 2));
    console.log(JSON.stringify({ passed: report.passed, artifacts: root, error: report.error }));
  }
})();
