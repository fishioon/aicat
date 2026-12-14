const assert = require("node:assert/strict");
const path = require("node:path");
const { runE2E, setLocale } = require("../../lib/harness.cjs");

module.exports = () => runE2E({
    scenario: "titlebar-navigation",
    config: "extensions:\n  traffic:\n    enabled: true\n",
  }, async ({ browser, url, root, report, check }) => {
    const page = await browser.newPage({ viewport: { width: 1180, height: 820 }, deviceScaleFactor: 2 });
    page.on("pageerror", (e) => report.errors.push(e.message));
    await page.addInitScript(() => { Object.defineProperty(navigator, "platform", { value: "MacIntel" }); });
    await page.goto(url); await page.locator("#overview").waitFor();
    assert.equal(await page.locator(".window-brand").count(), 0);
    for (const theme of ["light", "dark"]) {
      if ((await page.locator("html").getAttribute("data-theme")) !== theme) await setLocale(page, null, theme);
      for (const width of [1180, 860]) {
        await page.setViewportSize({ width, height: 820 });
        for (const mod of ["overview", "messages", "traffic", "extensions", "settings"]) {
          await page.locator("#nav-" + mod).click();
          const side = page.locator("#module-page > .split > .side:visible"); await side.waitFor();
          if (width === 1180) {
            await page.mouse.move(1178, 818);
            const { x, width: sw } = await side.boundingBox();
            await page.screenshot({ path: path.join(root, `sidebar-${mod}-${theme}.png`), clip: { x: 0, y: 0, width: x + sw, height: 400 } });
          }
          const headerLead = page.locator("#module-page > .split > .main:visible > .main-header > :first-child").first();
          const mainHeader = await page.locator("#module-page > .split > .main:visible > .main-header").boundingBox();
          const expanded = await headerLead.boundingBox();
          const content = await page.locator("#module-page > .split > .main:visible").boundingBox();
          const controls = await page.locator("#sidebar-toggle").boundingBox();
          const regions = await page.locator("#sidebar-toggle").evaluate((toggle) => {
            const left = toggle.getBoundingClientRect(), back = document.getElementById("history-back").getBoundingClientRect();
            const at = (x, y) => getComputedStyle(document.elementFromPoint(x, y)).getPropertyValue("--app-region").trim();
            const gap = (left.right + back.left) / 2;
            return [at(gap, 4), at(gap, 22), at(gap, 40), at(left.x + left.width / 2, 22)];
          });
          assert.deepEqual(regions, ["drag", "drag", "drag", "no-drag"]);
          assert.equal(mainHeader.x, content.x);
          const sideBounds = await side.boundingBox();
          assert(content.x >= sideBounds.x + sideBounds.width && expanded.x >= content.x);
          await page.locator("#sidebar-toggle").click(); await side.waitFor({ state: "hidden" });
          const collapsed = await headerLead.boundingBox();
          const collapsedContent = await page.locator("#module-page > .split > .main:visible").boundingBox();
          const fwd = await page.locator("#history-forward").boundingBox();
          assert(collapsed.x < expanded.x && collapsed.x >= fwd.x + fwd.width && collapsedContent.x < content.x);
          assert.deepEqual(await page.locator("#sidebar-toggle").boundingBox(), controls);
          await page.screenshot({ path: path.join(root, `${mod}-${theme}-${width}-collapsed.png`) });
          await page.locator("#sidebar-toggle").press("Enter"); await side.waitFor();
          assert.equal((await headerLead.boundingBox()).x, expanded.x);
          await page.screenshot({ path: path.join(root, `${mod}-${theme}-${width}-expanded.png`) });
        }
      }
    }
    await page.locator("#sidebar-toggle").click();
    await page.locator("#nav-extensions").click();
    const collapsedX = (await page.locator("#breadcrumb").boundingBox()).x;
    assert.equal(await page.locator("#sidebar-toggle").getAttribute("aria-expanded"), "false");
    await page.locator("#history-back").click();
    assert.equal((await page.locator("#breadcrumb").boundingBox()).x, collapsedX);
    await page.locator("#nav-overview").click(); await page.locator("#overview").waitFor();
    assert(await page.locator("#sidebar-toggle").isEnabled());
    assert.equal((await page.locator("#breadcrumb").boundingBox()).x, collapsedX);
    await page.locator("#nav-settings").click(); await page.locator("#sidebar-toggle").click();
    await page.locator("#nav-overview").click(); await page.locator("#overview").waitFor();
    assert((await page.locator("#breadcrumb").boundingBox()).x > collapsedX);
    check("All five modules retain sidebar visibility and alignment through navigation/history");
    await page.close();

    const win = await browser.newPage({ viewport: { width: 900, height: 600 } });
    win.on("pageerror", (e) => report.errors.push(e.message));
    await win.addInitScript(() => { Object.defineProperty(navigator, "platform", { value: "Win32" }); });
    await win.goto(url); await win.locator("#overview").waitFor();
    await win.addStyleTag({ content: ":root { --mygo-titlebar-inset-right: 138px !important }" });
    const toggle = win.locator("#sidebar-toggle");
    assert.equal((await win.locator("#titlebar .window-brand").innerText()).trim(), "AiCat");
    for (const mod of ["overview", "messages", "traffic", "extensions", "settings"]) {
      await win.locator("#nav-" + mod).click();
      const side = win.locator(".side:visible");
      await side.locator(".side-head #sidebar-toggle").waitFor();
      assert.equal(await toggle.getAttribute("aria-controls"), await side.getAttribute("id"));
      await toggle.press("Enter"); await side.waitFor({ state: "hidden" });
      await win.locator("#titlebar #sidebar-toggle").waitFor();
      assert(await toggle.evaluate((el) => el === document.activeElement));
      const controls = await win.locator("#titlebar").boundingBox();
      const lead = await win.locator(".main:visible > .main-header > :first-child").first().boundingBox();
      assert(lead.x >= controls.x + controls.width);
      await win.keyboard.press("Space"); await side.waitFor();
      assert(await toggle.evaluate((el) => el === document.activeElement));
    }
    await win.screenshot({ path: path.join(root, "windows-narrow.png") });
    await win.close();
    check("Windows layout at 900x600 keeps brand, focus and header clearance across all five modules");
  });
