const { runPreview } = require("./preview.cjs");
const path = require("node:path");
const assert = require("node:assert/strict");

runPreview(
  {
    files: [
      "ui/src/App.vue",
      "ui/src/app.css",
      "ui/src/components/Splitter.vue",
      "ui/src/state/desktop.ts",
    ],
  },
  async ({ browser, url, root, report }) => {
    const page = await browser.newPage({
      viewport: { width: 1180, height: 820 },
      deviceScaleFactor: 2,
    });
    page.on("pageerror", (error) => report.errors.push(error.message));
    await page.goto(url);
    await page.locator("#overview").waitFor();
    page.setDefaultTimeout(10000);
    const splitter = page.locator("#sidebar-split");
    const side = page.locator("#module-page > .split:visible > .side");
    const panel = page.locator("#module-page > .split:visible > .main");
    async function verifyWidth(width) {
      assert.equal(Math.round((await side.boundingBox()).width), width);
      assert.equal(Number(await splitter.getAttribute("aria-valuenow")), width);
      const content = await panel.boundingBox();
      assert.equal(content.x, 52 + width);
      assert.equal((await page.locator(".main:visible .main-header").boundingBox()).x, content.x);
      const titlebar = await page.locator("#titlebar").boundingBox();
      assert.equal(titlebar.x + titlebar.width, content.x, "titlebar ends at the main panel");
      const handle = await splitter.boundingBox();
      assert.equal(handle.x, content.x, "separator starts at the main panel");
      assert(content.width >= 320);
      assert.equal(await page.locator(".page").evaluate(el => el.scrollWidth <= el.clientWidth), true);
    }
    async function dragTo(width) {
      const box = await splitter.boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + 100);
      await page.mouse.down();
      await page.mouse.move(52 + width, box.y + 140, { steps: 8 });
      await page.mouse.up();
      assert(!(await splitter.evaluate(el => el.classList.contains("dragging"))));
    }
    const mainEdge = (await panel.boundingBox()).x;
    const pixels = await page.screenshot({ clip: { x: mainEdge - 2, y: 5, width: 4, height: 1 } });
    report.seam = {
      mainEdge,
      columns: await page.evaluate(async (png) => {
        const image = new Image();
        image.src = "data:image/png;base64," + png;
        await image.decode();
        const canvas = document.createElement("canvas");
        canvas.width = image.width;
        canvas.height = image.height;
        const ctx = canvas.getContext("2d");
        ctx.drawImage(image, 0, 0);
        const rgba = ctx.getImageData(0, 0, image.width, 1).data;
        return Array.from({ length: image.width }, (_, i) => Array.from(rgba.slice(i * 4, i * 4 + 3)));
      }, pixels.toString("base64")),
    };
    await page.screenshot({ path: path.join(root, "default-width.png") });
    await verifyWidth(238);
    const [sideColor, , , sideEdge, seamColor, mainEdgeColor, , mainColor] = report.seam.columns;
    assert.deepEqual(sideEdge, sideColor, "no second line inside the sidebar");
    assert.notDeepEqual(seamColor, mainColor, "separator is visible");
    assert.deepEqual(mainEdgeColor, mainColor, "separator occupies exactly one column");
    await dragTo(120);
    await verifyWidth(238);
    await splitter.press("ArrowLeft");
    await verifyWidth(238);
    report.checks.push("Default width equals the 238px lower bound; pointer and keyboard cannot go below it; separator is one physical pixel");
    await dragTo(700);
    await verifyWidth(520);
    await page.screenshot({ path: path.join(root, "overview-light-max.png") });
    await page.locator("#sidebar-toggle").click();
    assert.equal(await splitter.count(), 0);
    assert.equal((await panel.boundingBox()).x, 52);
    await page.locator("#sidebar-toggle").click();
    await verifyWidth(520);
    await splitter.press("Home");
    await verifyWidth(238);
    await splitter.press("ArrowRight");
    await verifyWidth(246);
    await splitter.press("End");
    await verifyWidth(520);
    await page.locator("#nav-settings").click();
    await page.locator("#preference-theme-dark").click();
    await page.waitForFunction(() => document.documentElement.dataset.theme === "dark");
    for (const route of ["overview", "messages", "traffic", "extensions", "settings"]) {
      await page.locator("#nav-" + route).click();
      await verifyWidth(520);
    }
    await page.screenshot({ path: path.join(root, "settings-dark-max.png") });
    report.checks.push("The shared splitter clamps at 520px, restores after collapse, supports keyboard resize and preserves width across modules and themes");
    await page.locator("#settings-proxy").click();
    await verifyWidth(520);
    await page.locator("#nav-extensions").click();
    await page.locator("#extensions-all").click();
    await page.locator("#extension-search").fill("codex");
    await dragTo(336);
    await verifyWidth(336);
    assert.equal(await page.locator("#extension-search").inputValue(), "codex");
    await page.locator("#nav-messages").click();
    await verifyWidth(336);
    await page.locator("#history-back").click();
    await verifyWidth(336);
    assert.equal(await page.locator("#extension-search").inputValue(), "codex");
    await page.locator("#history-forward").click();
    await verifyWidth(336);
    await page.evaluate(() => window.desktop.navigate("extension-diagnostics", { extension: "traffic" }));
    await verifyWidth(336);
    report.checks.push("Shared width survives pages, proxy/diagnostics, history and preserves search");
    await splitter.press("End");
    await page.setViewportSize({ width: 760, height: 820 });
    await page.waitForFunction(() => document.querySelector("#sidebar-split").getAttribute("aria-valuenow") === "388");
    await verifyWidth(388);
    await dragTo(700);
    await verifyWidth(388);
    await page.screenshot({ path: path.join(root, "narrow-max.png") });
    await page.setViewportSize({ width: 1180, height: 820 });
    await splitter.press("Home");
    const box = await splitter.boundingBox();
    await page.mouse.move(box.x, box.y + 100);
    await page.mouse.down();
    await page.mouse.move(52 + 320, box.y + 100, { steps: 4 });
    await splitter.dispatchEvent("pointercancel", { pointerId: 1 });
    await page.mouse.up();
    assert(!(await splitter.evaluate(el => el.classList.contains("dragging"))));
    await dragTo(336);
    await verifyWidth(336);
    report.checks.push("Window narrowing reserves 320px for content; cancelled pointer drag cleans up and can restart");
    for (const route of ["overview", "connect", "provider"]) {
      await page.evaluate(route => window.desktop.navigate(route), route);
      await verifyWidth(336);
    }
    await page.locator("#nav-settings").click();
    await page.locator("#preference-language-en").click();
    await page.waitForFunction(() => document.documentElement.lang === "en");
    assert.equal(await splitter.getAttribute("aria-label"), "Resize sidebar");
    report.checks.push("The splitter has an English accessible label");
  },
).catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
