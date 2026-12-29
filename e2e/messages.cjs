
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { freePort, launchBrowser, sleep: pause } = require("./lib/harness.cjs");
const { createMCPClient } = require("./lib/mocks.cjs");
const { sendFixture } = require("./fixtures/channel-control.cjs");
const { roomRecord } = require("./fixtures/room.cjs");
const { createRegistry } = require("./fixtures/channel-registry.cjs");
const { roomScenario } = require("./fixtures/room.cjs");

const { root, home, channel, report, check, start, stop, rpc, wait, list, room, configure, emit } = roomScenario("messages", {
  channel: "fixture.messages", sender: "业务成员", timeout: 30000,
  coverage: "Headless Chromium, hidden desktop, installed NPM channels, Room storage/settings/schedules/filters.",
});
report.pageErrors = [];
let browser, page, preview;
const registries = [];
const channelKeys = new Map();

const screenshot = (name) => page.screenshot({ path: path.join(root, name + ".png"), fullPage: true });
async function checkDrawerBounds() {
  const body = await page.locator(".room-workspace-body").boundingBox();
  const drawer = await page.locator("#room-settings").boundingBox();
  const width = Math.min(356, body.width);
  assert.deepEqual(drawer, { x: body.x + body.width - width, y: body.y, width, height: body.height });
}
async function openRoom(id) {
  await page.locator(`[data-room-id="${id}"]`).click();
  await page.locator("#room-drawer-toggle[aria-expanded=false]").click();
  await wait(async () => (await page.locator(`[data-room-id="${id}"]`).getAttribute("aria-current")) === "true" && await page.locator("#room-settings").isVisible());
}

async function installChannel(id, name) {
  const pkg = "@fixture/" + id.split(".").at(-1);
  const reg = await createRegistry(path.join(root, id), {
    name: pkg, version: "1.0.0", type: "module",
    aicat: {
      api: 4, id, channel_id: id, entry: "index.mjs",
      fields: [{ key: "accountId", type: "string", required: true, label: "账号" }],
       room: { trigger: { chat: { enabled: true }, regex: { enabled: true, pattern: ".*" } } },
    },
  }, `import {fixtureChannel} from './channel-control.cjs';fixtureChannel()`, { control: true, archiveName: "channel.tgz" });
  registries.push(reg);
  await rpc("InstallChannelPackage", { id, name, package: pkg, version: "1.0.0", format: "aicat", registry: reg.url, publisher: "fixture" });
  const {id:key}=await rpc("ConfigureMessageChannel", id, { accountId: "", secret: "", values: { accountId: "fixture-account" } });
  channelKeys.set(id, key);
  await rpc("SetExtensionEnabled", key, true);
  await wait(async () => (await rpc("State")).messageChannels[key].phase === "connected");
}

async function checkAccountDefaults(orders) {
  const key = channelKeys.get(channel);
  const defaults = async () => (await rpc("State")).messageChannels[key].triggerDefaults;
  await page.locator("#nav-extensions").click();
  await page.locator(`[id="extension-${channel}"]`).click();
  const panel = page.locator("#account-triggers");
  const agent = panel.locator("#account-group-agent");
  const model = panel.locator("#account-group-model");
  await agent.selectOption("codex");
  await wait(async () => (await defaults()).group.agentOverride);
  await model.selectOption("fixture/room-b");
  await wait(async () => (await defaults()).group.model === "fixture/room-b");
  assert.equal((await defaults()).direct.model, "fixture/room-a");
  assert.equal((await room("orders")).settings.model, "fixture/room-a");
  assert.equal(await panel.getByText("定时规则").count(), 0);
  const edit = async (name, field, value) => {
    await panel.getByRole("button", { name }).last().click();
    await panel.locator("#account-group-" + field).fill(value);
    await panel.locator("dialog .primary").click();
    await panel.locator("dialog").waitFor({state:"hidden"});
  };
  await edit(/默认指令/, "prompt", "ACCOUNT_GROUP_PROMPT");
  await edit(/会话上下文/, "context", '{"scope":"team"}');
  await wait(async () => (await room("orders")).settings.context.scope === "team");
  assert.equal((await room("orders")).settings.prompt, "ACCOUNT_GROUP_PROMPT");
  assert.notEqual((await room("notice")).settings.prompt, "ACCOUNT_GROUP_PROMPT");
  await agent.scrollIntoViewIfNeeded();
  await screenshot("account-defaults");
  await page.locator("#nav-messages").click();
  await openRoom(orders.id);
  await page.locator("#room-model:enabled").selectOption("");
  await wait(async () => (await room("orders")).settings.model === "fixture/room-b");
  assert.match(await page.locator("#room-agent option:checked").innerText(), /跟随账号/);
  assert.match(await page.locator("#room-model option:checked").innerText(), /room-b/);
  await page.locator("#room-model").selectOption("fixture/room-a");
  await wait(async () => (await room("orders")).modelOverride);
  await page.locator("#room-drawer-toggle").click();
  await rpc("UpdateAccountTriggers", key, "group", {agent:"", model:"", prompt:"", context:{}});
  await wait(async () => !(await room("orders")).settings.prompt);
  check("账号和 Room 共用 Agent、模型、Prompt 与上下文，恢复默认模型后跟随同类会话，定时任务只在 Room 显示");
}

async function checkModelHints(orders) {
  const badge = page.locator("#nav-messages .model-warning-badge");
  const banner = page.locator("#room-model-warning");
  await page.locator(`[data-room-id="${orders.id}"]`).click();
  await badge.waitFor();
  assert.match(await page.locator("#nav-messages").getAttribute("title"), /2 个会话/);
  const codex = async () => (await rpc("State")).extensions.find(x=>x.id==="codex");
  await banner.getByText("没有可用的对话模型，Agent 无法自动处理新消息。").waitFor();
  await screenshot("model-missing");
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-codex").click();
  await page.locator("#agent-login").waitFor();
  await screenshot("codex-first-run");
  assert.equal((await codex()).ready,false);
  await page.locator("#agent-login").click();
  await wait(async()=> (await codex()).ready);
  const field = page.locator("#agent-default-model");
  assert.equal((await room("orders")).settings.model,"@chatgpt/account-a");
  await page.locator("#agent-refresh").click();
  await page.locator("#agent-refresh:enabled").waitFor();
  await badge.waitFor({state:"hidden"});
  await stop();
  require("./fixtures/room-provider.cjs").seedRoomProvider(home);
  preview = await start();
  await wait(async () => (await codex()).ready && (await codex()).nativeAccount.available);
  assert.equal((await room("orders")).settings.model, "@chatgpt/account-a");
  await page.goto(preview);
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-codex").click();
  await field.locator('option[value="@chatgpt/account-a"]').waitFor({state:"attached"});
  assert.equal(await field.inputValue(),"@chatgpt/account-a");
  assert.equal(await field.locator("option:checked").innerText(),"Account Alpha · ChatGPT");
  check("Native account readiness and selection survive restart alongside API providers.");
  await page.locator("#agent-logout").click();
  await page.locator("#dialog footer button").last().click();
  await page.locator("#agent-login").waitFor();
  await badge.waitFor();
  assert.equal((await codex()).ready,false);
  assert.equal((await room("orders")).settings.model,"@chatgpt/account-a");
  await page.getByText("使用 account-a 需要登录 ChatGPT。").waitFor();
  assert.equal(await field.inputValue(), "");
  assert.equal(await field.locator("option:checked").innerText(), "请选择模型");
  assert.equal(await field.locator('option[value="@chatgpt/account-a"]').count(), 0);
  await screenshot("codex-signed-out");
  await rpc("SetProviderModels", "fixture", []);
  await page.getByRole("button", { name: "启用模型" }).and(field).waitFor();
  assert.equal((await codex()).defaultModel, "@chatgpt/account-a");
  await rpc("SetProviderModels", "fixture", ["room-a", "room-b"]);
  await field.locator('option[value="fixture/room-a"]').waitFor({state:"attached"});
  await field.selectOption("fixture/room-a");
  await badge.waitFor({ state: "hidden" });
  await field.locator('option[value="fixture/room-a"]').waitFor({state:"attached"});
  assert.equal(await field.locator("option:checked").innerText(),"room-a · Room fixture");
  assert.equal((await room("orders")).settings.model, "fixture/room-a");
  await screenshot("codex-auto");
  await rpc("SetProviderModels", "fixture", ["room-b"]);
  await badge.waitFor();
  await field.locator('option[value="fixture/room-a"]').waitFor({state:"detached"});
  assert.equal(await field.inputValue(), "");
  assert.equal((await room("orders")).settings.model,"fixture/room-a");
  await rpc("SetProviderModels", "fixture", ["room-a","room-b"]);
  await page.locator("#nav-messages").click();
  await openRoom(orders.id);
  await checkDrawerBounds();
  await page.locator("#room-model").selectOption("fixture/room-a");
  await wait(async()=> (await room("orders")).modelOverride);
  await page.locator("#room-drawer-toggle").click();
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-codex").click();
  assert.equal(await field.inputValue(), "fixture/room-a");
  check("First model initializes once. Sign-out and disabling models never change it.");
  await field.selectOption("fixture/room-b");
  await badge.waitFor({ state: "hidden" });
  await wait(async () => (await field.inputValue()) === "fixture/room-b");
  assert.equal((await room("orders")).settings.model, "fixture/room-a");
  assert.equal((await room("notice")).settings.model, "fixture/room-b");
  await screenshot("default-model");
  await rpc("SetProviderModels", "fixture", ["room-b"]);
  await badge.waitFor();
  await page.locator("#nav-messages").click();
  await banner.getByRole("button", { name: "重新选择模型" }).waitFor();
  await rpc("SetProviderModels", "fixture", []);
  await banner.getByRole("button", { name: "启用模型" }).click();
  await page.locator("#provider-models").waitFor();
  await assert.rejects(rpc("SetAgentDefaultModel", "codex", "fixture/room-a"));
  await rpc("SetProviderModels", "fixture", ["room-a", "room-b"]);
  await badge.waitFor({ state: "hidden" });
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-codex").click();
  await page.locator("#agent-default-model:enabled").waitFor();
  assert.equal(await field.inputValue(), "fixture/room-b");
  await field.selectOption("fixture/room-a");
  await wait(async()=> (await room("notice")).settings.model==="fixture/room-a");
  await badge.waitFor({state:"hidden"});
  await page.locator("#nav-messages").click();
  await banner.waitFor({state:"hidden"});
  await configure("notice", { automatic: false });
  await badge.waitFor({ state: "hidden" });
  await banner.waitFor({ state: "hidden" });
  check("model hints, drawer focus, inherited default, overrides, unavailable models and agent off");
}

async function checkChannelFilter() {
  const team = "fixture.team", bot = "fixture.alerts";
  await installChannel(team, "团队聊天");
  await installChannel(bot, "构建通知");
  const now = Date.now();
  await emit("build", "build-1", "构建完成", { msgtime: now - 60000 }, bot);
  await sendFixture(home, team, { presentation: { roomid: "team-orders", name: "订单协作群", kind: "group" } });
  await emit("team-orders", "team-1", "确认发货时间", { msgtime: now - 120000 }, team);
  await emit("notice", "notice-2", "发布公告", { msgtime: now });
  await page.locator("#nav-overview").click();
  await page.locator("#nav-messages").click();
  const rows = page.locator(".room-item"), previews = () => rows.locator(".room-summary").allTextContents();
  const toggle = page.locator("#room-channel-filter"), option = (id) => page.locator(`[role=menuitemcheckbox][data-channel="${id && channelKeys.get(id)}"]`);
  await wait(async () => (await rows.count()) === 5);
  assert.deepEqual((await previews()).slice(0, 3), ["发布公告", "构建完成", "确认发货时间"]);
  assert.equal(await rows.nth(3).locator("time").innerText(), "昨天");
  assert.match(await rows.last().locator("time").innerText(), /^\d{2}\/\d{2}$/);
  await rows.first().click();
  await toggle.click(); await option(team).click();
  assert.deepEqual(await previews(), ["确认发货时间"]);
  assert.equal(await rows.locator(".channel-icon").count(), 0);
  await option(channel).click();
  assert.equal(await toggle.innerText(), "已选 2 个渠道");
  assert.equal(await rows.count(), 4);
  assert.equal(await rows.locator(".channel-icon").count(), 4);
  assert.equal(await option(bot).getAttribute("aria-checked"), "false");
  await screenshot("room-channel-filter");
  await page.keyboard.press("Escape");
  assert.equal(await toggle.getAttribute("aria-expanded"), "false");
  await emit("team-orders", "team-2", "今天可以发货", {}, team);
  await wait(async () => (await previews())[0] === "今天可以发货");
  assert.equal((await previews())[1], "发布公告");
  assert.equal(await page.locator(".room-main h1").innerText(), "notice");
  await screenshot("room-latest");
  await page.locator("#room-search-toggle").click();
  const search = page.locator("#room-search");
  await search.fill("订单协作群"); assert.equal(await rows.count(), 2);
  await toggle.click(); await option(channel).click(); assert.equal(await rows.count(), 1);
  await option(team).click(); assert.equal(await toggle.innerText(), "全部渠道");
  await option(bot).click(); await page.keyboard.press("Escape"); assert.equal(await rows.count(), 0);
  await page.locator(".room-empty-list .link").click();
  assert.equal(await rows.count(), 2); assert.equal(await search.inputValue(), "订单协作群");
  await search.press("Escape");
  await toggle.click(); await option(team).click(); await option("").click(); assert.equal(await rows.count(), 5);
  await toggle.click(); await page.keyboard.press("ArrowDown"); await page.keyboard.press("Space");
  assert.equal(await page.locator("[role=menuitemcheckbox][aria-checked=true]").count(), 1);
  assert.notEqual(await toggle.innerText(), "全部渠道");
  await page.locator("#room-channel-clear").click(); assert.equal(await rows.count(), 5);
  await screenshot("room-all-channels");
  check("multi-channel merge, filtering, search and keyboard reset");
}

(async () => {
  try {
    const port = await freePort();
    const providers = require("./fixtures/room-provider.cjs").seedRoomProvider(home);
    const codex = require("./fixtures/codex-launcher.cjs").installCodex(root);
    fs.writeFileSync(path.join(home, "aicat.yaml"), JSON.stringify({
      providers,
      gateway: { addr: "127.0.0.1:" + port }, ui: { language: "zh-Hans", theme: "light" },
      roomDefaults: { automatic: true },
      systemProxy: { enabled: false }, extensions: { traffic: { enabled: false } },
    }));
    fs.writeFileSync(path.join(root, "os-state.json"), JSON.stringify({ services: [], trusted: true, recordProxyWrites: true }));
    fs.writeFileSync(path.join(home,"state/provider-models.json"),"{}");
    preview = await require("./fixtures/codex-launcher.cjs").startWithCodex(root, start, rpc, codex);
    browser = await launchBrowser();
    page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
    page.on("pageerror", (e) => report.pageErrors.push(e.message));
    await page.goto(preview);
    await page.waitForFunction(() => !!window.desktop?.state());
    await page.locator("#nav-messages").click();
    const inbox = page.locator("#messages-page .page-empty");
    const manageChannels = inbox.getByRole("button", { name: "管理渠道" });
    await manageChannels.waitFor();
    assert.match(await inbox.innerText(), /^尚未启用消息渠道\s+管理渠道$/);
    await screenshot("empty");
    assert.equal(await page.locator(".model-warning-badge").count(), 0);

    assert.equal(await page.locator("#room-add-channel").count(), 0);
    await page.locator("#sidebar-toggle").click();
    await manageChannels.waitFor();
    await page.locator("#sidebar-toggle").click();
    await manageChannels.click();
    await page.locator("#extension-search").waitFor();
    assert.equal(await page.locator("#extension-cat-channel").getAttribute("aria-selected"), "true");
    const channelIds = (await rpc("State")).extensions.filter((i) => i.categories.includes("消息渠道")).map((i) => i.id).sort();
    const visibleChannels = async () => (await page.locator(".ext-dir-row").evaluateAll((xs) => xs.map((x) => x.id.replace(/^directory-extension-/, "")))).sort();
    assert.deepEqual(await visibleChannels(), channelIds);
    await page.locator("#extension-search").fill("企业微信");
    assert.deepEqual(await visibleChannels(), ["wecom-local"]);
    await page.locator("#extension-search").fill("");
    await screenshot("add-channel");
    await page.locator("#history-back").click(); await page.locator("#messages-page").waitFor();
    await page.locator("#history-forward").click();
    assert.equal(await page.locator("#extension-cat-channel").getAttribute("aria-selected"), "true");
    await page.locator("#history-back").click(); await page.locator("#messages-page").waitFor();
    check("empty inbox channel management and history");

    await installChannel(channel, "验收渠道");
    const waiting = inbox.getByText("正在等待第一条消息", { exact: true });
    await waiting.waitFor();
    assert.equal(await inbox.innerText(), "正在等待第一条消息");
    await page.locator("#room-add-channel").waitFor();
    await screenshot("waiting");
    const key = channelKeys.get(channel);
    await rpc("SetExtensionEnabled", key, false);
    await manageChannels.waitFor();
    assert.match(await inbox.innerText(), /^尚未启用消息渠道\s+管理渠道$/);
    assert.equal(await page.locator("#room-add-channel").count(), 0);
    await rpc("SetExtensionEnabled", key, true);
    await wait(async () => (await rpc("State")).messageChannels[key].phase === "connected");
    await waiting.waitFor();
    check("empty inbox follows channel enablement without account or setup details");
    const orderPres = (name) => ({ roomid: "orders", name: "订单协作群", kind: "group", avatar: "", members: { "member-a": { name: "成员甲" }, "member-b": { name } } });
    await sendFixture(home, channel, { presentation: orderPres("成员乙") });
    await emit("orders", "order-1", "订单 1001 已创建", { room_type: "group", msgtime: Date.now() - 3 * 86400000 });
    await emit("notice", "notice-1", "系统公告", { room_type: "direct", msgtime: Date.now()-1200000 });
    await wait(async () => (await list()).length === 2);
    const orders = (await list()).find((r) => r.conversation === "orders");
    const notice = (await list()).find((r) => r.conversation === "notice");
    await wait(async () => (await page.locator(".room-item").count()) === 2);
    const item = page.locator(`[data-room-id="${orders.id}"]`);
    await wait(async () => (await item.innerText()).includes("订单协作群"));
    const footerTop = (selector) => page.locator(selector).evaluate((el) => el.getBoundingClientRect().top);
    assert.equal(await footerTop(".room-sidebar .side-foot"), await footerTop(".room-stream-footer"));
    assert.equal(await page.locator("#room-channel-filter, .room-item .channel-icon").count(), 0);
    assert((await item.getAttribute("title")).includes("验收渠道 · fixture-account"));
    await item.click();
    assert.equal(await page.locator("#breadcrumb #room-conversation-copy").count(), 0);
    await page.locator("#room-stream-search").fill("order-1");
    const message = page.locator(".msg-row").filter({hasText:"订单 1001"});
    await message.waitFor();
    assert.doesNotMatch(await message.innerText(), /order-1|· text/);
    await message.click();
    assert.match(await page.locator(".msg-detail").innerText(), /order-1/);
    await page.locator("#nav-extensions").click();
    await page.locator("#history-back").click();
    await page.locator(".msg-detail").waitFor();
    assert.equal(await page.locator("#room-stream-search").inputValue(),"order-1");
    await page.locator("#room-stream-search").press("Escape");
    check("Single source hides redundant controls, message IDs remain searchable in details");
    assert.equal(await item.locator(".room-summary").innerText(), "订单 1001 已创建");
    assert.equal(await item.locator("time").getAttribute("datetime"), orders.updatedAt);
    assert.equal(await item.locator(".side-dot").getAttribute("title"), "Agent 未启用");
    assert.equal((await room("orders")).settings.automatic, false);
    await rpc("UpdateAccountTriggers",channelKeys.get(channel),"group",{automatic:true});
    await wait(async () => (await item.locator(".side-dot").count()) === 0);
    assert.equal((await room("orders")).settings.automatic, true);
    assert.equal((await room("notice")).settings.automatic, false);
    await rpc("UpdateAccountTriggers",channelKeys.get(channel),"direct",{automatic:true});
    assert.equal((await room("notice")).settings.automatic, true);
    await checkModelHints(orders);
    await checkAccountDefaults(orders);
    await configure("orders", { name: "旧别名" });
    assert.equal((await room("orders")).displayName, "订单协作群");
    assert.equal((await room("notice")).displayName, "notice");
    assert.equal((await room("notice")).settings.automatic, false);

    await page.locator("#room-search-toggle").click();
    assert.equal(await page.locator("#room-search").getAttribute("placeholder"), "搜索会话");
    for (const [q, n] of [["订单", 1], [notice.id.slice(0, 12), 1], ["orders", 1], ["验收渠道", 0], ["missing-room", 0]]) {
      await page.locator("#room-search").fill(q);
      assert.equal(await page.locator(".room-item").count(), n, q);
    }
    assert((await page.locator(".room-empty-list").innerText()).includes("没有匹配的会话"));
    await page.locator("#room-search").press("Escape");
    await page.locator("#room-search").waitFor({ state: "hidden" });
    assert.equal(await page.evaluate(() => document.activeElement?.id), "room-search-toggle");
    assert.equal(await page.locator(".room-item").count(), 2);
    check("Room defaults, preview, search");

    await openRoom(notice.id);
    const agentSwitch = page.getByRole("switch", { name: "启用 Agent", exact: true });
    assert.equal(await agentSwitch.getAttribute("aria-checked"), "false");
    assert.equal(await page.locator("#room-trigger-chat, #room-schedules, #room-agent").count(), 0);
    await screenshot("agent-off");
    await checkDrawerBounds();
    await page.keyboard.press("Escape");
    await page.locator("#room-settings").waitFor({ state: "hidden" });
    await openRoom(notice.id);
    await agentSwitch.click();
    await page.getByRole("switch", { name: "收到私聊消息" }).waitFor();
    assert.equal(await page.locator("#room-trigger-proactive").count(), 0);
    await agentSwitch.click();
    await page.locator('#room-automatic[aria-checked="false"]').waitFor();
    await page.locator(".room-drawer-backdrop").click({ position: { x: 10, y: 10 } });
    await page.locator("#room-settings").waitFor({ state: "hidden" });
    check("full-height drawer stays anchored on the right and closes on Escape or outside click");
    check("disabled agent hides its settings and direct rooms omit group participation");

    let memberOrder = ["member-a", "member-b"];
    const orderMembers = async (route) => {
      if (route.request().postDataJSON()?.method !== "Desktop.ListRooms") return route.continue();
      const res = await route.fetch(), rooms = await res.json();
      const m = rooms.find((r) => r.id === orders.id).room;
      const byID = new Map((m.members || []).map((u) => [u.id, u]));
      m.members = memberOrder.map((id) => byID.get(id)).filter(Boolean);
      await route.fulfill({ response: res, json: rooms });
    };
    await page.route("**/rpc", orderMembers);
    const firstModelReq = Promise.withResolvers(), releaseModels = Promise.withResolvers();
    let modelReqs = 0;
    const modelRes = async (route) => {
      if (route.request().postDataJSON()?.method !== "Desktop.ListRoomModels") return route.fallback();
      modelReqs++;
      if (modelReqs === 1) { firstModelReq.resolve(); await releaseModels.promise; }
      if (modelReqs === 2) return route.fulfill({ status: 503, json: { error: "Model list unavailable" } });
      return route.continue();
    };
    await page.route("**/rpc", modelRes);
    await openRoom(orders.id);
    const model = page.locator("#room-model"), currentModel = () => model.locator("option:checked").innerText();
    await page.locator('#room-model[aria-busy="true"]').waitFor({ timeout: 5000 });
    await firstModelReq.promise;
    assert.equal(await currentModel(), "正在读取…");
    assert(await model.isDisabled());
    releaseModels.resolve();
    await model.locator('option[value="fixture/room-b"]').waitFor({ state: "attached" });
    assert(await model.isEnabled());
    assert.equal(await page.locator("#messages-page").getByRole("heading", { level: 1 }).innerText(), "订单协作群");
    assert.equal(await page.locator("#room-messages, .room-message, #room-filter-issues").count(), 0);

    const memberTiles = page.locator("#room-settings .room-member-tile"), memberNames = () => memberTiles.locator(".room-member-name").allTextContents();
    const members = page.locator("#room-members-toggle");
    assert.equal(await members.getAttribute("aria-expanded"), "false");
    assert.match(await members.innerText(), /2 人/);
    assert.equal(await memberTiles.count(), 0);
    const order = ["#room-automatic", "#room-agent", "#room-model", "#room-trigger-chat", ".room-drawer-block", "#room-members-toggle", "#room-conversation-copy"];
    const rows = await Promise.all(order.map(selector => page.locator(selector).boundingBox()));
    assert(rows.every((row, i) => row && (!i || row.y > rows[i-1].y)), "agent and model first, members and ID last");
    assert(rows[2].y + rows[2].height < 600);
    await members.press("Enter");
    assert.equal(await members.getAttribute("aria-expanded"), "true");
    await memberTiles.getByText("成员乙", { exact: true }).click();
    assert.deepEqual(await memberNames(), ["成员甲", "成员乙"]);
    memberOrder = ["member-b", "member-a"];
    await sendFixture(home, channel, { presentation: orderPres("成员乙（已同步）"),message:{msgid:"refresh",roomid:"orders",from:"new-member",msgtime:Date.now()-3*86400000,msgtype:"text",text:{content:"订单 1001 已创建"}} });
    await memberTiles.getByText("成员乙（已同步）", { exact: true }).waitFor();
    assert.deepEqual(await memberNames(), ["成员甲", "成员乙（已同步）"]);
    assert.equal(await page.locator("#room-settings .room-member-card strong").innerText(), "成员乙（已同步）");
    await memberTiles.getByText("成员乙（已同步）", { exact: true }).click();
    await screenshot("members-open");
    await members.press("Space");
    assert.equal(await memberTiles.count(), 0);
    await page.unroute("**/rpc", orderMembers);

    assert.deepEqual(await model.locator("option").allTextContents(), ["跟随 Agent · room-a · Room fixture", "room-a · Room fixture", "room-b · Room fixture"]);
    assert.equal(await currentModel(), "room-a · Room fixture");
    await page.locator("#room-drawer-toggle[aria-expanded=true]").click();
    await openRoom(orders.id);
    const retry = page.locator("#room-settings").getByRole("button", { name: "重试", exact: true });
    await retry.waitFor();
    assert.equal(await currentModel(), "fixture/room-a（不可用）");
    assert.equal(await model.inputValue(), "fixture/room-a");
    await retry.click();
    await model.locator('option[value="fixture/room-b"]').waitFor({ state: "attached" });
    await page.unroute("**/rpc", modelRes);
    await page.locator("#notice").waitFor({ state: "hidden" });
    assert.equal(await members.getAttribute("aria-expanded"), "false");
    await screenshot("agent-on");
    check("drawer loading, member stability, model retry");

    const drawer = page.locator("#room-settings"), dlg = drawer.locator("dialog[open]");
    const save = dlg.getByRole("button", { name: "保存", exact: true }), prompt = page.locator("#room-prompt");
    const openPrompt = drawer.getByRole("button", { name: /会话指令/ });
    assert.equal(await page.locator("#room-schedules").count(), 0);
    assert.equal((await page.locator("#room-conversation-copy .code").innerText()).trim(), "orders");
    await openPrompt.focus();
    await openPrompt.press("Enter");
    assert(await dlg.evaluate(el=>el.matches(":modal")));
    for (const key of ["Tab","Tab","Shift+Tab"]) {
      await page.keyboard.press(key);
      assert(await dlg.evaluate(el=>el.contains(document.activeElement)));
    }
    await page.keyboard.press("Escape");
    assert(await openPrompt.evaluate(el=>el===document.activeElement));
    await openPrompt.click(); await prompt.fill("CANCELLED_ROOM_PROMPT");
    await page.keyboard.press("Escape");
    await page.locator("#dialog[open]").waitFor();
    await page.keyboard.press("Escape");
    assert.equal(await prompt.inputValue(),"CANCELLED_ROOM_PROMPT");
    await dlg.getByRole("button", { name: "取消", exact: true }).click();
    await openPrompt.click(); assert.notEqual(await prompt.inputValue(), "CANCELLED_ROOM_PROMPT");
    await prompt.fill("UNSAVED_ROOM_PROMPT");
    await rpc("SetPreferences", { language: "zh-Hans", theme: "dark" });
    await page.waitForFunction(() => document.documentElement.dataset.theme === "dark");
    assert.equal(await prompt.inputValue(), "UNSAVED_ROOM_PROMPT");
    await save.click(); await dlg.waitFor({ state: "hidden" });

    await drawer.getByRole("button", { name: /会话上下文/ }).click();
    await page.locator("#room-context").fill("[]"); await save.click();
    await dlg.getByRole("alert").filter({ hasText: "上下文必须是键值均为文本的 JSON 对象" }).waitFor();
    await page.locator("#room-context").fill('{"scope":"message-e2e"}');
    await save.click(); await dlg.waitFor({ state: "hidden" });

    await drawer.getByRole("button", { name: /正则匹配/ }).click();
    await page.locator("#room-trigger-self").check(); await save.click();
    await page.locator("#notice").filter({ hasText: "启用自己发送的消息时必须填写正则表达式" }).waitFor();
    assert.equal((await rpc("ReadRoomByID", orders.id)).settings.trigger.self.enabled, false);
    await page.locator("#room-self-pattern").fill("^#run");
    await page.locator("#room-trigger-regex").check();
    await page.locator("#room-regex-pattern").fill("订单");
    await save.click(); await dlg.waitFor({ state: "hidden" });

    const proactive = page.locator("#room-trigger-proactive");
    assert.equal(await proactive.getAttribute("aria-checked"), "false");
    await proactive.click(); await page.locator('#room-trigger-proactive[aria-checked="true"]').waitFor();
    await model.selectOption("fixture/room-b");
    await wait(async () => (await rpc("ReadRoomByID", orders.id)).settings.model === "fixture/room-b");
    const saved = (await rpc("ReadRoomByID", orders.id)).settings;
    assert.deepEqual(saved.trigger, { chat: { enabled: true }, proactive: { enabled: true }, regex: { enabled: true, pattern: "订单" }, self: { enabled: true, pattern: "^#run" } });
    assert(saved.automatic && saved.model === "fixture/room-b" && saved.prompt === "UNSAVED_ROOM_PROMPT" && saved.context.scope === "message-e2e");
    assert.deepEqual(roomRecord(home, orders.id).settings.trigger, { proactive: true, self: { enabled: true, pattern: "^#run" }, regex: { pattern: "订单" } });
    await item.locator(".side-dot.proactive").waitFor();
    await screenshot("rooms-dark");
    await drawer.getByRole("button", { name: "关闭会话设置" }).click();
    await drawer.waitFor({ state: "hidden" });
    await page.locator("#room-drawer-toggle").click();
    await drawer.waitFor();

    await emit("orders", "order-record", "", {
      msgtype: "chatrecord", text: undefined, msgtime: Date.now() - 2 * 86400000,
      chatrecord: { title: "报价记录", item: [{ msgtype: "mixed", mixed: { item: [
        { msgtype: "text", text: { content: "订单明细" } },
        { msgtype: "link", link: { title: "报价单", link_url: "https://example.invalid/order" } },
      ] } }] },
    });
    await wait(async () => (await page.locator(".msg-summary").first().innerText()) === "报价记录 订单明细 报价单 https://example.invalid/order");
    await wait(async () => await item.locator(".room-summary").innerText() === "报价记录 订单明细 报价单 https://example.invalid/order");
    check("forwarded mixed content has the same ordered summary in the Room list and history");
    await emit("orders", "order-image", "", { msgtype: "image", image: { media_id:"preview" }, text: undefined, msgtime: Date.now() - 2 * 86400000 });
    await wait(async () => await page.locator(".msg-summary").first().innerText() === "[图片]");
    assert.equal(await item.locator(".room-summary").innerText(), "[图片]");
    assert((await item.getAttribute("title")).endsWith("[图片]"));
    await screenshot("image-preview");
    await rpc("SetPreferences", { language: "en", theme: "light" });
    await drawer.getByRole("switch", { name: "Proactive group chat", exact: true }).waitFor();
    assert.equal(await item.locator(".room-summary").innerText(), "[Image]");
    assert.equal(await page.locator(".msg-summary").first().innerText(), "[Image]");
    check("image replaces previous text in the localized Room preview and message list");
    await drawer.getByRole("button", { name: /Regex matching/ }).click();
    await dlg.getByText("Messages sent by this account", { exact: true }).waitFor();
    await dlg.getByRole("button", { name: "Cancel", exact: true }).click();
    await screenshot("rooms-en-light");
    for (const width of [1180, 860]) {
      await page.setViewportSize({ width, height: 800 }); await pause(200);
      await checkDrawerBounds();
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await screenshot("rooms-" + width);
    }
    await rpc("SetPreferences", { language: "zh-Hans", theme: "light" });
    check("prompt/context/trigger validation, save, themes & responsive widths");

    await stop(); preview = await start();
    assert.equal((await room("notice")).settings.automatic, false);
    assert.equal((await room("orders")).settings.automatic, true);
    assert.equal((await room("orders")).settings.trigger.proactive.enabled, true);
    assert.equal((await room("notice")).settings.trigger.proactive.enabled, false);
    await stop();
    const cfg = path.join(home, "aicat.yaml");
    fs.writeFileSync(cfg, fs.readFileSync(cfg, "utf8").replace(/(roomDefaults["]?:\s*[{]?\s*["]?automatic["]?:\s*)true/,'$1false'));
    preview = await start();
    await wait(async () => (await rpc("State")).messageChannels[channelKeys.get(channel)].phase === "connected");
    const yesterday = new Date(); yesterday.setDate(yesterday.getDate() - 1); yesterday.setHours(12, 0, 0, 0);
    await emit("opt-out", "opt-out-1", "遵循全局关闭设置", { msgtime: yesterday.getTime() });
    assert.equal((await room("opt-out")).settings.automatic, false);
    assert.equal((await room("orders")).settings.automatic, true);
    await rpc("UpdateAccountTriggers",channelKeys.get(channel),"group",{automatic:false});
    assert.equal((await room("orders")).settings.automatic, false);
    await configure("orders", { automatic: true });
    await stop(); preview = await start();
    assert.equal((await room("orders")).settings.automatic, true);
    assert.equal((await room("opt-out")).settings.automatic, false);
    check("global/per-room automatic defaults survive restart");

    const gwPort = Number((await rpc("State")).gateway.addr.split(":").pop());
    const mcp = createMCPClient(gwPort, fs.readFileSync(path.join(home, "credentials/mcp-token"), "utf8").trim());
    await mcp.rpc("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "messages-e2e", version: "1" } });
    const mcpCall = async (name, args) => {
      const res = await mcp.tool(name, args);
      assert.equal(res.status, 200);
      assert(!res.json.error && !res.json.result.isError, JSON.stringify(res.json));
      return res.json.result.structuredContent ?? JSON.parse(res.json.result.content[0].text);
    };
    const ordersRoom = await room("orders"), noticeRoom = await room("notice");
    assert.equal((await mcpCall("rooms_list", { query: "订单协作群" })).items.find((r) => r.id === ordersRoom.id)?.name, ordersRoom.displayName);
    await mcpCall("schedules_set", { room_id: ordersRoom.id, id: "hourly-reminder", schedule: { name: "整点提醒", prompt: "定时提醒（白天每 3 小时一次）：提醒大家活动一下。", cron: "0 8,11,14,17,20 * * *", timezone: "Asia/Shanghai", enabled: true } });
    await mcpCall("schedules_set", { room_id: noticeRoom.id, id: "daily-report", schedule: { name: "日报提醒", prompt: "提醒整理今日进展。", cron: "0 18 * * *", timezone: "Asia/Shanghai", enabled: true } });
    await page.setViewportSize({ width: 1180, height: 800 });
    await page.goto(preview, { waitUntil: "domcontentloaded" });
    await page.locator("#overview").waitFor();
    await page.locator("#nav-messages").click();
    await wait(async () => (await page.locator("#room-schedules-entry").innerText()).includes("2"));
    await openRoom(ordersRoom.id);
    await wait(async () => (await page.locator("#room-schedules").innerText()).includes("整点提醒"));
    await page.locator("#room-schedules").scrollIntoViewIfNeeded();
    const timing = await drawer.locator(".schedule-timing").innerText();
    assert.match(timing, /下次 .*Asia\/Shanghai/);
    await screenshot("room-schedules");
    await agentSwitch.click();
    await page.locator('#room-automatic[aria-checked="false"]').waitFor();
    assert.equal(await drawer.locator("#room-trigger-chat, #room-trigger-proactive, #room-schedules, #room-model").count(), 0);
    assert.equal(await members.getAttribute("aria-expanded"), "false");
    await members.click();
    assert.equal(await memberTiles.count(), 2);
    await members.click();
    assert.equal(await item.locator(".side-dot").getAttribute("title"), "Agent 未启用");
    await agentSwitch.click();
    await drawer.getByRole("switch", { name: "群里被 @ 时" }).waitFor();
    assert.equal(await proactive.getAttribute("aria-checked"), "true");
    await model.locator('option[value="fixture/room-b"]:enabled').waitFor({ state: "attached" });
    assert.equal(await model.inputValue(), "fixture/room-b");
    assert((await drawer.locator("#room-schedules").innerText()).includes("整点提醒"));
    assert.deepEqual((await room("orders")).settings, ordersRoom.settings);
    check("agent switch preserves members, triggers, model, prompt, context and schedules");
    await page.locator("#room-schedules-entry").click();
    await wait(async () => { const t = await page.locator(".room-main").innerText(); return t.includes("整点提醒") && t.includes("日报提醒") && t.includes("此会话未启用 Agent，到点将跳过。"); });
    assert.equal(await page.locator('[data-schedule-id="hourly-reminder"] .room-schedule-room').innerText(), `${ordersRoom.displayName} · 验收渠道 · fixture-account`);
    assert.equal(await page.locator('[data-schedule-id="daily-report"] .room-schedule-room').innerText(), `${noticeRoom.displayName} · 验收渠道 · fixture-account`);
    await screenshot("schedules-overview");
    assert.equal(await page.locator('[data-schedule-id="hourly-reminder"] .schedule-timing').innerText(), timing);
    await page.locator('.room-schedule-item[data-schedule-id="hourly-reminder"] input[type="checkbox"]').click();
    await wait(async () => (await rpc("ListSchedules")).find((s) => s.id === "hourly-reminder")?.schedule.enabled === false);
    await page.locator('.room-schedule-item[data-schedule-id="daily-report"] .room-schedule-room').click();
    await wait(async () => (await page.locator("#messages-page").getByRole("heading", { level: 1 }).innerText()).includes("notice"));
    await page.locator("#room-schedules-entry").click();
    const daily = page.locator('[data-schedule-id="daily-report"]');
    assert.match(await daily.innerText(), /每天 18:00/);
    assert.doesNotMatch(await daily.innerText(), /下次|0 18 \* \* \*/);
    await daily.locator("summary").click();
    assert.match(await daily.innerText(), /0 18 \* \* \*/);
    await daily.getByRole("button",{name:"删除定时规则"}).click();
    await page.locator("#dialog footer button").last().click();
    await wait(async () => (await rpc("ListSchedules")).length === 1);
    check("schedules overview, toggle, jump and delete");

    await checkChannelFilter();
    fs.rmSync(path.join(home,"agents/codex/account","signed-out"));
    await rpc("AgentAccount","codex","login");
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-codex").click();
    await page.locator("#extension-menu").click();
    await page.locator('[data-action="extension-menu-uninstall"]').click();
    await page.locator("#dialog").getByText(/退出 ChatGPT 账号/).waitFor();
    await page.locator("#dialog footer button").last().click();
    await wait(async()=> {
      const entry=(await rpc("State")).extensions.find(x=>x.id==="codex");
      return !entry.installed && !entry.nativeAccount.linked;
    });
    assert(fs.existsSync(path.join(home,"agents/codex/account","signed-out")));
    check("Uninstalling a connected extension warns and signs out.");
    assert.deepEqual(report.pageErrors, []);
    report.passed = true;
  } catch (e) {
    report.error = e.stack;
    if (page) { report.failureBody = await page.locator("body").innerText().catch(() => ""); await screenshot("failure").catch(() => {}); }
    throw e;
  } finally {
    await browser?.close(); await stop();
    await Promise.all(registries.map((r) => r.close()));
    fs.writeFileSync(path.join(root, "report.json"), JSON.stringify(report, null, 2), { mode: 0o600 });
    console.log(JSON.stringify({ passed: report.passed, checks: report.checks.length, root }));
  }
})().catch((e) => { console.error(e); process.exitCode = 1; });
