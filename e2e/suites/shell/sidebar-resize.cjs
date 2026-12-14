const assert = require("node:assert/strict");
const path = require("node:path");
const { runE2E, setLocale } = require("../../lib/harness.cjs");

module.exports = () => runE2E({
    scenario: "sidebar-resize",
    config: "",
  }, async ({ browser, url, root, report, check }) => {
    const page = await browser.newPage({ viewport: { width: 1180, height: 820 }, deviceScaleFactor: 2 });
    page.on("pageerror", (e) => report.errors.push(e.message));
    await page.goto(url); await page.locator("#overview").waitFor();
    page.setDefaultTimeout(10000);
    const splitter = page.locator("#sidebar-split");
    const side = page.locator("#module-page > .split:visible > .side");
    const panel = page.locator("#module-page > .split:visible > .main");
    const verifyWidth = async (width) => {
      assert.equal(Math.round((await side.boundingBox()).width), width);
      assert.equal(Number(await splitter.getAttribute("aria-valuenow")), width);
      const content = await panel.boundingBox();
      assert.equal(content.x, 52 + width);
      assert.equal((await page.locator(".main:visible .main-header").boundingBox()).x, content.x);
      const tb = await page.locator("#titlebar").boundingBox();
      assert.equal(tb.x + tb.width, content.x, "titlebar ends at the main panel");
      assert.equal((await splitter.boundingBox()).x, content.x, "separator starts at the main panel");
      assert(content.width >= 320);
      assert.equal(await page.locator(".page").evaluate((el) => el.scrollWidth <= el.clientWidth), true);
    };
    const dragTo = async (width) => {
      const box = await splitter.boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + 100);
      await page.mouse.down();
      await page.mouse.move(52 + width, box.y + 140, { steps: 8 });
      await page.mouse.up();
      assert(!(await splitter.evaluate((el) => el.classList.contains("dragging"))));
    };
    const mainEdge = (await panel.boundingBox()).x;
    const pixels = await page.screenshot({ clip: { x: mainEdge - 2, y: 5, width: 4, height: 1 } });
    const columns = await page.evaluate(async (png) => {
      const img = new Image(); img.src = "data:image/png;base64," + png; await img.decode();
      const c = document.createElement("canvas"); c.width = img.width; c.height = img.height;
      const ctx = c.getContext("2d"); ctx.drawImage(img, 0, 0);
      const rgba = ctx.getImageData(0, 0, img.width, 1).data;
      return Array.from({ length: img.width }, (_, i) => Array.from(rgba.slice(i * 4, i * 4 + 3)));
    }, pixels.toString("base64"));
    await page.screenshot({ path: path.join(root, "default-width.png") });
    await verifyWidth(238);
    const [sideColor, , , sideEdge, seamColor, mainEdgeColor, , mainColor] = columns;
    assert.deepEqual(sideEdge, sideColor, "no second line inside the sidebar");
    assert.notDeepEqual(seamColor, mainColor, "separator is visible");
    assert.deepEqual(mainEdgeColor, mainColor, "separator occupies exactly one column");
    await dragTo(120); await verifyWidth(238);
    await splitter.press("ArrowLeft"); await verifyWidth(238);
    check("Default width 238px lower bound and 1px physical separator");

    await dragTo(700); await verifyWidth(520);
    await page.screenshot({ path: path.join(root, "overview-light-max.png") });
    await page.locator("#sidebar-toggle").click();
    assert.equal(await splitter.count(), 0); assert.equal((await panel.boundingBox()).x, 52);
    await page.locator("#sidebar-toggle").click(); await verifyWidth(520);
    await splitter.press("Home"); await verifyWidth(238);
    await splitter.press("ArrowRight"); await verifyWidth(246);
    await splitter.press("End"); await verifyWidth(520);
    await setLocale(page, null, "dark");
    for (const r of ["overview", "messages", "traffic", "extensions", "settings"]) { await page.locator("#nav-" + r).click(); await verifyWidth(520); }
    await page.screenshot({ path: path.join(root, "settings-dark-max.png") });
    check("Clamps at 520px, restores after collapse, keyboard resize and theme persistence");

    await page.locator("#settings-proxy").click(); await verifyWidth(520);
    await page.locator("#nav-extensions").click(); await page.locator("#extensions-all").click();
    await page.locator("#extension-search").fill("codex");
    await dragTo(336); await verifyWidth(336);
    assert.equal(await page.locator("#extension-search").inputValue(), "codex");
    await page.locator("#nav-messages").click(); await verifyWidth(336);
    await page.locator("#history-back").click(); await verifyWidth(336);
    assert.equal(await page.locator("#extension-search").inputValue(), "codex");
    await page.locator("#history-forward").click(); await verifyWidth(336);
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-traffic").click();
    await verifyWidth(336);
    check("Shared width survives pages, extension details, history and search");

    await splitter.press("End");
    await page.setViewportSize({ width: 760, height: 820 });
    await page.waitForFunction(() => document.querySelector("#sidebar-split").getAttribute("aria-valuenow") === "388");
    await verifyWidth(388); await dragTo(700); await verifyWidth(388);
    await page.screenshot({ path: path.join(root, "narrow-max.png") });
    await page.setViewportSize({ width: 1180, height: 820 });
    await splitter.press("Home");
    const box = await splitter.boundingBox();
    await page.mouse.move(box.x, box.y + 100); await page.mouse.down();
    await page.mouse.move(52 + 320, box.y + 100, { steps: 4 });
    await splitter.dispatchEvent("pointercancel", { pointerId: 1 });
    await page.mouse.up();
    assert(!(await splitter.evaluate((el) => el.classList.contains("dragging"))));
    await dragTo(336); await verifyWidth(336);
    for (const r of ["overview", "connect", "provider"]) { await page.evaluate((r) => window.desktop.navigate(r), r); await verifyWidth(336); }
    await setLocale(page, "en");
    assert.equal(await splitter.getAttribute("aria-label"), "Resize sidebar");
    await page.close();
    check("Narrowing clamp, pointercancel recovery and English accessible label");
  });
