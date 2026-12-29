const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { runE2E, setLocale } = require("../../lib/harness.cjs");

module.exports = () => runE2E({ scenario: "desktop-shell", upstream: true }, async ({ page, root, send, api, wait, shot, check }) => {
    await setLocale(page, "zh-Hans");
    await page.waitForFunction(() => !document.body.classList.contains("busy"));
    await page.locator("#nav-overview").click();
    await page.locator("#access-guide").click();
    await page.locator("#service-mcp").click();
    await page.locator("#service-access[open]").waitFor();
    const breadcrumb = await page.locator("#breadcrumb").innerText();
    for (const key of ["Meta+,", "Meta+[", "Meta+]"]) {
      await page.keyboard.press(key);
      assert.equal(await page.locator("#breadcrumb").innerText(), breadcrumb, "modal must keep navigation behind it unchanged");
    }
    await page.getByRole("dialog", { name: "接入指南", exact: true }).waitFor();
    await page.keyboard.press("Escape");
    await page.locator("#service-access[open]").waitFor({ state: "hidden" });
    assert.equal(await page.evaluate(() => document.activeElement?.id), "access-guide");
    await page.keyboard.press("Meta+,"); await page.locator("#settings-general").waitFor();
    await page.keyboard.press("Meta+["); await page.locator("#access-guide").waitFor();
    assert.equal(await page.locator("#nav-more, #more-pop").count(), 0);
    await page.locator("#nav-extensions").click();
    await page.locator("#extensions-all").click();
    await page.locator("#directory-extension-traffic").click();
    await page.locator("#extension-menu").click(); await page.locator("#popup").waitFor();
    await page.keyboard.press("Meta+,"); await page.locator("#settings-general").waitFor();
    assert.equal(await page.locator("#popup").count(), 0, "navigation must dismiss an old context menu");

    await page.locator("#nav-traffic").click();
    await page.locator("#recording").click();
    await send("/shell-layout?view=detail");
    await wait(async () => (await api()).length === 1);
    await page.locator(".traffic-row").click(); await page.locator("#details").waitFor();
    const sizes = {};
    for (const [id, dx, dy] of [["list-split", 0, 100], ["detail-split", 130, 0]]) {
      const sp = page.locator("#" + id);
      const before = Number(await sp.getAttribute("aria-valuenow"));
      const box = await sp.boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await page.mouse.down();
      await page.mouse.move(box.x + box.width / 2 + dx, box.y + box.height / 2 + dy, { steps: 6 });
      await page.mouse.up();
      const after = Number(await sp.getAttribute("aria-valuenow"));
      assert(after > before, id + " drag must resize panes");
      await sp.focus();
      await page.keyboard.press(id === "list-split" ? "ArrowUp" : "ArrowLeft");
      assert.equal(Number(await sp.getAttribute("aria-valuenow")), after - 1);
      sizes[id] = { before, after };
    }
    await shot("layout-resized");
    await page.keyboard.press("Meta+k");
    assert.equal(await page.evaluate(() => document.activeElement?.id), "search");
    await page.locator("#rows-viewport").focus();
    await page.keyboard.press("Escape");
    await page.locator("#details").waitFor({ state: "hidden" });
    assert.equal(await page.evaluate(() => document.activeElement?.id), "rows-viewport");
    fs.writeFileSync(path.join(root, "layout-proof.json"), JSON.stringify(sizes, null, 2));
    check("Modal blocks shortcuts, Escape restores focus, popup dismisses on nav, splitters resize with mouse/keyboard");
  });
