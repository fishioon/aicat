const fs = require("node:fs");
const path = require("node:path");
const net = require("node:net");
const crypto = require("node:crypto");
const assert = require("node:assert/strict");
const { spawn, execFileSync } = require("node:child_process");
const { chromium } = require(process.env.AICAT_PLAYWRIGHT || "playwright");

const { createRegistry } = require("./fixtures/channel-registry.cjs");
const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
const root = path.resolve(
  process.argv[3] || "build/ui-v2-messages-" + Date.now(),
);
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const sha256 = (file) =>
  crypto.createHash("sha256").update(fs.readFileSync(file)).digest("hex");

async function main() {
  const home = path.join(root, "home");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  const previewFile = path.join(root, "preview-url");
  const osState = path.join(root, "os-state.json");
  const listener = net.createServer();
  await new Promise((resolve) => listener.listen(0, "127.0.0.1", resolve));
  const port = listener.address().port;
  await new Promise((resolve) => listener.close(resolve));
  fs.writeFileSync(
    path.join(home, "aicat.yaml"),
    `gateway:\n  addr: 127.0.0.1:${port}\nextensions:\n  traffic:\n    enabled: true\nui:\n  language: zh-Hans\n  theme: light\n`,
  );
  fs.writeFileSync(osState, JSON.stringify({ services: [], trusted: false }));
  const report = {
    passed: false,
    command: process.argv,
    coverage:
      "Headless Chromium with real Desktop service and hidden native app; no native window acceptance",
    hashes: Object.fromEntries(
      [
        binary,
        "ui/src/App.vue",
        "ui/src/app.css",
        "e2e/ui-v2-messages.cjs",
      ].map((file) => [file, sha256(file)]),
    ),
    checks: [],
    errors: [],
  };
  const log = fs.openSync(path.join(root, "app.log"), "w");
  const proc = spawn(binary, ["--home", home], {
    env: {
      ...process.env,
      AICAT_E2E_BACKGROUND: "1",
      AICAT_E2E_PREVIEW: previewFile,
      AICAT_E2E_OS_STATE: osState,
    },
    stdio: ["ignore", log, log],
  });
  fs.closeSync(log);
  let browser;
  const registries = [];
  try {
    const deadline = Date.now() + 30000;
    while (!fs.existsSync(previewFile)) {
      if (proc.exitCode !== null || Date.now() > deadline)
        throw Error("Preview unavailable");
      await pause(100);
    }
    browser = await chromium.launch({
      headless: true,
      executablePath:
        process.env.AICAT_CHROMIUM ||
        "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    });
    const page = await browser.newPage({
      viewport: { width: 1180, height: 820 },
    });
    page.on("pageerror", (error) => report.errors.push(error.message));
    await page.goto(fs.readFileSync(previewFile, "utf8"));
    const preview = new URL(fs.readFileSync(previewFile, "utf8"));
    async function rpc(method, ...args) {
      const response = await fetch(new URL("/rpc", preview), {
        method: "POST", headers: { "Content-Type": "application/json", "X-Aicat-Preview": preview.searchParams.get("token") },
        body: JSON.stringify({ method: "Desktop." + method, args }),
      });
      const value = await response.json();
      assert(response.ok, JSON.stringify(value));
      return value;
    }
    async function waitFor(fn) {
      for (const end = Date.now() + 30000; Date.now() < end;) {
        if (await fn()) return;
        await pause(100);
      }
      throw Error("Condition timed out: " + fn);
    }
    await waitFor(async () => (await rpc("State")).gateway.state === "ready");
    for (const id of ["alpha", "beta"]) {
      const registry = await createRegistry(path.join(root, id), {
        name: "@fixture/" + id, version: "1.0.0", type: "module",
        aicat: { api: 3, id, entry: "index.mjs", fields: [], capabilities: {} },
      }, "export function createChannel(api){return {open(){},close(){},async observe(event){if(event.query.messages)await api.publish(event.query.messages);return {}}}}");
      registries.push(registry);
      await rpc("InstallChannelPackage", { id, name: id === "alpha" ? "验收渠道甲" : "验收渠道乙", package: "@fixture/" + id, version: "1.0.0", format: "aicat", registry: registry.url, publisher: "fixture" });
      await rpc("ConfigureMessageChannel", id, { accountId: "", secret: "", values: {} });
      await rpc("SetExtensionEnabled", id, true);
      await waitFor(async () => (await rpc("State")).messageChannels[id].phase === "connected");
    }
    const now = Date.now();
    const body = "检查网关日志：上游响应正常。\n第二行保留换行，长消息可完整选择与复制。";
    const message = (roomid, msgid, offset, extra = {}) => ({ roomid, msgid, from: "member-one", msgtype: "text", msgtime: now + offset, text: { content: body }, ...extra });
    await rpc("ReadExtensionData", "alpha", { messages: [message("older-room", "older-message", -4000)] });
    await pause(30);
    await rpc("ReadExtensionData", "beta", { messages: [message("beta-room", "beta-message", -3000)] });
    await pause(30);
    await rpc("ReadExtensionData", "alpha", { messages: [
      message("project-room", "self-message", -2000, { self: true, from: "self-account" }),
      message("project-room", "image-message", -1000, { msgtype: "image", text: undefined, media_status: "downloaded" }),
      message("project-room", "detailed-message", 0, { sender_remark: "运维同事", sender_identity: { authority: "fixture", subject: "verified-user" }, mention_ids: ["self-account"], reply_to: "self-message" }),
    ] });
    const rooms = await rpc("ListRooms");
    const current = rooms.find(r => r.conversation === "project-room");
    const old = rooms.find(r => r.conversation === "older-room");
    await rpc("UpdateRoomSettings", current.id, { ...current.settings, automatic: true, trigger: { ...current.settings.trigger, proactive: { enabled: true } } });
    await rpc("UpdateRoomSettings", old.id, { ...old.settings, automatic: false });
    await page.locator("#nav-messages").click();
    await page.locator(`[data-room-id="${current.id}"]`).click();
    await page.locator(".msg-row").first().waitFor();
    async function checkIndent(row, expected) {
      const metrics = await row.evaluate((el) => {
        const bounds = el.getBoundingClientRect();
        const style = getComputedStyle(el);
        return [el.querySelector(".label").getBoundingClientRect().left - bounds.left, bounds.height, style.fontSize, style.borderRadius];
      });
      assert.deepEqual(metrics, [expected, 30, "14px", "10px"]);
    }
    async function checkSidebarIcon(row) {
      const icon = await row.locator(".side-item-icon :is(svg, img)").boundingBox();
      const bounds = await row.boundingBox();
      const label = await row.locator(".label").boundingBox();
      const delta = icon.y + icon.height / 2 - (label.y + label.height / 2);
      const text = await row.locator(".label").innerText();
      (report.sidebarAlignment ??= []).push({ text, iconCenterDelta: delta });
      assert.deepEqual([icon.x - bounds.x, icon.width, icon.height], [8, 16, 16]);
      assert(Math.abs(delta) <= 0.5, `${text}: icon center is ${delta}px from label center`);
      for (const trailing of await row.locator(":is(.count, .sd, .side-dot)").all()) {
        const box = await trailing.boundingBox();
        const offset = box.y + box.height / 2 - (label.y + label.height / 2);
        assert(Math.abs(offset) <= 0.5, `${text}: trailing detail is ${offset}px from label center`);
      }
      assert.equal(await page.locator(".side:visible .side-head-title").evaluate(el => getComputedStyle(el).fontSize), "18px");
      const mainTitle = page.locator(".main:visible .mh-title");
      if (await mainTitle.count()) assert.equal(await mainTitle.first().evaluate(el => getComputedStyle(el).fontSize), "14px");
    }
    const groups = page.locator(".room-sidebar .side-group");
    const groupToggle = groups.first().locator(".side-group-btn");
    await checkIndent(groupToggle, 8);
    await page.mouse.move(0, 0);
    const arrow = groupToggle.locator(".icon");
    assert.equal(await arrow.evaluate(el => getComputedStyle(el).opacity), "1");
    assert.equal(await groupToggle.evaluate(el => {
      const label = el.querySelector(".label").getBoundingClientRect();
      return el.querySelector(".icon").getBoundingClientRect().left - label.right;
    }), 4);
    await checkIndent(groups.first().locator(".room-item").first(), 32);
    await checkSidebarIcon(groups.first().locator(".room-item").first());
    assert.deepEqual(await groups.evaluateAll(nodes => nodes.map(n => n.dataset.channel)), ["alpha", "beta"]);
    assert.deepEqual(await groups.first().locator(".room-item").evaluateAll(nodes => nodes.map(n => n.dataset.roomId)), [current.id, old.id]);
    assert.equal(await page.locator(`[data-room-id="${current.id}"] .side-dot.proactive`).count(), 1);
    assert.equal(await page.locator(`[data-room-id="${old.id}"] .side-dot:not(.proactive)`).count(), 1);
    await groups.first().locator(".side-group-btn").click();
    assert.equal(await groups.first().locator(".room-item").count(), 0);
    const roomSearch = page.locator("#room-search");
    const roomSearchToggle = page.locator("#room-search-toggle");
    assert.equal(await roomSearch.isVisible(), false);
    await roomSearchToggle.press("Enter");
    assert.equal(await roomSearchToggle.getAttribute("aria-expanded"), "true");
    assert.equal(await roomSearch.evaluate(el => el === document.activeElement), true);
    await roomSearch.fill("project");
    await page.screenshot({ path: path.join(root, "room-search-open.png") });
    assert.equal(await groups.count(), 1);
    assert.equal(await page.locator(".room-item").count(), 1);
    await page.locator("#room-search").fill("");
    assert.equal(await groups.first().locator(".room-item").count(), 0);
    await groups.first().locator(".side-group-btn").click();
    await page.locator("#room-search").fill("验收渠道乙");
    assert.equal(await groups.count(), 1);
    assert.equal(await page.locator(".room-item").count(), 1);
    await page.locator("#room-search").fill("no-such-room");
    assert.equal(await groups.count(), 0);
    await roomSearch.press("Escape");
    assert.equal(await roomSearch.isVisible(), false);
    assert.equal(await roomSearch.inputValue(), "");
    assert.equal(await roomSearchToggle.evaluate(el => el === document.activeElement), true);
    report.checks.push("Channel and Room ordering, counts, collapse/search restoration and mode dots");
    const detailRow = page.locator(".msg-item").filter({ hasText: "detailed-m" });
    await detailRow.locator(".msg-row").click();
    assert.equal(await detailRow.locator(".msg-body").innerText(), body);
    assert.deepEqual(await detailRow.locator("dt").allTextContents(), ["时间", "发送者", "from", "备注", "已验证身份", "类型", "消息 ID", "提及", "回复对象", "操作"]);
    const copyButtons = await detailRow.locator(".kv-line button").all();
    for (const [index, expected] of ["member-one", "detailed-message", "self-message", body].entries()) {
      await copyButtons[index].click();
      await waitFor(() => execFileSync("pbpaste", { encoding: "utf8" }) === expected);
    }
    const imageRow = page.locator(".msg-item").filter({ hasText: "image-mess" });
    await imageRow.locator(".msg-row").click();
    assert.deepEqual(await imageRow.locator("dt").allTextContents(), ["时间", "发送者", "from", "类型", "消息 ID", "操作"]);
    assert((await imageRow.locator(".kv-lines").innerText()).includes("image (downloaded)"));
    assert.equal(await page.locator(".room-stream-card").count(), 0);
    report.checks.push("Expanded text, fixed and optional fields, media status and copy actions");
    for (const theme of ["light", "dark"]) {
      await rpc("SetPreferences", { language: "zh-Hans", theme });
      await page.waitForFunction(theme => document.documentElement.dataset.theme === theme, theme);
      for (const width of [1180, 860]) {
        await page.setViewportSize({ width, height: 820 });
        for (const open of [false, true]) {
          if ((await detailRow.locator(".msg-row").getAttribute("aria-expanded") === "true") !== open) await detailRow.locator(".msg-row").click();
          const overflow = await page.locator(".msg-group-card").evaluate(el => el.scrollWidth > el.clientWidth);
          assert.equal(overflow, false);
          if (open) for (const dt of await detailRow.locator("dt").all()) assert.equal((await dt.boundingBox()).width, 68);
          await page.screenshot({ path: path.join(root, `messages-${theme}-${width}-${open ? "open" : "closed"}.png`) });
        }
        await page.locator("#sidebar-toggle").click();
        assert(!(await page.locator(".room-sidebar").isVisible()));
        await page.screenshot({ path: path.join(root, `messages-${theme}-${width}-sidebar-hidden.png`) });
        await page.locator("#sidebar-toggle").click();
      }
    }
    await rpc("SetPreferences", { language: "en", theme: "light" });
    await page.waitForFunction(() => document.documentElement.lang === "en");
    assert.equal(await page.locator("#room-search").getAttribute("placeholder"), "Search Rooms or channels");
    assert((await detailRow.locator(".kv-lines").innerText()).includes("Verified identity"));
    await page.screenshot({ path: path.join(root, "messages-en.png") });
    await page.locator("#nav-overview").click();
    const providersHeading = page.locator("#module-sidebar .side-group-btn");
    assert.equal(await providersHeading.locator(".count").innerText(), "0");
    assert.equal(await providersHeading.getAttribute("aria-expanded"), null);
    assert.equal(await providersHeading.locator(".icon").isVisible(), false);
    await providersHeading.click();
    await page.locator("#home-connect").click();
    await page.locator("#connect").waitFor();
    const providerAdd = page.locator("#module-sidebar .side-head").getByRole("button", { name: "Add provider", exact: true });
    assert.equal(await page.locator("#module-sidebar footer button").count(), 1);
    await providerAdd.click();
    await page.locator("#provider-name").waitFor();
    const upstream = require("node:http").createServer((req, res) => {
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ data: [{ id: "model-a" }, { id: "model-b" }] }));
    });
    await new Promise(resolve => upstream.listen(0, "127.0.0.1", resolve));
    registries.push({ close: () => new Promise(resolve => upstream.close(resolve)) });
    await page.locator("#provider-name").fill("UI fixture");
    await page.locator("#provider-url").fill(`http://127.0.0.1:${upstream.address().port}/v1`);
    await page.locator("#provider-save").click();
    await page.locator("#provider-models input[type=checkbox]").first().waitFor();
    assert.equal(await providersHeading.getAttribute("aria-expanded"), "true");
    assert.equal(await providersHeading.locator(".icon").isVisible(), true);
    await page.locator("#provider-models input[type=checkbox]").first().uncheck();
    await page.locator("#provider-models-all").click();
    await waitFor(async () => (await page.locator("#module-sidebar [data-provider-id] .count").innerText()) === "2/2");
    assert.equal(await page.locator("#module-sidebar .side-dot.healthy").count(), 1);
    await page.locator("#home-overview").click();
    assert.equal(await page.locator("#connected-providers").count(), 0);
    await page.locator("#module-sidebar [data-provider-id]").click();
    assert.equal(await page.locator("#provider-name").inputValue(), "UI fixture");
    await providerAdd.click();
    assert.equal(await page.locator("#provider-name").inputValue(), "");
    await page.locator("#history-back").click();
    assert.equal(await page.locator("#provider-name").inputValue(), "UI fixture");
    await page.locator(".home-address").click();
    await waitFor(() => execFileSync("pbpaste", { encoding: "utf8" }) === "127.0.0.1:" + port);
    await page.screenshot({ path: path.join(root, "home-provider-en.png") });
    report.checks.push("Provider add/sync, enabled counts, healthy status, direct selection, empty new form, history and address clipboard contents");
    await page.locator("#home-overview").click();
    await page.locator("#overview").waitFor();
    await checkIndent(page.locator("#home-overview"), 32);
    await checkIndent(page.locator("#module-sidebar .side-group-btn"), 8);
    await checkIndent(page.locator("#module-sidebar [data-provider-id]"), 32);
    await checkSidebarIcon(page.locator("#module-sidebar [data-provider-id]"));
    await page.locator("#nav-extensions").click();
    await checkIndent(page.locator(".xitem:visible").first(), 32);
    await checkSidebarIcon(page.locator("#extension-codex"));
    await checkSidebarIcon(page.locator(".xitem:visible").filter({ has: page.locator(".xicon:not(.branded)") }).first());
    await page.locator("#module-sidebar").screenshot({ path: path.join(root, "extension-sidebar.png") });
    await checkIndent(page.locator("#extensions-recommended"), 8);
    const extensionSearch = page.locator("#extension-search");
    const extensionSearchToggle = page.locator("#extension-search-toggle");
    assert.equal(await extensionSearch.isVisible(), false);
    await extensionSearchToggle.click();
    assert.equal(await extensionSearch.evaluate(el => el === document.activeElement), true);
    await extensionSearch.fill("codex");
    await page.screenshot({ path: path.join(root, "extension-search-open.png") });
    assert.equal(await page.locator(".xitem:visible").count(), 1);
    await extensionSearchToggle.click();
    assert.equal(await extensionSearch.isVisible(), false);
    assert.equal(await extensionSearch.inputValue(), "");
    assert((await page.locator(".xitem:visible").count()) > 1);
    assert.equal(await extensionSearchToggle.getAttribute("aria-label"), "Search extensions");
    await page.locator("#nav-settings").click();
    await checkIndent(page.locator("#settings-general"), 32);
    await checkSidebarIcon(page.locator("#settings-general"));
    await page.locator("#nav-traffic").click();
    await page.locator("#recording").click();
    await new Promise((resolve, reject) => {
      require("node:http").get({
        hostname: "127.0.0.1", port,
        path: `http://127.0.0.1:${upstream.address().port}/indent/child`,
      }, res => { res.resume(); res.on("end", resolve); }).on("error", reject);
    });
    const domains = page.locator('[data-group="domains"]');
    await checkIndent(domains.locator(".side-group-btn"), 8);
    const domain = domains.locator(`[data-host="127.0.0.1:${upstream.address().port}"]`);
    await checkIndent(domain, 32);
    await checkSidebarIcon(domain);
    const appRow = page.locator('[data-group="apps"] .side-item').first();
    await checkSidebarIcon(appRow);
    await checkSidebarIcon(page.locator("#all-domains"));
    await domain.click();
    assert.equal(await domain.getAttribute("aria-current"), "true");
    assert.equal(await domains.locator(".side-group-list .side-group-list").count(), 0);
    await page.screenshot({ path: path.join(root, "traffic-flat.png") });
    await page.locator("#traffic-sidebar").screenshot({ path: path.join(root, "traffic-sidebar-light.png") });
    await page.locator("#nav-settings").click();
    await page.locator("#preference-theme-dark").click();
    await page.waitForFunction(() => document.documentElement.dataset.theme === "dark");
    await page.setViewportSize({ width: 900, height: 820 });
    await page.locator("#nav-traffic").click();
    await appRow.click();
    await checkSidebarIcon(appRow);
    await checkSidebarIcon(page.locator("#all-domains"));
    await page.locator("#traffic-sidebar").screenshot({ path: path.join(root, "traffic-sidebar-dark.png") });
    report.checks.push("Title search opens, focuses and resets on Escape or close. Room, provider, domain and application icons use the shared slot.");
    report.checks.push("All five sidebars share 30px rows, 14px labels and 10px corners. Group labels start at 8px and item labels at 32px.");
    report.checks.push("Light/dark, 1180/860, expanded/collapsed and English screenshots; home sidebar navigation");
    assert.deepEqual(report.errors, []);
    report.passed = true;
  } catch (error) {
    report.error = error.stack;
  } finally {
    await browser?.close();
    for (const registry of registries) await registry.close();
    if (proc.exitCode === null) {
      const exited = new Promise((resolve) => proc.once("exit", resolve));
      proc.kill("SIGTERM");
      await Promise.race([exited, pause(5000)]);
      if (proc.exitCode === null) proc.kill("SIGKILL");
    }
    fs.writeFileSync(
      path.join(root, "report.json"),
      JSON.stringify(report, null, 2) + "\n",
    );
    console.log(JSON.stringify({ root, ...report }, null, 2));
    process.exitCode = report.passed ? 0 : 1;
  }
}
main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
