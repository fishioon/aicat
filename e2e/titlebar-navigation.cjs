const fs = require("node:fs");
const path = require("node:path");
const net = require("node:net");
const crypto = require("node:crypto");
const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { chromium } = require(process.env.AICAT_PLAYWRIGHT || "playwright");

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
  const listener = net.createServer();
  await new Promise((resolve) => listener.listen(0, "127.0.0.1", resolve));
  const port = listener.address().port;
  await new Promise((resolve) => listener.close(resolve));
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
        "e2e/titlebar-navigation.cjs",
      ].map((file) => [file, sha256(file)]),
    ),
    checks: [],
    errors: [],
  };
  const log = fs.openSync(path.join(root, "app.log"), "w");
  const proc = spawn(binary, ["--home", home], {
    env: {
      ...process.env,
      AICAT_E2E_BACKGROUND: "1",
      AICAT_E2E_PREVIEW: previewFile,
      AICAT_E2E_OS_STATE: osState,
    },
    stdio: ["ignore", log, log],
  });
  fs.closeSync(log);
  let browser;
  try {
    const deadline = Date.now() + 30000;
    while (!fs.existsSync(previewFile)) {
      if (proc.exitCode !== null || Date.now() > deadline)
        throw Error("Preview unavailable");
      await pause(100);
    }
    browser = await chromium.launch({
      headless: true,
      executablePath:
        process.env.AICAT_CHROMIUM ||
        "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    });
    const page = await browser.newPage({
      viewport: { width: 1180, height: 820 },
      deviceScaleFactor: 2,
    });
    page.on("pageerror", (error) => report.errors.push(error.message));
    await page.goto(fs.readFileSync(previewFile, "utf8"));
    await page.locator("#overview").waitFor();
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
          const sideHeader = await side.locator(".side-head").evaluate((header) => {
            const bounds = header.getBoundingClientRect();
            const center = (bounds) => [
              bounds.x + bounds.width / 2,
              bounds.y + bounds.height / 2,
            ];
            const rail = [...document.querySelectorAll("#navigation > button")].map(
              (button) => {
                const bounds = button.getBoundingClientRect();
                return {
                  id: button.id,
                  center: center(bounds),
                  size: [bounds.width, bounds.height],
                  icon: center(button.querySelector("svg").getBoundingClientRect()),
                };
              },
            );
            const title = header.querySelector(".side-head-title");
            const titleStyle = getComputedStyle(title);
            const initialRows = header.parentElement.querySelectorAll(".side-scroll > :is(.side-item, .side-group)");
            const firstRow = header.parentElement.querySelector(".side-scroll :is(.side-item, .side-group-btn, .room-empty-list)");
            const firstRowBounds = firstRow?.getBoundingClientRect();
            const standaloneGap = initialRows[0]?.matches(".side-item") && initialRows[1]?.matches(".side-item")
              ? initialRows[1].getBoundingClientRect().top - initialRows[0].getBoundingClientRect().bottom
              : null;
            return {
              headerOffset: center(bounds)[1] - rail[0].center[1],
              titleOffset: center(title.getBoundingClientRect())[1] - rail[0].center[1],
              rail,
              firstRowInset: firstRowBounds ? firstRowBounds.top - bounds.bottom : null,
              standaloneGap,
              titleSize: titleStyle.fontSize,
              titleLineHeight: titleStyle.lineHeight,
            };
          });
          report.sidebarLayout ??= [];
          report.sidebarLayout.push({ module, theme, width, ...sideHeader });
          if (width === 1180) {
            await page.mouse.move(1178, 818);
            const { x, width } = await side.boundingBox();
            await page.screenshot({
              path: path.join(root, `sidebar-${module}-${theme}.png`),
              clip: { x: 0, y: 0, width: x + width, height: 400 },
            });
          }
          const expectedCenters = [
            ["nav-overview", [26, 69]],
            ["nav-messages", [26, 113]],
            ["nav-traffic", [26, 157]],
            ["nav-extensions", [26, 201]],
            ["nav-settings", [26, 790]],
          ];
          assert.deepEqual(
            sideHeader.rail.map(({ id, center }) => [id, center]),
            expectedCenters,
            `${module}: every rail button center in window CSS pixels`,
          );
          for (const { id, center, size, icon } of sideHeader.rail) {
            assert.deepEqual(size, [36, 36], `${id}: button size`);
            assert.deepEqual(icon, center, `${id}: SVG center vs. button center`);
          }
          assert.equal(sideHeader.headerOffset, 0, `${module}: title row vs. first rail button`);
          assert.equal(sideHeader.titleOffset, 0, `${module}: title text box vs. first rail button`);
          assert.equal(sideHeader.firstRowInset, 4, `${module}: first row inset`);
          if (sideHeader.standaloneGap !== null) assert.equal(sideHeader.standaloneGap, 1);
          assert.equal(sideHeader.titleSize, "18px");
          assert.equal(sideHeader.titleLineHeight, "24px");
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
          assert.equal(content.x, 290);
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
          assert(collapsed.x >= historyForward.x + historyForward.width + 8);
          assert.equal(collapsedContent.x, 52);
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
