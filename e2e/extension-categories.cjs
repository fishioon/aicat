const { runExtensionPage, wait } = require("./fixtures/extension-page.cjs");
const fs = require("node:fs");
const path = require("node:path");
const crypto = require("node:crypto");
const assert = require("node:assert/strict");

const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
const root = path.resolve(
  process.argv[3] ||
    "build/extension-categories-" +
      new Date().toISOString().replace(/[:.]/g, "-"),
);
const report = {
  passed: false,
  checks: [],
  command: process.argv,
  binarySHA256: crypto
    .createHash("sha256")
    .update(fs.readFileSync(binary))
    .digest("hex"),
  coverage:
    "Headless Chromium and real Desktop service; hidden native app; no native window acceptance",
};

runExtensionPage(binary, root, report, async ({ page, home, rpc, errors, external }) => {
  const channels = ["wecom-local", "wechat-linux", "wecom"];
  const all = (await rpc("State")).extensions;
  const installed = all.filter((item) => item.installed).map((item) => item.id).sort();
  const search = page.locator("#extension-search");
  const installedSection = page.locator("#module-sidebar .side-group").filter({
    has: page.locator("#extensions-installed"),
  });
  const visible = () => page.locator(".ext-dir-row").evaluateAll((items) =>
    items.map((item) => item.id.replace("directory-extension-", "")).sort());
  async function expectDirectory(ids) {
    await wait(async () => JSON.stringify(await visible()) === JSON.stringify([...ids].sort()));
  }
  async function directory() {
    await page.locator("#extensions-all").click();
    await search.waitFor();
  }
  async function checkInstalled() {
    assert.deepEqual(await installedSection.locator(".xitem").evaluateAll((items) =>
      items.map((item) => item.id.replace("extension-", "")).sort()), installed);
    assert.equal(await installedSection.locator(".side-group-btn .num").innerText(), String(installed.length));
  }
  for (const language of ["zh-Hans", "en"]) {
    for (const theme of ["light", "dark"]) {
      await rpc("SetPreferences", [{ language, theme }]);
      await page.waitForFunction(({ language, theme }) =>
        document.documentElement.lang === language && document.documentElement.dataset.theme === theme,
        { language, theme });
      await directory();
      await search.fill("");
      await page.locator("#extension-cat-all").click();
      await expectDirectory(all.map((item) => item.id));
      await checkInstalled();
      await page.locator("#extension-cat-channel").click();
      await expectDirectory(channels);
      assert.equal(await page.locator("#extension-cat-channel").getAttribute("aria-selected"), "true");
      for (const id of channels) {
        const item = page.locator("#directory-extension-" + id);
        for (const width of [1180, 860]) {
          await page.setViewportSize({ width, height: 1000 });
          const nameBox = await item.locator(".ext-dir-name").boundingBox();
          const itemBox = await item.boundingBox();
          assert(nameBox.width > 0 && nameBox.x >= itemBox.x && nameBox.x + nameBox.width <= itemBox.x + itemBox.width);
        }
        await item.click();
        await page.locator(`.extension-detail[data-extension="${id}"]`).waitFor();
        assert.equal(await page.locator(".extension-detail [role=tablist]").count(), 0);
        const info = page.locator("#extension-information");
        assert.equal(await info.getAttribute("open"), null);
        assert.equal(await info.locator("dl").isVisible(), false);
        await info.locator("summary").click();
        assert.equal(await info.locator("dd").nth(2).innerText(), id === "wecom" ? "OpenClaw" : "NPM");
        await page.screenshot({ path: path.join(root, `${id}-${language}-${theme}.png`), fullPage: true });
        await directory();
        await expectDirectory(channels);
      }
      await page.locator("#extension-cat-core").click();
      await expectDirectory(["traffic", "codex", "mcp"]);
      await page.locator("#extension-cat-all").click();
      await search.fill(language === "en" ? "  mEsSaGe ChAnNeLs  " : "  消息渠道  ");
      await expectDirectory(channels);
      await search.fill("no-such-extension-category");
      await expectDirectory([]);
      await page.locator(".ext-dir-empty").waitFor();
      await checkInstalled();
      await page.locator(".ext-dir-empty button").click();
      await expectDirectory(all.map((item) => item.id));
      await search.fill("wecom-local");
      await expectDirectory(["wecom-local"]);
      await search.fill(language === "en" ? "Network" : "网络");
      await expectDirectory(["traffic"]);
      await search.fill("");
      await page.screenshot({ path: path.join(root, `extensions-${language}-${theme}.png`) });
      report.checks.push(`${language} ${theme}: category tabs, category/identifier/text search, normalization, empty/reset state, 1180/860px directory and collapsed technical information work; installed sidebar is independent of filtering`);
    }
    await installedSection.locator(".side-group-btn").click();
    assert.equal(await installedSection.locator(".xitem").count(), 0);
    await installedSection.locator(".side-group-btn").click();
    await checkInstalled();
    await page.locator("#extension-codex").click();
    assert((await page.locator("#codex-snippet").innerText()).includes("/backend-api/codex"));
    assert(await page.locator("#codex-copy").isEnabled());
    await page.locator("#extension-traffic").click();
    await page.locator("#feature-traffic").click();
    await wait(async () => !(await rpc("State")).extensions.find((item) => item.id === "traffic").enabled);
    await checkInstalled();
    await page.locator("#nav-traffic").waitFor({ state: "detached" });
    await page.reload();
    await page.waitForFunction(() => !!window.desktop?.state());
    await page.locator("#nav-extensions").click();
    await checkInstalled();
    await page.locator("#extension-traffic").click();
    await page.locator("#feature-traffic").click();
    await page.locator("#nav-traffic").waitFor();
    await checkInstalled();
    assert.equal(await page.locator("#extension-traffic").getAttribute("aria-current"), "true");
    report.checks.push(`${language}: installed group counts/collapse, Codex snippet, traffic disable/re-enable, selection, navigation and reload work; disabling keeps an installed extension in the sidebar`);
  }
  for (const item of (await rpc("State")).extensions.filter((item) => channels.includes(item.id))) {
    assert.deepEqual(item.categories, ["消息渠道"]);
    assert.equal(item.enabled, false);
    assert.equal(item.installed, false);
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(external, []);
  assert.equal(fs.existsSync(path.join(home, "state/channel-host")), false);
  report.checks.push("categories use real Desktop metadata; no remote requests, installation or channel activation");
});
