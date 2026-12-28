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
  const codexSources = {};
  const rooms = channels.map((channel, i) => ({
    channel, username:"", id: channel, conversation: channel, settings: {},
    room: { type: "direct", name: channel, members: [] },
    displayName: ["Mika", "产品讨论"][i],
    lastMessage: ["Thanks for the update!", "设计稿已更新。"][i],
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
    for (const id of ["codex", "dsh", ...channels]) {
      await page.locator("#extensions-all").click();
      const dirIcon = page.locator(`[id="directory-extension-${id}"]` + " .xicon");
      await wait(() => dirIcon.locator("img").evaluate((img) => img.complete && img.naturalWidth > 0));
      assert(await dirIcon.isVisible());
      const dirSource = await dirIcon.locator("img").getAttribute("src");
      sources[id] = dirSource;
      await page.locator(`[id="directory-extension-${id}"]`).click();
      const detail = page.locator(`.extension-detail[data-extension="${id}"] .extension-emblem`);
      await wait(() => detail.locator("img").evaluate((img) => img.complete && img.naturalWidth > 0));
      const source = await detail.locator("img").getAttribute("src");
      const asset = id === "wecom-local" ? "wecom" : id;
      const folder = path.resolve(__dirname, "../../../ui/src/extensions", asset, "assets");
      const file = id === "codex"
        ? (theme === "dark" ? "icon-codex-dark-color.png" : "icon-codex-light.png")
        : asset + ".png";
      assert(source.startsWith("/assets/"));
      const imageResponse = await page.request.get(new URL(source, page.url()).href);
      assert(imageResponse.ok());
      assert.deepEqual(await imageResponse.body(), fs.readFileSync(path.join(folder, file)));
      if (id === "codex") codexSources[theme] = source;
      if (id === "codex" || id === "dsh") {
        assert(await detail.evaluate((el) => {
          const img = getComputedStyle(el.querySelector("img"));
          return img.padding === "0px" && img.borderRadius === "0px" &&
            getComputedStyle(el, "::after").content === "none";
        }), id + " preserves the app icon's own margins and corners");
      }
      assert.equal(dirSource, source);
      assert(await detail.isVisible());
      await page.screenshot({ path: path.join(root, `${id}-${theme}.png`) });
      checks.push(`${id} ${theme}: official bundled image loads in directory and detail`);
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
  await rpc("SetPreferences", { language: "zh-Hans", theme: "system" });
  await page.locator("#extensions-all").click();
  for (const colorScheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme });
    await wait(async () => (await page.locator("#directory-extension-codex img").getAttribute("src")) === codexSources[colorScheme]);
  }
  checks.push("Codex switches official artwork with the system appearance while the directory stays open");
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
