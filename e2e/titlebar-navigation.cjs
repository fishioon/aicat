const { runPreview } = require("./preview.cjs");
const path = require("node:path");
const assert = require("node:assert/strict");

runPreview(
  {
    config: "extensions:\n  traffic:\n    enabled: true\n",
    files: [
      "ui/src/App.vue",
      "ui/src/app.css",
      "ui/src/components/SidebarPanel.vue",
      "ui/src/components/SidebarToggle.vue",
      "ui/src/state/desktop.ts",
    ],
  },
  async ({ browser, url, root, report }) => {
    const page = await browser.newPage({
      viewport: { width: 1180, height: 820 },
      deviceScaleFactor: 2,
    });
    page.on("pageerror", (error) => report.errors.push(error.message));
    await page.addInitScript(() => {
      Object.defineProperty(navigator, "platform", { value: "MacIntel" });
    });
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
  },
).catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
