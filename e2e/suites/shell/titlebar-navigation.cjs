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
    await page.setViewportSize({ width:900, height:600 });
    await page.locator("#nav-traffic").click();
    await page.locator("#sidebar-split").press("End");
    for (const locale of ["en","zh-Hans"]) {
      await setLocale(page,locale);
      await page.locator("#nav-traffic").click();
      const search = await page.locator("#search").boundingBox();
      const pause = await page.locator("#recording").boundingBox();
      const more = page.locator("#traffic-actions");
      assert(search.width > 70 && search.x + search.width <= pause.x);
      assert(await more.isVisible());
      assert(!await page.locator("#clear").isVisible());
      assert(!await page.locator("#export").isVisible());
      await more.click();
      assert.equal(await page.locator("#popup [role=menuitem]").count(), 2);
      await page.keyboard.press("Escape");
      await page.locator("#nav-extensions").click();
      await page.locator("#extension-search").fill("codex");
      await page.locator("#extension-search").press("Escape");
      assert.equal(await page.locator("#extension-search").inputValue(), "");
      for (const id of ["#npm-mirror","#extension-search","#channel-package-add"]) {
        const box = await page.locator(id).boundingBox();
        assert(box && box.x >= 572 && box.x + box.width <= 900);
      }
    }
    check("Narrow toolbars keep search, capture, mirror and add accessible in both locales");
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
    await win.locator("#nav-traffic").click();
    await win.locator("#sidebar-split").press("End");
    await win.route("**/rpc", route => route.request().postDataJSON()?.method === "Desktop.ListACPAgents" ? route.fulfill({ json: [] }) : route.continue());
    await win.locator("#nav-extensions").click();
    await win.locator("#channel-package-add").click();
    await win.getByRole("menuitem", { name: /ACP Registry/ }).click();
    const back = await win.locator("#extension-back-directory").boundingBox();
    const mirror = await win.locator(".npm-mirror").boundingBox();
    const search = await win.locator("#acp-search").boundingBox();
    const refresh = await win.locator("#acp-registry-refresh").boundingBox();
    assert(back.x + back.width <= mirror.x && mirror.x + mirror.width <= search.x);
    assert(search.x + search.width <= refresh.x && refresh.x + refresh.width <= 900 - 138);
    await win.locator("#acp-search").fill("codex");
    const compactMirror = await win.locator("#npm-mirror").boundingBox();
    const focused = await win.locator("#acp-search").boundingBox();
    assert(compactMirror && compactMirror.x + compactMirror.width <= focused.x && focused.width > 40);
    await win.locator("#nav-traffic").click();
    const more = win.locator("#traffic-actions");
    const box = await more.boundingBox();
    assert(box && box.x + box.width <= 900 - 138);
    await win.locator("#search").fill("no matches");
    await more.click();
    const actions = win.locator("#popup [role=menuitem]");
    assert.equal(await actions.count(), 2);
    assert(await actions.last().isDisabled());
    await actions.first().click();
    await win.waitForFunction(() => !document.querySelector("#search").value);
    await win.locator("#sidebar-split").press("Home");
    await win.locator("#clear").waitFor();
    check("Windows compact actions stay outside the caption buttons and clear a search");
    await win.close();
    check("Windows layout at 900x600 keeps brand, focus and header clearance across all five modules");
  });
