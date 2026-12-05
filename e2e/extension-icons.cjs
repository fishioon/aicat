const { runExtensionPage, wait } = require("./fixtures/extension-page.cjs");
const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");

const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
const root = path.resolve(
  process.argv[3] ||
    "build/extension-icons-" + new Date().toISOString().replace(/[:.]/g, "-"),
);
const report = { passed: false, checks: [], command: process.argv };

runExtensionPage(binary, root, report, async ({ page, home, rpc, errors, external }) => {
  for (const theme of ["light", "dark"]) {
    await rpc("SetPreferences", [{ language: "zh-Hans", theme }]);
    await page.waitForFunction(
      (theme) => document.documentElement.dataset.theme === theme,
      theme,
    );
    for (const id of ["codex", "wecom", "wecom-local"]) {
      await page.locator("#extension-" + id).click();
      const detail = page.locator(
        `.extension-detail[data-extension="${id}"] .extension-emblem`,
      );
      await wait(() =>
        detail
          .locator("img")
          .evaluate((image) => image.complete && image.naturalWidth === 256),
      );
      const small = page.locator("#extension-" + id + " .xicon");
      const source = await detail.locator("img").getAttribute("src");
      assert(source.startsWith("/assets/"));
      assert(source.includes(id === "codex" ? "codex-" + theme : "wecom"));
      assert.equal(await small.locator("img").getAttribute("src"), source);
      for (const [icon, size] of [
        [small, 16],
        [detail, 48],
      ]) {
        const box = await icon.boundingBox();
        assert.equal(box.width, size);
        assert.equal(box.height, size);
      }
      await page.screenshot({ path: path.join(root, `${id}-${theme}.png`) });
      report.checks.push(
        `${id} ${theme}: official bundled image loads in list and detail, 16/48px layout preserved`,
      );
      if (id === "wecom") {
        if (
          !(await rpc("State")).extensions.find((x) => x.id === id).installed
        )
          await rpc("InstallExtension", [id]);

        await page.locator("#wecom-settings").waitFor();
        assert.equal(await page.locator("#wecom-send-form").count(), 0);
        await page.locator("#nav-settings").click();
        await page.locator("#preference-theme-" + theme).waitFor();
        await page.locator("#settings-proxy").click();
        await page.locator("#listener-address").waitFor();
        await page.locator("#nav-extensions").click();
        await page.locator("#extension-wecom").click();
        await page.locator("#wecom-settings").waitFor();
        assert.equal(await page.locator("#listener-address").count(), 0);
        await page.screenshot({
          path: path.join(root, `wecom-settings-${theme}.png`),
        });
        await page.locator("#extension-diagnostics").click();
        await page.locator("#wecom-diagnostics").waitFor();
        assert.equal(await page.locator("#wecom-bot-id").count(), 0);
        assert.equal(await page.locator("#wecom-send").isDisabled(), true);
        await page.screenshot({
          path: path.join(root, `wecom-diagnostics-${theme}.png`),
        });
        await page.locator("#extension-diagnostics-configure").click();
        await page
          .locator('.extension-detail[data-extension="wecom"]')
          .waitFor();
        assert.equal(await page.locator("#wecom-config").count(), 1);
        report.checks.push(
          `settings ${theme}: general/proxy preserved; extension config stays in details and diagnostics returns to config`,
        );
      }
    }
    await page.locator("#extension-traffic").click();
    assert.equal(
      await page
        .locator(
          '.extension-detail[data-extension="traffic"] .extension-emblem svg',
        )
        .count(),
      1,
    );
    assert.equal(
      await page
        .locator(
          '.extension-detail[data-extension="traffic"] .extension-emblem img',
        )
        .count(),
      0,
    );
    report.checks.push(
      `traffic ${theme}: existing functional icon preserved`,
    );
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(external, []);
  assert.equal(fs.existsSync(path.join(home, "state/channel-host")), false);
  report.checks.push(
    "icons load locally without remote requests or channel activation",
  );
});
