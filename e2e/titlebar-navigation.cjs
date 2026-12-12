const { freePort, launchBrowser, startDesktop, waitForPreview } = require("./preview.cjs");
const fs = require("node:fs");
const path = require("node:path");
const crypto = require("node:crypto");
const assert = require("node:assert/strict");

const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
const root = path.resolve(
  process.argv[3] || "build/titlebar-navigation-" + Date.now(),
);
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const sha256 = (file) =>
  crypto.createHash("sha256").update(fs.readFileSync(file)).digest("hex");

async function main() {
  const home = path.join(root, "home");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  const previewFile = path.join(root, "preview-url");
  const osState = path.join(root, "os-state.json");
  const port = await freePort();
  fs.writeFileSync(
    path.join(home, "aicat.yaml"),
    `gateway:\n  addr: 127.0.0.1:${port}\nextensions:\n  traffic:\n    enabled: true\nui:\n  language: zh-Hans\n  theme: light\n`,
  );
  fs.writeFileSync(osState, JSON.stringify({ services: [], trusted: false }));
  const report = {
    passed: false,
    command: process.argv,
    coverage:
      "Headless Chromium with real Desktop service and hidden native app; no native window acceptance",
    hashes: Object.fromEntries(
      [
        binary,
        "ui/src/App.vue",
        "ui/src/app.css",
        "ui/src/components/SidebarPanel.vue",
        "ui/src/components/SidebarToggle.vue",
        "ui/src/state/desktop.ts",
        "e2e/titlebar-navigation.cjs",
      ].map((file) => [file, sha256(file)]),
    ),
    checks: [],
    errors: [],
  };
  const log = fs.openSync(path.join(root, "app.log"), "w");
  const proc = startDesktop(binary, { home, previewFile, osState, log });
  fs.closeSync(log);
  let browser;
  try {
    await waitForPreview(proc, previewFile, 30000);
    browser = await launchBrowser();
    const page = await browser.newPage({
      viewport: { width: 1180, height: 820 },
      deviceScaleFactor: 2,
    });
    page.on("pageerror", (error) => report.errors.push(error.message));
    await page.addInitScript(() => {
      Object.defineProperty(navigator, "platform", { value: "MacIntel" });
    });
    const url = fs.readFileSync(previewFile, "utf8");
    await page.goto(url);
    await page.locator("#overview").waitFor();
    assert.equal(await page.locator(".window-brand").count(), 0);
    for (const theme of ["light", "dark"]) {
      if ((await page.locator("html").getAttribute("data-theme")) !== theme) {
        await page.locator("#nav-settings").click();
        await page.locator("#preference-theme-" + theme).click();
      }
      await page.waitForFunction(
        (value) => document.documentElement.dataset.theme === value,
        theme,
      );
      for (const width of [1180, 860]) {
        await page.setViewportSize({ width, height: 820 });
        for (const module of ["overview", "messages", "traffic", "extensions", "settings"]) {
          await page.locator("#nav-" + module).click();
          const side = page.locator("#module-page > .split > .side:visible");
          await side.waitFor();
          if (width === 1180) {
            await page.mouse.move(1178, 818);
            const { x, width } = await side.boundingBox();
            await page.screenshot({
              path: path.join(root, `sidebar-${module}-${theme}.png`),
              clip: { x: 0, y: 0, width: x + width, height: 400 },
            });
          }
          const headerLead = page
            .locator("#module-page > .split > .main:visible > .main-header > :first-child")
            .first();
          const mainHeader = await page
            .locator("#module-page > .split > .main:visible > .main-header")
            .boundingBox();
          const expanded = await headerLead.boundingBox();
          const content = await page
            .locator("#module-page > .split > .main:visible")
            .boundingBox();
          const controls = await page.locator("#sidebar-toggle").boundingBox();
          const regions = await page.locator("#sidebar-toggle").evaluate((toggle) => {
            const left = toggle.getBoundingClientRect();
            const back = document.getElementById("history-back").getBoundingClientRect();
            const regionAt = (x, y) => getComputedStyle(document.elementFromPoint(x, y)).getPropertyValue("--app-region").trim();
            const gap = (left.right + back.left) / 2;
            return [regionAt(gap, 4), regionAt(gap, 22), regionAt(gap, 40), regionAt(left.x + left.width / 2, 22)];
          });
          assert.deepEqual(regions, ["drag", "drag", "drag", "no-drag"]);
          assert.equal(mainHeader.x, content.x);
          const sideBounds = await side.boundingBox();
          assert(content.x >= sideBounds.x + sideBounds.width);
          assert(expanded.x >= content.x);
          await page.locator("#sidebar-toggle").click();
          await side.waitFor({ state: "hidden" });
          const collapsed = await headerLead.boundingBox();
          const collapsedContent = await page
            .locator("#module-page > .split > .main:visible")
            .boundingBox();
          const historyForward = await page
            .locator("#history-forward")
            .boundingBox();
          assert(collapsed.x < expanded.x);
          assert(collapsed.x >= historyForward.x + historyForward.width);
          assert(collapsedContent.x < content.x);
          assert.deepEqual(
            await page.locator("#sidebar-toggle").boundingBox(),
            controls,
          );
          await page.screenshot({
            path: path.join(root, `${module}-${theme}-${width}-collapsed.png`),
          });
          await page.locator("#sidebar-toggle").press("Enter");
          await side.waitFor();
          assert.equal((await headerLead.boundingBox()).x, expanded.x);
          await page.screenshot({
            path: path.join(root, `${module}-${theme}-${width}-expanded.png`),
          });
          report.checks.push({
            module,
            theme,
            width,
            expandedX: expanded.x,
            collapsedX: collapsed.x,
          });
        }
      }
    }
    await page.locator("#sidebar-toggle").click();
    await page.locator("#nav-extensions").click();
    const collapsedX = (await page.locator("#breadcrumb").boundingBox()).x;
    assert.equal(
      await page.locator("#sidebar-toggle").getAttribute("aria-expanded"),
      "false",
    );
    await page.locator("#history-back").click();
    assert.equal(
      (await page.locator("#breadcrumb").boundingBox()).x,
      collapsedX,
    );
    await page.locator("#nav-overview").click();
    await page.locator("#overview").waitFor();
    assert(await page.locator("#sidebar-toggle").isEnabled());
    assert.equal(
      (await page.locator("#breadcrumb").boundingBox()).x,
      collapsedX,
    );
    await page.locator("#nav-settings").click();
    await page.locator("#sidebar-toggle").click();
    await page.locator("#nav-overview").click();
    await page.locator("#overview").waitFor();
    assert((await page.locator("#breadcrumb").boundingBox()).x > collapsedX);
    report.checks.push(
      "All five modules retain sidebar visibility and alignment through navigation/history",
    );
    await page.close();
    const win = await browser.newPage({ viewport: { width: 900, height: 600 } });
    win.on("pageerror", (error) => report.errors.push(error.message));
    await win.addInitScript(() => {
      Object.defineProperty(navigator, "platform", { value: "Win32" });
    });
    await win.goto(url);
    await win.locator("#overview").waitFor();
    await win.addStyleTag({
      content: ":root { --mygo-titlebar-inset-right: 138px !important }",
    });
    const toggle = win.locator("#sidebar-toggle");
    const brand = win.locator("#titlebar .window-brand");
    assert.equal((await brand.innerText()).trim(), "AiCat");
    for (const module of ["overview", "messages", "traffic", "extensions", "settings"]) {
      await win.locator("#nav-" + module).click();
      const side = win.locator(".side:visible");
      await side.locator(".side-head #sidebar-toggle").waitFor();
      assert.equal(await toggle.getAttribute("aria-controls"), await side.getAttribute("id"));
      await toggle.press("Enter");
      await side.waitFor({ state: "hidden" });
      await win.locator("#titlebar #sidebar-toggle").waitFor();
      assert(await toggle.evaluate((el) => el === document.activeElement));
      const controls = await win.locator("#titlebar").boundingBox();
      const lead = await win.locator(".main:visible > .main-header > :first-child").first().boundingBox();
      assert(lead.x >= controls.x + controls.width);
      await win.keyboard.press("Space");
      await side.waitFor();
      assert(await toggle.evaluate((el) => el === document.activeElement));
    }
    await win.screenshot({ path: path.join(root, "windows-narrow.png") });
    report.checks.push(
      "Windows layout at 900×600 keeps the brand and a single accessible toggle, restores keyboard focus and clears the header in all five modules",
    );
    assert.deepEqual(report.errors, []);
    report.passed = true;
  } catch (error) {
    report.error = error.stack;
  } finally {
    await browser?.close();
    if (proc.exitCode === null) {
      const exited = new Promise((resolve) => proc.once("exit", resolve));
      proc.kill("SIGTERM");
      await Promise.race([exited, pause(5000)]);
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
main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
