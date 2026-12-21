const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

async function extensionIcons({ page, root, home, url, rpc, wait, errors }) {
  const checks = [];
  const external = [];
  const { origin } = new URL(url);
  page.on("request", (req) => {
    if (!req.url().startsWith(origin) && !req.url().startsWith("data:")) external.push(req.url());
  });
  await page.locator("#nav-extensions").click();
  const glyph = (selector) => page.locator(selector + " svg").evaluate((svg) => ({
    viewBox: svg.getAttribute("viewBox"),
    shapes: svg.innerHTML,
  }));
  const channels = ["xchat", "wecom-local"];
  if ((await rpc("State")).extensions.some((x) => x.id === "wecom")) channels.push("wecom");
  const rooms = channels.map((channel, i) => ({
    channel, accountKey:channel, id: channel, conversation: channel, settings: {},
    presentation: { roomid: channel, members: {} },
    displayName: ["Mika", "产品讨论", "发布助手"][i],
    lastMessage: ["Thanks for the update!", "设计稿已更新。", "构建完成。"][i],
    updatedAt: new Date(Date.now() - i * 60000).toISOString(),
  }));
  await page.route("**/rpc", (route) => {
    const { method } = route.request().postDataJSON();
    if (method === "Desktop.ListRooms") return route.fulfill({ json: rooms });
    if (method === "Desktop.ListRoomMessages") return route.fulfill({ json: [] });
    return route.continue();
  });

  for (const theme of ["light", "dark"]) {
    await rpc("SetPreferences", { language: "zh-Hans", theme });
    await page.waitForFunction((t) => document.documentElement.dataset.theme === t, theme);
    const traffic = await glyph("#nav-traffic");
    assert.deepEqual(await glyph("#extensions-all"), await glyph("#nav-extensions"));
    assert.deepEqual(await glyph("#extension-traffic"), traffic);
    assert.deepEqual(await glyph("#directory-extension-traffic .xicon"), traffic);
    await page.screenshot({ path: path.join(root, `extensions-${theme}.png`), animations: "disabled" });
    const sources = {};
    for (const id of ["codex", ...channels]) {
      await page.locator("#extensions-all").click();
      const dirIcon = page.locator("#directory-extension-" + id + " .xicon");
      await wait(() => dirIcon.locator("img").evaluate((img) => img.complete && img.naturalWidth > 0));
      assert(await dirIcon.isVisible());
      const dirSource = await dirIcon.locator("img").getAttribute("src");
      sources[id] = dirSource;
      await page.locator("#directory-extension-" + id).click();
      const detail = page.locator(`.extension-detail[data-extension="${id}"] .extension-emblem`);
      await wait(() => detail.locator("img").evaluate((img) => img.complete && img.naturalWidth > 0));
      const source = await detail.locator("img").getAttribute("src");
      assert(source.startsWith("/assets/"));
      const asset = id === "wecom-local" ? "wecom" : id;
      const expectedIcon = path.resolve(__dirname, "../../../ui/src/extensions", asset, "assets", asset + ".png");
      assert.equal(await detail.locator(".bot-badge").isVisible(), id === "wecom");
      const imageResponse = await page.request.get(new URL(source, page.url()).href);
      assert(imageResponse.ok());
      assert.deepEqual(await imageResponse.body(), fs.readFileSync(expectedIcon));
      assert.equal(dirSource, source);
      assert(await detail.isVisible());
      await page.screenshot({ path: path.join(root, `${id}-${theme}.png`) });
      checks.push(`${id} ${theme}: official bundled image loads in directory and detail`);
      if (id === "wecom") {
        if (!(await rpc("State")).extensions.find((x) => x.id === id).installed) await rpc("InstallExtension", id);
        await page.locator("#wecom-settings").waitFor();
        await page.locator("#nav-settings").click();
        await page.locator("#preference-theme-" + theme).waitFor();
        await page.locator("#settings-proxy").click();
        await page.locator("#listener-address").waitFor();
        await page.locator("#nav-extensions").click();
        await page.locator("#extension-wecom").click();
        await page.locator("#wecom-settings").waitFor();
        assert.equal(await page.locator("#listener-address").count(), 0);
        await page.screenshot({ path: path.join(root, `wecom-settings-${theme}.png`) });
        assert.equal(await page.locator("#wecom-config").count(), 1);
        checks.push(`settings ${theme}: general/proxy preserved; extension config stays in details`);
      }
    }
    await page.locator("#extension-traffic").click();
    assert.deepEqual(await glyph('.extension-detail[data-extension="traffic"] .extension-emblem'), traffic);
    assert.deepEqual(await glyph(".xd-module-tag"), traffic);
    checks.push(`${theme}: extension and traffic icons match the navigation across sidebar, directory and detail`);
    assert.equal(await page.locator('.extension-detail[data-extension="traffic"] .extension-emblem img').count(), 0);
    await page.locator("#extensions-all").click();
    await page.locator("#extension-cat-channel").click();
    await page.locator(".ext-dir-grid").first().screenshot({ path: path.join(root, `directory-${theme}.png`) });
    await page.locator("#extension-cat-all").click();
    await page.locator("#nav-messages").click();
    for (const view of ["rooms", "filter"]) {
      if (view === "filter") await page.locator("#room-channel-filter").click();
      for (const id of channels) {
        const parent = view === "filter" ? "data-channel" : "data-room-id";
        const icon = page.locator(`[${parent}="${id}"] .channel-icon`);
        assert.equal(await icon.locator("img").getAttribute("src"), sources[id]);
        assert.equal(await icon.locator(".bot-badge").isVisible(), id === "wecom");
        const box = await icon.locator("img").boundingBox();
        assert.equal(box.width, view === "filter" ? 16 : 14);
        assert.equal(box.height, box.width);
      }
      await page.screenshot({ path: path.join(root, `${view}-${theme}.png`), clip: { x: 0, y: 0, width: 290, height: 390 } });
    }
    checks.push(`${theme}: fixture Rooms and filters match extension icons at 14 and 16px`);
    await page.keyboard.press("Escape");
    await page.locator("#nav-extensions").click();
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(await page.evaluate(() => window.trafficView.metrics.errors), []);
  assert.deepEqual(external, []);
  assert.equal(fs.existsSync(path.join(home, "state/channel-host")), false);
  checks.push("icons load locally without remote requests or channel activation");
  return { passed: true, checks };
}

module.exports = {
  fn: extensionIcons,
  opts: {
    config: "",
    viewport: { width: 1180, height: 1000 },
    fixture: { trusted: false, proxy: { http: { enabled: false }, https: { enabled: false } } },
  },
};
