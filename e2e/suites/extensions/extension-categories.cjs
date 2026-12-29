const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

async function extensionCategories({ page, root, home, url, rpc, wait, errors }) {
  const checks = [];
  const external = [];
  const { origin } = new URL(url);
  page.on("request", (req) => {
    if (!req.url().startsWith(origin) && !req.url().startsWith("data:")) external.push(req.url());
  });
  await page.locator("#nav-extensions").click();
  const channels = ["wecom-local", "xchat"];
  const agents = ["codex", "dsh"];
  const all = (await rpc("State")).extensions;
  assert.ok(!all.some((item) => item.id === "mcp"));
  const installed = all.filter((i) => i.installed).map((i) => i.id).sort();
  const search = page.locator("#extension-search");
  const installedSection = page.locator("#module-sidebar .side-group").filter({ has: page.locator("#extensions-installed") });
  const visible = () => page.locator(".ext-dir-row").evaluateAll((items) => items.map((i) => i.id.replace("directory-extension-", "")).sort());
  const expectDirectory = (ids) => wait(async () => JSON.stringify(await visible()) === JSON.stringify([...ids].sort()));
  const directory = async () => { await page.locator("#extensions-all").click(); await search.waitFor(); };
  const checkInstalled = async () => {
    assert.deepEqual(await installedSection.locator(".xitem").evaluateAll((items) => items.map((i) => i.id.replace("extension-", "")).sort()), installed);
    assert.equal(await installedSection.locator(".side-group-btn .num").innerText(), String(installed.length));
  };

  for (const [language, theme] of [["zh-Hans", "light"], ["en", "dark"]]) {
    await rpc("SetPreferences", { language, theme });
    await page.waitForFunction(({ language: l, theme: t }) => document.documentElement.lang === l && document.documentElement.dataset.theme === t, { language, theme });
    await directory();
    await search.fill("");
    await page.locator("#extension-cat-all").click();
    await expectDirectory(all.map((i) => i.id));
    await checkInstalled();
    await page.locator("#extension-source-filter").click();
    await page.getByRole("menuitem", { name: language === "en" ? "Recommended" : "官方推荐" }).click();
    await expectDirectory([...channels, ...agents]);
    await page.locator("#extension-source-filter").click();
    await page.getByRole("menuitem").first().click();
    await page.locator("#extension-cat-channel").click();
    await expectDirectory(channels);
    await search.fill("no-such-channel");
    await page.locator(".ext-dir-empty").waitFor();
    assert.equal(await page.locator("#search-acp").count(), 0);
    await search.fill("");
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
      assert(await info.locator("dl").isVisible());
      assert.equal(await info.locator("dd").nth(2).innerText(), "GitHub");
      const ext = all.find((x) => x.id === id);
      assert.equal(ext.packageOrigin, "https://github.com/fishioon/aicat-" + id);
      assert.equal(ext.version, "");
      assert.equal(await info.locator("dd").nth(3).innerText(), language === "en" ? "Default branch" : "默认分支");
      assert.equal(await page.locator("#extension-package-source code").innerText(), ext.package);
      await page.screenshot({ path: path.join(root, `${id}-${language}-${theme}.png`), fullPage: true });
      await directory();
      await expectDirectory(channels);
    }
    await page.locator("#extension-cat-core").click();
    await expectDirectory(["traffic"]);
    assert.equal(await page.locator("#extension-cat-core .num").innerText(), "1");
    await page.locator("#extension-cat-agent").click();
    await expectDirectory(agents);
    await search.fill("Claude Code");
    await page.locator("#search-acp").waitFor();
    await search.fill("");
    assert.equal(await page.locator("#extensions-all .num").innerText(), String(all.length));
    await page.locator("#extension-cat-all").click();
    await search.fill(language === "en" ? "  mEsSaGe ChAnNeLs  " : "  消息渠道  ");
    await expectDirectory(channels);
    await search.fill("no-such-extension-category");
    await expectDirectory([]);
    await page.locator(".ext-dir-empty").waitFor();
    await checkInstalled();
    await page.locator(".ext-dir-empty").getByRole("button", { name: language === "en" ? "Reset filters" : "重置筛选", exact: true }).click();
    await expectDirectory(all.map((i) => i.id));
    await search.fill("wecom-local");
    await expectDirectory(["wecom-local"]);
    await search.fill(language === "en" ? "Network" : "网络");
    await expectDirectory(["traffic"]);
    await search.fill("");
    await page.screenshot({ path: path.join(root, `extensions-${language}-${theme}.png`) });
    checks.push(`${language} ${theme}: category tabs, search, reset, 1180/860px directory and package info work`);
  }
  await installedSection.locator(".side-group-btn").click();
  assert.equal(await installedSection.locator(".xitem").count(), 0);
  await installedSection.locator(".side-group-btn").click();
  await checkInstalled();
  await page.locator("#directory-extension-codex").click();
  await page.locator(".agent-detail").waitFor();
  assert.equal(await page.locator("#feature-codex").count(), 0);
  await page.locator("#extension-traffic").click();
  await page.locator("#feature-traffic").click();
  await wait(async () => !(await rpc("State")).extensions.find((i) => i.id === "traffic").enabled);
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
  for (const item of (await rpc("State")).extensions.filter((i) => channels.includes(i.id))) {
    assert.deepEqual(item.categories, ["消息渠道"]);
    assert.equal(item.enabled, false);
    assert.equal(item.installed, false);
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(external, []);
  assert.equal(fs.existsSync(path.join(home, "state/channel-host")), false);
  checks.push("installed collapse, Codex snippet, traffic toggle reload, and category metadata verified");
  return { passed: true, checks };
}

module.exports = {
  fn: extensionCategories,
  opts: {
    config: "",
    viewport: { width: 1180, height: 1000 },
    fixture: { trusted: false, proxy: { http: { enabled: false }, https: { enabled: false } } },
  },
};
