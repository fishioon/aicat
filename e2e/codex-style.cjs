const fs = require("node:fs");
const path = require("node:path");
const net = require("node:net");
const http = require("node:http");
const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { chromium } = require("playwright");

const root = path.resolve(process.argv[2] || "build/codex-style-sample/after");
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
async function main() {
  const home = path.join(root, "home");
  fs.mkdirSync(home, { recursive: true });
  const listener = net.createServer();
  await new Promise((resolve) => listener.listen(0, "127.0.0.1", resolve));
  const port = listener.address().port;
  await new Promise((resolve) => listener.close(resolve));
  fs.writeFileSync(path.join(home, "aicat.yaml"), `gateway:\n  addr: 127.0.0.1:${port}\nui:\n  theme: light\n  language: zh-Hans\n`);
  const preview = path.join(root, "preview-url");
  const osState = path.join(root, "os-state.json");
  fs.writeFileSync(osState, JSON.stringify({
    services: [{ id: "wifi", name: "Wi-Fi", proxies: { HTTPEnable: 0, HTTPSEnable: 0 } }],
    trusted: false,
  }));
  const log = fs.openSync(path.join(root, "app.log"), "w");
  const proc = spawn(path.resolve("bin/aicat-e2e"), ["--home", home], {
    env: { ...process.env, AICAT_E2E_BACKGROUND: "1", AICAT_E2E_PREVIEW: preview, AICAT_E2E_OS_STATE: osState },
    stdio: ["ignore", log, log],
  });
  fs.closeSync(log);
  const upstream = http.createServer((req, res) => {
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ data: [{ id: "sample-model", object: "model" }] }));
  });
  await new Promise((resolve) => upstream.listen(0, "127.0.0.1", resolve));
  const report = { passed: false, coverage: "Actual aicat UI with real Desktop service in headless Chromium; isolated Home; not native WKWebView or Codex runtime", checks: [], errors: [], samples: [], components: {} };
  let browser;
  try {
    const deadline = Date.now() + 30000;
    while (!fs.existsSync(preview)) {
      if (proc.exitCode !== null || Date.now() > deadline) throw Error("Preview unavailable");
      await pause(100);
    }
    browser = await chromium.launch({ headless: true, executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" });
    const page = await browser.newPage({ viewport: { width: 1180, height: 820 }, deviceScaleFactor: 2, reducedMotion: "reduce" });
    page.on("pageerror", (error) => report.errors.push(error.message));
    await page.goto(fs.readFileSync(preview, "utf8"));
    await page.locator("#nav-settings").click();
    async function inspect(selector, pseudo = null) {
      return page.locator(selector).first().evaluate((element, part) => {
        const style = getComputedStyle(element, part);
        return {
          width: style.width,
          height: style.height,
          font: style.fontSize,
          radius: style.borderRadius,
          padding: style.padding,
          border: style.borderTopWidth,
          lineHeight: style.lineHeight,
          gap: style.gap,
          background: style.backgroundColor,
          backdropFilter: style.backdropFilter,
          inset: style.insetInlineStart,
        };
      }, pseudo);
    }
    async function capture(name) {
      await page.locator("#notice").waitFor({ state: "hidden" });
      const viewport = page.viewportSize();
      await page.mouse.move(viewport.width - 2, viewport.height - 2);
      await page.screenshot({ path: path.join(root, name + ".png"), scale: "css" });
      report.samples.push({ name, elements: await page.locator(".side-head-title:visible, .side-item:visible, .seg:visible, .btn:visible, #popup, dialog[open]").evaluateAll((elements) => elements.map((element) => {
        const s = getComputedStyle(element), r = element.getBoundingClientRect();
        return { id: element.id, text: element.textContent.trim(), rect: { x: r.x, y: r.y, width: r.width, height: r.height }, color: s.color, background: s.backgroundColor, radius: s.borderRadius, font: s.font, border: s.borderWidth };
      })) });
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    }
    for (const theme of ["light", "dark"]) {
      const components = (report.components[theme] = {});
      await page.locator("#nav-settings").click();
      await page.locator("#settings-general").click();
      await page.locator("#preference-theme-" + theme).click();
      await page.waitForFunction((value) => document.documentElement.dataset.theme === value, theme);
      await capture(theme + "-settings");
      components.segment = await inspect("#preference-theme-light >> ..");
      components.segmentOption = await inspect("#preference-theme-light");
      const toggle = page.locator("#sidebar-toggle");
      const before = await toggle.boundingBox();
      await toggle.click();
      assert.equal(await toggle.getAttribute("aria-expanded"), "false");
      assert.equal((await toggle.boundingBox()).x, before.x);
      await capture(theme + "-collapsed");
      await toggle.click();
      await page.setViewportSize({ width: 900, height: 820 });
      await capture(theme + "-narrow");
      await page.setViewportSize({ width: 1180, height: 820 });
      await page.locator("#settings-proxy").click();
      const toggleSwitch = page.locator("#system-proxy-toggle");
      await toggleSwitch.scrollIntoViewIfNeeded();
      components.switch = await inspect("#system-proxy-toggle");
      components.switchThumb = await inspect("#system-proxy-toggle", "::after");
      await capture(theme + "-proxy");
      await toggleSwitch.click();
      await page.waitForFunction(() => document.querySelector("#system-proxy-toggle").getAttribute("aria-checked") === "true");
      components.checkedThumb = await inspect("#system-proxy-toggle", "::after");
      await capture(theme + "-proxy-on");
      await toggleSwitch.click();
      await page.waitForFunction(() => document.querySelector("#system-proxy-toggle").getAttribute("aria-checked") === "false");
      await page.locator("#nav-extensions").click();
      await page.locator("#extension-search-toggle").click();
      components.searchOffset = await page.locator("#extension-search").evaluate((input) => {
        const field = input.getBoundingClientRect();
        const icon = input.parentElement.querySelector(".icon").getBoundingClientRect();
        return icon.y + icon.height / 2 - (field.y + field.height / 2);
      });
      await capture(theme + "-search");
      await page.locator("#extension-search-toggle").click();
      await page.locator("#extension-menu").click();
      await page.locator("#popup").waitFor();
      await capture(theme + "-menu");
      components.menu = await inspect("#popup");
      components.menuItem = await inspect("#popup button");
      await page.keyboard.press("Escape");
      await page.locator("#popup").waitFor({ state: "hidden" });
      assert(await page.locator("#extension-menu").evaluate((e) => e === document.activeElement));
      await page.locator("#nav-overview").click();
      if (theme === "light") {
        await page.locator("#home-add-provider").click();
        components.field = await inspect("#provider-name");
        components.button = await inspect("#provider-save");
        await capture("light-provider-form");
        await page.locator("#provider-name").fill("UI sample");
        await page.locator("#provider-url").fill(`http://127.0.0.1:${upstream.address().port}/v1`);
        await page.locator("#provider-save").click();
      } else {
        await page.locator("[data-provider-id]").first().click();
      }
      await page.locator("#provider-delete").click();
      await page.locator("dialog[open]").waitFor();
      await capture(theme + "-dialog");
      components.dialog = await inspect("dialog[open]");
      components.backdrop = await inspect("dialog[open]", "::backdrop");
      await page.keyboard.press("Escape");
      await page.locator("dialog[open]").waitFor({ state: "hidden" });
      assert(await page.locator("#provider-delete").evaluate((e) => e === document.activeElement));
      report.checks.push(theme + ": theme persisted in UI, sidebar anchor stable, narrow layout, menu/dialog Escape and focus return");
    }
    await page.locator("#nav-settings").click();
    await page.locator("#preference-language-en").click();
    await page.waitForFunction(() => document.documentElement.lang.startsWith("en"));
    await capture("english-settings");
    for (const [theme, styles] of Object.entries(report.components)) {
      assert.deepEqual([styles.switch.width, styles.switch.height], ["32px", "20px"], `${theme}: settings switch track`);
      assert.deepEqual([styles.switchThumb.width, styles.switchThumb.height, styles.switchThumb.inset], ["16px", "16px", "2px"], `${theme}: settings switch thumb`);
      assert.equal(styles.checkedThumb.inset, "14px", `${theme}: checked thumb`);
      assert.equal(styles.searchOffset, 0, `${theme}: search icon center`);
      assert.deepEqual([styles.segment.height, styles.segment.radius, styles.segment.padding, styles.segment.gap], ["28px", "10px", "2px", "2px"], `${theme}: inset segmented control`);
      assert.deepEqual([styles.segmentOption.height, styles.segmentOption.radius], ["24px", "8px"], `${theme}: segment option`);
      assert.deepEqual([styles.menu.radius, styles.menu.padding, styles.menu.border], ["16px", "4px", "0px"], `${theme}: menu has a single shadow outline`);
      assert.deepEqual([styles.menuItem.font, styles.menuItem.radius, styles.menuItem.padding], ["13px", "12px", "4px 8px"], `${theme}: menu item`);
      assert(Math.abs(parseFloat(styles.menuItem.lineHeight) - 13 * 1.25 / 0.875) < 0.02, `${theme}: menu line height`);
      assert.deepEqual([styles.dialog.radius, styles.dialog.padding], ["24px", "20px"], `${theme}: dialog`);
      assert.equal(styles.backdrop.background, theme === "light" ? "rgba(227, 227, 227, 0.5)" : "rgba(0, 0, 0, 0.5)", `${theme}: dialog scrim`);
      assert.equal(styles.backdrop.backdropFilter, "blur(1px)", `${theme}: dialog scrim blur`);
    }
    const { field, button } = report.components.light;
    assert.deepEqual([field.height, field.font, field.padding], ["28px", "13px", "0px 10px"], "provider text field");
    assert.deepEqual([button.height, button.font, button.padding, button.gap], ["28px", "13px", "0px 10px", "4px"], "standard provider button");
    assert.deepEqual(report.errors, []);
    report.passed = true;
  } catch (error) {
    report.error = error.stack;
  } finally {
    await browser?.close();
    await new Promise((resolve) => upstream.close(resolve));
    if (proc.exitCode === null) {
      const exited = new Promise((resolve) => proc.once("exit", resolve));
      proc.kill("SIGTERM");
      await Promise.race([exited, pause(5000)]);
      if (proc.exitCode === null) proc.kill("SIGKILL");
    }
    fs.writeFileSync(path.join(root, "report.json"), JSON.stringify(report, null, 2));
  }
  console.log(JSON.stringify({ passed: report.passed, error: report.error, root }));
  if (!report.passed) process.exitCode = 1;
}
main().catch((error) => { console.error(error); process.exitCode = 1; });
