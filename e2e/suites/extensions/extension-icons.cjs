const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

// A square <img> can still paint a smaller tile when the source has transparent margins.
async function checkIconSize(locator, size, label) {
  const actual = await locator.evaluate(async (el) => {
    const img = el.querySelector("img");
    if (img) await img.decode();
    const box = el.getBoundingClientRect();
    if (!img) return [box.width, box.height];
    const canvas = document.createElement("canvas");
    canvas.width = img.naturalWidth;
    canvas.height = img.naturalHeight;
    const ctx = canvas.getContext("2d");
    ctx.drawImage(img, 0, 0);
    const image = img.getBoundingClientRect();
    const margins = (vertical) => {
      const { width, height } = canvas;
      const line = vertical
        ? ctx.getImageData(Math.floor(width / 2), 0, 1, height)
        : ctx.getImageData(0, Math.floor(height / 2), width, 1);
      const alpha = line.data.filter((_, i) => i % 4 === 3);
      const start = alpha.findIndex(a => a >= 128);
      const end = alpha.findLastIndex(a => a >= 128) + 1;
      const offset = vertical ? image.top - box.top : image.left - box.left;
      const scale = (vertical ? image.height : image.width) / alpha.length;
      return [offset + start * scale, offset + end * scale];
    };
    return [box.width, box.height, ...margins(false), ...margins(true)];
  });
  const expected = [size, size, 0, size, 0, size];
  assert(actual.every((v, i) => Math.abs(v - expected[i]) < 0.5),
    `${label} expected ${size}px, measured ${actual.join(", ")}`);
}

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
  let showInstalled = false;
  await page.route("**/rpc", async (route) => {
    const { method } = route.request().postDataJSON();
    if (method === "Desktop.State" && showInstalled) {
      const response = await route.fetch();
      const json = await response.json();
      for (const x of json.extensions) {
        if (["codex", "dsh", ...channels].includes(x.id)) x.installed = true;
      }
      return route.fulfill({ json });
    }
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
    await checkIconSize(page.locator("#directory-extension-traffic .xicon"), 40, "traffic directory");
    await page.screenshot({ path: path.join(root, `extensions-${theme}.png`), animations: "disabled" });
    const sources = {};
    for (const id of ["codex", "dsh", ...channels]) {
      await page.locator("#extensions-all").click();
      const dirIcon = page.locator(`[id="directory-extension-${id}"]` + " .xicon");
      await wait(() => dirIcon.locator("img").evaluate((img) => img.complete && img.naturalWidth > 0));
      assert(await dirIcon.isVisible());
      await checkIconSize(dirIcon, 40, id + " directory");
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
      await checkIconSize(detail, 48, id + " detail");
      await page.screenshot({ path: path.join(root, `${id}-${theme}.png`) });
      checks.push(`${id} ${theme}: official bundled image loads in directory and detail`);
    }
    await page.locator("#extension-traffic").click();
    await checkIconSize(page.locator(".extension-emblem"), 48, "traffic detail");
    assert.deepEqual(await glyph('.extension-detail[data-extension="traffic"] .extension-emblem'), traffic);
    assert.deepEqual(await glyph(".xd-actions #extension-work-area"), traffic);
    checks.push(`${theme}: extension and traffic icons match the navigation across sidebar, directory and detail`);
    assert.equal(await page.locator('.extension-detail[data-extension="traffic"] .extension-emblem img').count(), 0);
    await page.locator("#extensions-all").click();
    await page.locator("#extension-cat-channel").click();
    await page.locator(".ext-dir-grid").first().screenshot({ path: path.join(root, `directory-${theme}.png`) });
    await page.locator("#extension-cat-all").click();
    showInstalled = true;
    await page.evaluate(() => window.desktop.refresh());
    for (const id of ["traffic", ...Object.keys(sources)]) {
      const icon = page.locator(`#extension-${id} .xicon`);
      if (sources[id]) assert.equal(await icon.locator("img").getAttribute("src"), sources[id]);
      await checkIconSize(icon, 16, id + " sidebar");
    }
    await page.locator("#module-sidebar").screenshot({ path: path.join(root, `installed-${theme}.png`) });
    checks.push(`${theme}: visible tiles align at 16px in sidebar, 40px in directory and 48px in detail`);
    showInstalled = false;
    await page.evaluate(() => window.desktop.refresh());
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
