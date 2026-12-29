const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const net = require("node:net");
const path = require("node:path");
const { spawn } = require("node:child_process");
const { sleep, setLocale } = require("../../lib/harness.cjs");

function rawSend(port, url, method = "GET", body = "", headers = {}) {
  return new Promise((resolve) => {
    const r = http.request({ host: "127.0.0.1", port, path: url, method, headers }, (res) => {
      res.resume();
      res.on("end", () => resolve(res.statusCode));
    });
    r.on("error", () => resolve(0));
    r.end(body);
  });
}

function openTunnel(port, authority) {
  return new Promise((resolve) => {
    const s = net.connect(port, "127.0.0.1", () => s.write(`CONNECT ${authority} HTTP/1.1\r\nHost: ${authority}\r\n\r\n`));
    s.once("data", () => { s.end(); resolve(); });
    s.on("error", resolve);
  });
}

function measureIcons() {
  return [...document.querySelectorAll("#titlebar svg, #navigation svg, #domains svg, [data-side-copy] svg, .xicon svg, #extension-menu svg")]
    .map((svg) => ({ svg, container: svg.closest(".xicon, button") }))
    .filter(({ svg, container }) => container && !container.textContent.trim() && svg.getBoundingClientRect().width > 0 && svg.getBoundingClientRect().height > 0)
    .map(({ svg, container }) => {
      const icon = svg.getBoundingClientRect(), box = container.getBoundingClientRect();
      const label = container.id || container.dataset.sideCopy || container.dataset.action || container.getAttribute("aria-label") || container.className;
      return {
        label,
        icon: { x: icon.x, y: icon.y, width: icon.width, height: icon.height },
        container: { x: box.x, y: box.y, width: box.width, height: box.height },
        dx: icon.x + icon.width / 2 - box.x - box.width / 2,
        dy: icon.y + icon.height / 2 - box.y - box.height / 2,
        clipped: icon.x < box.x - 0.75 || icon.y < box.y - 0.75 || icon.right > box.right + 0.75 || icon.bottom > box.bottom + 0.75 || icon.x < -0.75 || icon.y < -0.75 || icon.right > innerWidth + 0.75 || icon.bottom > innerHeight + 0.75,
      };
    });
}

async function verifyIcons({ page, root, send, navigate, settled, evaluate, wait, auto, click }) {
  const report = { passed: false, toleranceCSSPixels: 0.75, scenes: [], failures: [] };
  const sample = async (name, native = false) => {
    const icons = native ? await evaluate(`(${measureIcons.toString()})()`) : await page.evaluate(measureIcons);
    assert(icons.length > 0, name + " has no visible icons");
    report.scenes.push({ name, renderer: native ? "WKWebView" : "Chromium", nativeErrorCount: await evaluate("window.trafficView.metrics.errors.length"), icons });
    for (const icon of icons) {
      if (Math.abs(icon.dx) > 0.75 || Math.abs(icon.dy) > 0.75 || icon.clipped) report.failures.push({ scene: name, ...icon });
    }
  };
  try {
    await send("/icons/tree/leaf");
    await page.waitForFunction(() => document.querySelector(".traffic-row"));
    await page.locator(".traffic-row").first().click();
    await page.waitForFunction(() => window.trafficView.state().detailRevision > 0);
    const domains = page.locator('[data-group="domains"] .group-title');
    if ((await domains.getAttribute("aria-expanded")) === "false") await domains.click();
    await sample("expanded-domains");
    for (const theme of ["light", "dark"]) {
      await setLocale(page, null, theme);
      await navigate("traffic");
      await sample("traffic-" + theme);
      await navigate("extensions"); await sample("extensions-" + theme);
      await navigate("proxy"); await sample("settings-" + theme);
      await navigate("traffic");
      await page.locator(".traffic-row").first().click();
      await page.waitForFunction(() => window.trafficView.state().detailRevision > 0);
      await page.screenshot({ path: path.join(root, "icons-traffic-" + theme + ".png") });
    }
    assert.equal(await page.locator("#nav-more, #more-pop").count(), 0);
    for (const width of [900, 1440]) { await page.setViewportSize({ width, height: 900 }); await sample("traffic-width-" + width); }
    await page.setViewportSize({ width: 1180, height: 900 });
    await navigate("general"); await page.locator("#preference-language-en").click(); await settled();
    await navigate("traffic"); await sample("traffic-english");
    await evaluate("(window.desktop.navigate('traffic'),true)");
    await wait(async () => await evaluate("!!document.querySelector('.traffic-row')"));
    await evaluate("(document.querySelector('.traffic-row').click(),true)");
    await wait(async () => await evaluate("window.trafficView.state().detailRevision>0"));
    await evaluate(`(document.querySelector('[data-group="domains"] [data-host]').click(),true)`);
    report.nativeTitlebar = await evaluate(`(() => {
      const toggle = document.querySelector('#sidebar-toggle').getBoundingClientRect();
      const style = getComputedStyle(document.documentElement);
      const inset = parseFloat(style.getPropertyValue('--mygo-titlebar-inset-left'));
      const height = parseFloat(style.getPropertyValue('--mygo-titlebar-height'));
      return { height, centerY: toggle.y + toggle.height / 2, gap: toggle.left - inset };
    })()`);
    assert(report.nativeTitlebar.gap >= 0, "sidebar toggle must not overlap native window controls");
    await sample("native-traffic", true);
    await auto.call("capture").then((r) => fs.writeFileSync(path.join(root, "icons-wkwebview.png"), Buffer.from(r.png, "base64")));
    await evaluate("(window.desktop.navigate('extensions'),true)");
    await wait(async () => await evaluate("!!document.querySelector('#extensions-directory .ext-dir-icon')"));
    await sample("native-extensions", true);
    assert.deepEqual(await evaluate("window.trafficView.metrics.errors"), []);
    assert.equal(report.failures.length, 0, JSON.stringify(report.failures.map(({ scene, label, dx, dy, clipped }) => ({ scene, label, dx, dy, clipped }))));
    report.passed = true;
  } finally {
    fs.writeFileSync(path.join(root, "icon-report.json"), JSON.stringify(report, null, 2));
  }
  await navigate("general"); await page.locator("#preference-language-zh-Hans").click(); await settled();
  await setLocale(page, null, "light");
  await navigate("traffic");
  await evaluate("(window.desktop.navigate('traffic'),true)");
  await click("clear");
  await page.waitForFunction(() => window.trafficView.state().total === 0);
  return report;
}

async function verifyListSelection({ page, root, send, wait, evaluate, auto }) {
  await page.locator("#nav-traffic").click();
  if (await page.locator("#clear").isEnabled()) await page.locator("#clear").click();
  await page.waitForFunction(() => window.trafficView.state().total === 0);
  for (let i = 0; i < 100; i++) await send("/list-selection/" + String(i).padStart(3, "0"));
  await page.waitForFunction(() => window.trafficView.state().total === 100);
  const snapshot = () => page.evaluate(() => ({ ...window.trafficView.state(), domScrollTop: document.querySelector("#rows-viewport").scrollTop }));
  const targetAt = (offset) => page.evaluate((offset) => {
    const vp = document.querySelector("#rows-viewport").getBoundingClientRect();
    const row = [...document.querySelectorAll(".traffic-row")].filter((r) => { const b = r.getBoundingClientRect(); return b.top >= vp.top && b.bottom <= vp.bottom; })[offset];
    const b = row.getBoundingClientRect();
    return { id: Number(row.dataset.id), x: b.x + 60, y: b.y + b.height / 2 };
  }, offset);
  const expectSelected = async (id) => {
    await page.waitForFunction((id) => { const s = window.trafficView.state(); return s.selected === id && s.detailRevision > 0; }, id);
    assert.equal(await page.locator(`.traffic-row[data-id="${id}"]`).getAttribute("aria-selected"), "true");
  };
  const expectPosition = async (expected) => {
    const cur = await snapshot();
    assert(Math.abs(cur.domScrollTop - expected) <= 1, `scroll moved from ${expected} to ${cur.domScrollTop}`);
    assert(Math.abs(cur.scrollTop - expected) <= 1);
  };
  await page.locator("#traffic-follow-latest").uncheck();
  await page.locator("#rows-viewport").evaluate((el) => { el.scrollTop = 0; });
  await page.waitForFunction(() => window.trafficView.state().scrollTop === 0);
  await page.locator("#rows-viewport").hover();
  await page.mouse.wheel(0, 1500);
  await page.waitForFunction(() => window.trafficView.state().scrollTop >= 1200);
  await page.evaluate(() => new Promise((resolve) => {
    const vp = document.querySelector("#rows-viewport");
    let prev = -1, stable = 0;
    const frame = () => { stable = vp.scrollTop === prev ? stable + 1 : 0; prev = vp.scrollTop; if (stable >= 5) resolve(); else requestAnimationFrame(frame); };
    requestAnimationFrame(frame);
  }));
  const before = await snapshot(), first = await targetAt(2);
  await page.screenshot({ path: path.join(root, "list-before-selection.png") });
  await page.mouse.click(first.x, first.y);
  await expectSelected(first.id);
  const after = await snapshot();
  fs.writeFileSync(path.join(root, "list-selection-first-click.json"), JSON.stringify({ target: first, before, after }, null, 2));
  await expectPosition(before.domScrollTop);
  await page.screenshot({ path: path.join(root, "list-after-selection.png") });

  const second = await targetAt(4);
  await page.mouse.click(second.x, second.y); await expectSelected(second.id); await expectPosition(before.domScrollTop);
  await page.locator("#history-back").click(); await expectSelected(first.id); await expectPosition(before.domScrollTop);
  await page.locator("#history-forward").click(); await expectSelected(second.id); await expectPosition(before.domScrollTop);

  await page.mouse.click(first.x, first.y, { button: "right" });
  await expectSelected(first.id);
  await page.locator("#popup").getByRole("menuitem", { name: "复制 URL", exact: true }).waitFor();
  await expectPosition(before.domScrollTop);
  await page.keyboard.press("Escape");
  await expectPosition(before.domScrollTop);

  let native = null;
  if (evaluate && auto) {
    await evaluate("(window.desktop.navigate('traffic', { query: '' }),true)");
    await wait(async () => await evaluate("window.trafficView.state().total === 100"));
    await evaluate("(document.querySelector('#rows-viewport').scrollTop = 1500, true)");
    await wait(async () => (await evaluate("window.trafficView.state().scrollTop")) >= 1200);
    native = await evaluate(`(() => {
      const vp = document.querySelector('#rows-viewport'), rect = vp.getBoundingClientRect();
      const row = [...document.querySelectorAll('.traffic-row')].find(r => { const b = r.getBoundingClientRect(); return b.top >= rect.top && b.bottom <= rect.bottom; });
      const result = { id: Number(row.dataset.id), scrollTop: vp.scrollTop }; row.click(); return result;
    })()`);
    await wait(async () => await evaluate(`window.trafficView.state().selected === ${native.id} && window.trafficView.state().detailRevision > 0`));
    assert.equal(await evaluate("document.querySelector('#rows-viewport').scrollTop"), native.scrollTop);
    assert.equal(await evaluate("window.trafficView.state().scrollTop"), native.scrollTop);
    const capture = await auto.call("capture");
    fs.writeFileSync(path.join(root, "list-selection-wkwebview.png"), Buffer.from(capture.png, "base64"));
  }

  await page.locator("#search").fill("/list-selection/099");
  await page.waitForFunction(() => window.trafficView.state().visible === 1);
  await expectPosition(0);
  assert(!(await page.locator("#traffic-follow-latest").isChecked()));
  await page.locator("#search").fill("");
  await page.locator('[data-group="domains"] [data-host]').first().click();
  await page.locator("#rows-viewport").hover();
  await page.mouse.wheel(0, 1200);
  await page.waitForFunction(() => window.trafficView.state().scrollTop > 600);
  const posBeforeCollapse = (await snapshot()).domScrollTop;
  await page.locator('[data-group="domains"] .group-title').click();
  await expectPosition(posBeforeCollapse);
  await page.locator("#all-domains").click();
  await expectPosition(0);
  assert.deepEqual(evaluate ? await evaluate("window.trafficView.metrics.errors") : await page.evaluate(() => window.trafficView.metrics.errors), []);
  await page.locator("#clear").click();
  await page.waitForFunction(() => window.trafficView.state().total === 0);
  return { passed: true, firstClick: { before: before.domScrollTop, after: after.domScrollTop, selected: first.id }, native, chromium: "wheel and pointer input", wkwebview: native ? "DOM scroll and click" : "not run" };
}

async function verifyAppTree({ page, root, send, request, api, fixturePort, proxyPort, navigate, wait }) {
  await navigate("traffic");
  if (await page.locator("#clear").isEnabled()) await page.locator("#clear").click();
  await page.waitForFunction(() => window.trafficView.state().total === 0);
  const domain = `127.0.0.1:${fixturePort}`;
  for (const target of ["/app-tree/v1/a", "/app-tree/v1/ab", "/app-tree/v1/a/child", "/app-tree/v10/sibling"]) await send(target);
  await request(proxyPort, `http://localhost:${fixturePort}/other-host`);
  const python = spawn("python3", ["-u", "-c", `
import http.client, sys
c = http.client.HTTPConnection('127.0.0.1', ${proxyPort})
for p in ['/app-tree/v1/a', '/python-only']:
    c.request('GET', 'http://${domain}' + p)
    r = c.getresponse(); assert r.status == 200; r.read()
print('ready', flush=True); sys.stdin.read(); c.close()
`], { stdio: ["pipe", "pipe", "pipe"] });
  let output = "", stderr = "";
  python.stdout.on("data", (d) => (output += d));
  python.stderr.on("data", (d) => (stderr += d));
  try {
    await wait(() => { assert(python.exitCode === null, stderr || "Python fixture exited early"); return output.includes("ready"); });
    let rows;
    const appKey = (r) => r.clientApp?.bundleId ? "bundle:" + r.clientApp.bundleId.toLowerCase() : r.clientApp?.name ? "process:" + r.clientApp.name.toLowerCase() : "";
    try {
      await wait(async () => {
        rows = await api();
        return rows.length === 7 && new Set(rows.map(appKey)).size === 2 && rows.some((r) => r.url.endsWith("/python-only") && appKey(r));
      });
    } finally {
      fs.writeFileSync(path.join(root, "app-tree-requests.json"), JSON.stringify(rows, null, 2));
    }
    const key = appKey(rows.find((r) => r.url.endsWith("/other-host")));
    const appRows = rows.filter((r) => appKey(r) === key);
    assert.equal(appRows.length, 5);
    await page.waitForFunction(() => window.trafficView.state().total === 7);

    const apps = page.locator('[data-group="apps"]');
    for (const k of ["apps", "domains"]) {
      const t = page.locator(`[data-group="${k}"] .group-title`);
      if ((await t.getAttribute("aria-expanded")) === "false") await t.click();
    }
    const app = apps.locator(`[data-app=${JSON.stringify(key)}]`);
    const domainItem = page.locator(`[data-group="domains"] [data-host=${JSON.stringify(domain)}]`);
    const expectRows = async (expected) => {
      const ids = expected.map((r) => r.id).sort((a, b) => a - b);
      await wait(async () => JSON.stringify(await page.evaluate(() => window.trafficView.state().ids)) === JSON.stringify(ids));
    };
    await app.click(); await expectRows(appRows);
    assert.equal(await app.locator(".count").innerText(), "5");
    assert.equal(await app.getAttribute("aria-expanded"), null);
    await apps.locator(".group-title").click(); await expectRows(appRows);
    await apps.locator(".group-title").click();
    assert.equal(await app.getAttribute("aria-current"), "true");
    const hostRows = rows.filter((r) => new URL(r.url).host === domain);
    await domainItem.click(); await expectRows(hostRows);
    await page.locator("#history-back").click(); await expectRows(appRows);
    await page.locator("#history-forward").click(); await expectRows(hostRows);
    await page.locator("#search").fill("python-only"); await expectRows(hostRows.filter((r) => r.url.endsWith("/python-only")));
    await app.click(); await expectRows([]);
    await page.locator("#all-domains").click(); await expectRows(rows.filter((r) => r.url.endsWith("/python-only")));
    await page.locator("#search").fill(""); await expectRows(rows);
    await domainItem.click({ button: "right" });
    await page.locator("#popup").getByRole("menuitem", { name: "固定", exact: true }).click();
    const pinned = page.locator(`[data-group="pins"] [data-host=${JSON.stringify(domain)}]`);
    await pinned.click(); await expectRows(hostRows);
    assert.equal(await page.locator('#domains [aria-current="true"]').count(), 1);
    assert.equal(await page.locator("#domains .side-group-list [aria-expanded]").count(), 0);
    await page.screenshot({ path: path.join(root, "traffic-flat-domains.png") });
    await app.click();
    await page.screenshot({ path: path.join(root, "traffic-flat-apps.png") });
    await page.locator("#clear").click();
    await page.locator("#dialog[open] button.danger").click();
    await page.waitForFunction(() => window.trafficView.state().total === 0);
    assert.equal(await pinned.locator(".count").innerText(), "0");
    return { passed: true, requestCount: rows.length, appCount: 2 };
  } finally {
    python.stdin.end();
    if (python.exitCode === null) python.kill();
  }
}


module.exports = { rawSend, openTunnel, verifyIcons, verifyListSelection, verifyAppTree };
