const { sendFixture } = require("./fixtures/channel-control.cjs");
const { freePort, launchBrowser, roomDesktop, sleep: pause } = require("./preview.cjs");
const fs = require("node:fs");
const path = require("node:path");
const { createRegistry } = require("./fixtures/channel-registry.cjs");
const crypto = require("node:crypto");
const assert = require("node:assert/strict");

const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
const root = path.resolve(process.argv[3] || "build/messages-" + Date.now());
if (fs.existsSync(root)) throw Error("Use a fresh output directory");
fs.mkdirSync(root, { recursive: true, mode: 0o700 });
const home = path.join(root, "home");
fs.mkdirSync(home, { mode: 0o700 });
const hash = (value) => crypto.createHash("sha256").update(value).digest("hex");
const report = {
  passed: false,
  command: process.argv,
  coverage:
    "Headless Chromium, hidden e2e desktop, installed NPM channels, real Room storage and settings services. Provider model catalog and platform are fixtures; no native-window or live-platform coverage.",
  hashes: Object.fromEntries(
    [
      binary,
      "ui/src/components/MessagesPage.vue",
      "ui/src/components/RoomSidebar.vue",
      "ui/src/components/RoomChannelFilter.vue",
      "ui/src/components/RoomChannelIcon.vue",
      "ui/src/components/SidebarPanel.vue",
      "ui/src/state/format.ts",
      "ui/src/translations.json",
      "ui/src/components/RoomSettings.vue",
      "ui/src/components/ScheduleList.vue",
      "ui/index.html",
      "internal/messages/presentation.go",
      "internal/messages/catalog.go",
      "runtime/channel-host/native.mjs",
      "runtime/channel-host/state.mjs",
      "ui/src/app.css",
      "internal/messages/triggers.go",
      "e2e/messages.cjs",
    ].map((file) => [file, hash(fs.readFileSync(file))]),
  ),
  checks: [],
  pageErrors: [],
};
const { start, stop, rpc, wait } = roomDesktop(binary, root, home, 30000);
const check = (name, condition = true) => {
  assert(condition, name);
  report.checks.push(name);
  console.log("PASS", name);
};
let browser, page, preview;
const registries = [];
const channel = "fixture.messages";
const list = () => rpc("ListRooms");
async function room(conversation) {
  const row = (await list()).find((r) => r.conversation === conversation);
  assert(row, "Missing Room " + conversation);
  return rpc("ReadRoomByID", row.id);
}
async function configure(conversation, patch) {
  const value = await room(conversation);
  await rpc("UpdateRoomSettings", value.id, { ...value.settings, ...patch });
}
async function emit(conversation, id, text, extra = {}, target = channel) {
  await sendFixture(home, target, {
    message: {
      msgid: id,
      roomid: conversation,
      from: "业务成员",
      msgtype: "text",
      msgtime: Date.now(),
      text: { content: text },
      ...extra,
    },
  });
}
async function openRoom(id) {
  await page.locator('[data-room-id="' + id + '"]').click();
  await page.locator("#room-drawer-toggle[aria-expanded=false]").click();
  await wait(
    async () =>
      (await page
        .locator('[data-room-id="' + id + '"]')
        .getAttribute("aria-current")) === "true" &&
      (await page.locator("#room-settings").isVisible()),
  );
}
async function screenshot(name) {
  await page.screenshot({
    path: path.join(root, name + ".png"),
    fullPage: true,
  });
}

async function installChannel(id, name) {
  const packageName = "@fixture/" + id.split(".").at(-1);
  const registry = await createRegistry(path.join(root, id), {
    name: packageName,
    version: "1.0.0",
    type: "module",
    aicat: {
      api: 3,
      id,
      entry: "index.mjs",
      identityFields: ["account"],
      fields: [
        { key: "account", type: "string", required: true, label: "账号" },
      ],
      capabilities: { send: true },
      room: {
        trigger: {
          chat: { enabled: true },
          regex: { enabled: true, pattern: ".*" },
        },
      },
    },
  }, `import {fixtureChannel} from './channel-control.cjs';import fs from 'node:fs';import path from 'node:path';export function createChannel(api){return fixtureChannel(api,{open(){return {}},close(){},async receive(query){if(query.presentation)await api.updateRoom(query.presentation);const messages=query.messages || (query.message?[query.message]:[]);if(messages.length)await api.publish(messages);return {}},send(event){fs.appendFileSync(path.join(api.stateDirectory,'sent.jsonl'),JSON.stringify(event)+'\\n');if(event.data.text.content.includes('uncertain'))throw Error('PLATFORM_UNCERTAIN');return {confirmation:'fixture_platform',chatId:event.data.roomid}}})}`, { control: true, archiveName: "channel.tgz" });
  registries.push(registry);
  await rpc("InstallChannelPackage", {
    id,
    name,
    package: packageName,
    version: "1.0.0",
    format: "aicat",
    registry: registry.url,
    publisher: "fixture",
  });
  await rpc("ConfigureMessageChannel", id, {
    accountId: "",
    secret: "",
    values: { account: "fixture-account" },
  });
  await rpc("SetExtensionEnabled", id, true);
  await wait(
    async () =>
      (await rpc("State")).messageChannels[id].phase === "connected",
  );
}

(async () => {
  try {
    const port = await freePort();
    require("./fixtures/room-provider.cjs").seedRoomProvider(home);
    const codex = require("./fixtures/codex-launcher.cjs").installCodex(root);
    fs.writeFileSync(
      path.join(home, "aicat.yaml"),
      JSON.stringify({
        gateway: { addr: "127.0.0.1:" + port },
        ui: { language: "zh-Hans", theme: "light" },
        systemProxy: { enabled: false },
        extensions: { traffic: { enabled: false } },
        messageExecution: { codexBinary: codex },
      }),
    );
    fs.writeFileSync(
      path.join(root, "os-state.json"),
      JSON.stringify({ services: [], trusted: true, recordProxyWrites: true }),
    );
    preview = await start();
    browser = await launchBrowser();
    page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
    page.on("pageerror", (e) => report.pageErrors.push(e.message));
    const calls = [];
    page.on("request", (request) => {
      if (request.url().endsWith("/rpc"))
        calls.push(JSON.parse(request.postData() || "{}").method);
    });
    await page.goto(preview);
    await page.waitForFunction(() => !!window.desktop?.state());
    await page.locator("#nav-messages").click();
    await wait(async () =>
      (await page.locator("#messages-page").innerText()).includes(
        "渠道收到消息后",
      ),
    );
    await screenshot("empty");
    check("empty Room management page offers the add-channel entry");
    await page.locator("#room-empty-add-channel").click();
    await page.locator("#extension-search").waitFor();
    assert.equal(
      await page.locator("#extension-cat-channel").getAttribute("aria-selected"),
      "true",
    );
    const channelIds = (await rpc("State")).extensions
      .filter((item) => item.categories.includes("消息渠道"))
      .map((item) => item.id)
      .sort();
    const visibleChannels = async () =>
      (
        await page
          .locator(".ext-dir-row")
          .evaluateAll((items) =>
            items.map((item) => item.id.replace(/^directory-extension-/, "")),
          )
      ).sort();
    assert.deepEqual(await visibleChannels(), channelIds);
    await page.locator("#extension-search").fill("企业微信");
    assert.deepEqual(await visibleChannels(), ["wecom", "wecom-local"]);
    await page.locator("#extension-search").fill("");
    await screenshot("add-channel");
    await page.locator("#history-back").click();
    await page.locator("#messages-page").waitFor();
    await page.locator("#history-forward").click();
    assert.equal(
      await page.locator("#extension-cat-channel").getAttribute("aria-selected"),
      "true",
    );
    await page.locator("#history-back").click();
    await page.locator("#messages-page").waitFor();
    check(
      "add-channel entry selects the channel category, combines text search and restores through navigation history",
    );
    await installChannel(channel, "验收渠道");
    await emit("orders", "order-1", "订单 1001 已创建", { room_type: "group", msgtime: Date.now() - 3 * 86400000 });
    await emit("notice", "notice-1", "系统公告");
    const orderPresentation = (name) => ({
      roomid: "orders",
      name: "订单协作群",
      kind: "group",
      avatar: "",
      members: { "member-a": { name: "成员甲" }, "member-b": { name } },
    });
    await sendFixture(home, channel, {
      presentation: orderPresentation("成员乙"),
    });
    await wait(async () => (await list()).length === 2);
    const orders = (await list()).find((r) => r.conversation === "orders");
    const notice = (await list()).find((r) => r.conversation === "notice");
    await wait(async () => (await page.locator(".room-item").count()) === 2);
    const item = page.locator('[data-room-id="' + orders.id + '"]');
    await wait(async () => (await item.innerText()).includes("订单协作群"));
    assert.equal(await item.locator(".channel-icon").getAttribute("title"), "验收渠道");
    assert.equal(await item.locator(".room-summary").innerText(), "订单 1001 已创建");
    assert.equal(await item.locator("time").getAttribute("datetime"), orders.updatedAt);
    assert.equal(await item.locator(".side-dot").count(), 0);
    assert.equal((await room("orders")).settings.automatic, true);
    assert.equal((await room("notice")).settings.automatic, true);
    await configure("notice", { automatic: false });
    await configure("orders", { model: "fixture/room-a", name: "旧别名" });
    assert.equal((await room("orders")).displayName, "订单协作群");
    assert.equal((await room("notice")).displayName, "notice");
    await wait(async () => (await item.innerText()).includes("订单协作群"));
    assert.equal((await room("notice")).settings.automatic, false);
    check("new Rooms default to automatic processing and explicit opt-out remains available");
    await page.locator("#room-search-toggle").click();
    await page.locator("#room-search").fill("订单");
    assert.equal(await page.locator(".room-item").count(), 1);
    await page.locator("#room-search").fill(notice.id.slice(0, 12));
    assert.equal(await page.locator(".room-item").count(), 1);
    assert.equal(await page.locator("#room-search").getAttribute("placeholder"), "搜索 Room");
    await page.locator("#room-search").fill("orders");
    assert.equal(await page.locator(".room-item").count(), 1);
    await page.locator("#room-search").fill("验收渠道");
    assert.equal(await page.locator(".room-item").count(), 0);
    await page.locator("#room-search").fill("missing-room");
    assert.equal(await page.locator(".room-item").count(), 0);
    assert(
      (await page.locator(".room-empty-list").innerText()).includes(
        "没有匹配的 Room",
      ),
    );
    await page.locator("#room-search").press("Escape");
    await page.locator("#room-search").waitFor({ state: "hidden" });
    assert.equal(await page.evaluate(() => document.activeElement?.id), "room-search-toggle");
    assert.equal(await page.locator(".room-item").count(), 2);

    check(
      "Room sidebar shows the latest preview and searches by Room name, conversation and ID only",
    );
    let memberOrder = ["member-a", "member-b"];
    const orderRoomMembers = async (route) => {
      if (route.request().postDataJSON()?.method !== "Desktop.ListRooms") {
        await route.continue();
        return;
      }
      const response = await route.fetch();
      const rooms = await response.json();
      const members = rooms.find((room) => room.id === orders.id).presentation;
      members.members = Object.fromEntries(
        memberOrder.map((id) => [id, members.members[id]]),
      );
      await route.fulfill({ response, json: rooms });
    };
    await page.route("**/rpc", orderRoomMembers);
    const firstModelRequest = Promise.withResolvers();
    const releaseModels = Promise.withResolvers();
    let modelRequests = 0;
    const modelResponses = async (route) => {
      if (route.request().postDataJSON()?.method !== "Desktop.ListRoomModels") {
        await route.fallback();
        return;
      }
      modelRequests++;
      if (modelRequests === 1) {
        firstModelRequest.resolve();
        await releaseModels.promise;
      }
      if (modelRequests === 2) {
        await route.fulfill({ status: 503, json: { error: "Model list unavailable" } });
      } else {
        await route.continue();
      }
    };
    await page.route("**/rpc", modelResponses);
    await openRoom(orders.id);
    const model = page.locator("#room-model");
    const currentModelLabel = () => model.locator("option:checked").innerText();
    await page.locator("#room-settings").getByRole("status").filter({ hasText: "正在读取…" }).waitFor({ timeout: 5000 });
    await firstModelRequest.promise;
    assert.equal(await currentModelLabel(), "fixture/room-a");
    assert(await model.isDisabled());
    releaseModels.resolve();
    await model.locator('option[value="fixture/room-b"]').waitFor({ state: "attached" });
    assert(await model.isEnabled());
    assert.equal(
      await page.locator("#messages-page").getByRole("heading", { level: 1 }).innerText(),
      "订单协作群",
    );
    assert.equal(
      await page
        .locator(
          "#room-messages, .room-message, #room-tasks, #room-filter-issues",
        )
        .count(),
      0,
    );
    check(
      "Room workspace opens the settings drawer without task or send records",
    );
    const memberTiles = page.locator("#room-settings .room-member-tile");
    const memberNames = () => memberTiles.locator(".room-member-name").allTextContents();
    await memberTiles.getByText("成员乙", { exact: true }).click();
    assert.deepEqual(await memberNames(), ["成员甲", "成员乙"]);
    memberOrder = ["member-b", "member-a"];
    await sendFixture(home, channel, {
      presentation: orderPresentation("成员乙（已同步）"),
    });
    await memberTiles.getByText("成员乙（已同步）", { exact: true }).waitFor();
    assert.deepEqual(await memberNames(), ["成员甲", "成员乙（已同步）"]);
    assert.equal(
      await page.locator("#room-settings .room-member-card strong").innerText(),
      "成员乙（已同步）",
    );
    await memberTiles.getByText("成员乙（已同步）", { exact: true }).click();
    await page.unroute("**/rpc", orderRoomMembers);
    check("Room members keep their positions and selection when refreshed data arrives in a different order");
    assert.deepEqual(await model.locator("option").allTextContents(), ["请选择供应商模型", "fixture/room-a", "fixture/room-b"]);
    assert.equal(await currentModelLabel(), "fixture/room-a");
    await page.locator("#room-drawer-toggle[aria-expanded=true]").click();
    await openRoom(orders.id);
    const retry = page.locator("#room-settings").getByRole("button", { name: "重试", exact: true });
    await retry.waitFor();
    assert.equal(await currentModelLabel(), "fixture/room-a");
    assert.equal(await model.inputValue(), "fixture/room-a");
    await retry.click();
    await model.locator('option[value="fixture/room-b"]').waitFor({ state: "attached" });
    assert.equal(await currentModelLabel(), "fixture/room-a");
    await page.unroute("**/rpc", modelResponses);
    check("Opening Room settings loads model choices before dropdown interaction, preserves model IDs and can retry errors");

    const drawer = page.locator("#room-settings");
    const settingsDialog = drawer.locator("dialog[open]");
    const save = settingsDialog.getByRole("button", { name: "保存", exact: true });
    const prompt = page.locator("#room-prompt");
    const openPrompt = drawer.getByRole("button", { name: /Room prompt/ });
    await openPrompt.click();
    await prompt.fill("CANCELLED_ROOM_PROMPT");
    await settingsDialog.getByRole("button", { name: "取消", exact: true }).click();
    await openPrompt.click();
    assert.notEqual(await prompt.inputValue(), "CANCELLED_ROOM_PROMPT");
    await prompt.fill("UNSAVED_ROOM_PROMPT");
    await rpc("SetPreferences", { language: "zh-Hans", theme: "dark" });
    await page.waitForFunction(() => document.documentElement.dataset.theme === "dark");
    assert.equal(await prompt.inputValue(), "UNSAVED_ROOM_PROMPT");
    await save.click();
    await settingsDialog.waitFor({ state: "hidden" });
    check("the prompt dialog preserves drafts through refresh and cancels without saving");

    await drawer.getByRole("button", { name: /会话上下文/ }).click();
    await page.locator("#room-context").fill("[]");
    await save.click();
    await settingsDialog.getByRole("alert").filter({ hasText: "上下文必须是键值均为文本的 JSON 对象" }).waitFor();
    await page.locator("#room-context").fill('{"scope":"message-e2e"}');
    await save.click();
    await settingsDialog.waitFor({ state: "hidden" });

    await drawer.getByRole("button", { name: /正则匹配/ }).click();
    await page.locator("#room-trigger-self").check();
    await save.click();
    await page.locator("#notice").filter({ hasText: "启用自己发送的消息时必须填写正则表达式" }).waitFor();
    assert.equal((await rpc("ReadRoomByID", orders.id)).settings.trigger.self.enabled, false);
    check("invalid context and an empty self pattern are rejected without saving");
    await page.locator("#room-self-pattern").fill("^#run");
    await page.locator("#room-trigger-regex").check();
    await page.locator("#room-regex-pattern").fill("订单");
    await save.click();
    await settingsDialog.waitFor({ state: "hidden" });

    const proactive = page.locator("#room-trigger-proactive");
    assert.equal(await proactive.getAttribute("aria-checked"), "false");
    await proactive.click();
    await page.locator('#room-trigger-proactive[aria-checked="true"]').waitFor();
    await model.selectOption("fixture/room-b");
    await wait(async () => (await rpc("ReadRoomByID", orders.id)).settings.model === "fixture/room-b");
    const saved = (await rpc("ReadRoomByID", orders.id)).settings;
    assert.deepEqual(saved.trigger, {
      chat: { enabled: true },
      proactive: { enabled: true },
      regex: { enabled: true, pattern: "订单" },
      self: { enabled: true, pattern: "^#run" },
    });
    assert(
      saved.automatic &&
        saved.model === "fixture/room-b" &&
        saved.prompt === "UNSAVED_ROOM_PROMPT" &&
        saved.context.scope === "message-e2e",
    );
    const stored = JSON.parse(
      fs.readFileSync(path.join(home, "rooms", orders.id, "room.json"), "utf8"),
    );
    assert.deepEqual(stored.settings.trigger, {
      proactive: true,
      self: { enabled: true, pattern: "^#run" },
      regex: { pattern: "订单" },
    });
    await item.locator(".side-dot.proactive").waitFor();
    check("settings save chat, regex and self triggers as room.json overrides and update the sidebar mode indicator");
    await screenshot("rooms-dark");
    await rpc("SetPreferences", { language: "en", theme: "light" });
    await drawer.getByText("Proactive mode", { exact: true }).waitFor();
    await drawer.getByRole("button", { name: /Regex matching/ }).click();
    await settingsDialog.getByText("Messages sent by this account", { exact: true }).waitFor();
    await settingsDialog.getByRole("button", { name: "Cancel", exact: true }).click();
    await screenshot("rooms-en-light");
    for (const width of [1180, 860]) {
      await page.setViewportSize({ width, height: 800 });
      await pause(200);
      assert(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      );
      await screenshot("rooms-" + width);
    }
    await rpc("SetPreferences", { language: "zh-Hans", theme: "light" });
    check(
      "English, light and dark themes and 1180/860 widths keep the Room page usable",
    );
    await stop();
    preview = await start();
    assert.equal((await room("notice")).settings.automatic, false);
    assert.equal((await room("orders")).settings.automatic, true);
    assert.equal((await room("orders")).settings.trigger.proactive.enabled, true);
    assert.equal((await room("notice")).settings.trigger.proactive.enabled, false);
    check("explicit Room opt-out and proactive trigger survive restart");
    await stop();
    const configFile = path.join(home, "aicat.yaml");
    fs.writeFileSync(configFile, fs.readFileSync(configFile, "utf8").trimEnd().replace(/}$/, ", roomDefaults: {automatic: false}}\n"));
    preview = await start();
    await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");
    const yesterday = new Date();
    yesterday.setDate(yesterday.getDate() - 1);
    yesterday.setHours(12, 0, 0, 0);
    await emit("opt-out", "opt-out-1", "遵循全局关闭设置", { msgtime: yesterday.getTime() });
    assert.equal((await room("opt-out")).settings.automatic, false);
    assert.equal((await room("orders")).settings.automatic, false);
    await configure("orders", { automatic: true });
    await stop();
    preview = await start();
    assert.equal((await room("orders")).settings.automatic, true);
    assert.equal((await room("opt-out")).settings.automatic, false);
    check("explicit global opt-out applies to inherited settings while an explicit Room opt-in survives restart");
    const gwAddr = (await rpc("State")).gateway.addr;
    const mcpToken = fs.readFileSync(path.join(home, "mcp-token"), "utf8").trim();
    const mcpCall = async (name, args) => {
      const initRes = await fetch(`http://${gwAddr}/mcp`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Accept: "application/json, text/event-stream",
          Authorization: `Bearer ${mcpToken}`,
        },
        body: JSON.stringify({
          jsonrpc: "2.0",
          id: 1,
          method: "initialize",
          params: { protocolVersion: "2025-03-26", capabilities: {}, clientInfo: { name: "e2e", version: "1.0" } },
        }),
      });
      const sid = initRes.headers.get("mcp-session-id");
      const res = await fetch(`http://${gwAddr}/mcp`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Accept: "application/json, text/event-stream",
          Authorization: `Bearer ${mcpToken}`,
          ...(sid ? { "Mcp-Session-Id": sid } : {}),
        },
        body: JSON.stringify({
          jsonrpc: "2.0",
          id: 2,
          method: "tools/call",
          params: { name, arguments: args },
        }),
      });
      assert.equal(res.status, 200);
      const response = await res.json();
      assert(!response.error && !response.result.isError, JSON.stringify(response));
      return response.result.structuredContent ?? JSON.parse(response.result.content[0].text);
    };
    const ordersRoom = await room("orders");
    const noticeRoom = await room("notice");
    const namedRooms = await mcpCall("rooms_list", { query: "订单协作群" });
    assert.equal(namedRooms.items.find((room) => room.id === ordersRoom.id)?.name, ordersRoom.displayName);
    await mcpCall("schedules_set", {
      room_id: ordersRoom.id,
      id: "hourly-reminder",
      schedule: {
        name: "整点提醒",
        prompt: "定时提醒（白天每 3 小时一次）：提醒大家活动一下。",
        cron: "0 8,11,14,17,20 * * *",
        timezone: "Asia/Shanghai",
        enabled: true,
      },
    });
    await mcpCall("schedules_set", {
      room_id: noticeRoom.id,
      id: "daily-report",
      schedule: {
        name: "日报提醒",
        prompt: "提醒整理今日进展。",
        cron: "0 18 * * *",
        timezone: "Asia/Shanghai",
        enabled: true,
      },
    });
    await page.setViewportSize({ width: 1180, height: 800 });
    await page.goto(preview, { waitUntil: "domcontentloaded" });
    await page.locator("#overview").waitFor();
    await page.locator("#nav-messages").click();
    await wait(async () => (await page.locator("#room-schedules-entry").innerText()).includes("2"));
    await openRoom(ordersRoom.id);
    await wait(async () => (await page.locator("#room-schedules").innerText()).includes("整点提醒"));
    await page.locator("#room-schedules").scrollIntoViewIfNeeded();
    await screenshot("room-schedules");
    await page.locator("#room-schedules-entry").click();
    await wait(async () => {
      const text = await page.locator(".room-main").innerText();
      return text.includes("整点提醒") && text.includes("日报提醒") && text.includes("Room 未开启自动处理，到点将跳过。");
    });
    const scheduleRoom = (id) => page.locator(`[data-schedule-id="${id}"] .room-schedule-room`);
    assert.equal(await scheduleRoom("hourly-reminder").innerText(), `${ordersRoom.displayName} · 验收渠道`);
    assert.equal(await scheduleRoom("daily-report").innerText(), `${noticeRoom.displayName} · 验收渠道`);
    check("Room sidebar, heading, schedules and MCP share the channel display name with a conversation ID fallback");
    await screenshot("schedules-overview");
    await page.locator('.room-schedule-item[data-schedule-id="hourly-reminder"] input[type="checkbox"]').click();
    await wait(async () => (await rpc("ListSchedules")).find((s) => s.id === "hourly-reminder")?.schedule.enabled === false);
    await page.locator('.room-schedule-item[data-schedule-id="daily-report"] .room-schedule-room').click();
    await wait(async () => (await page.locator("#messages-page").getByRole("heading", { level: 1 }).innerText()).includes("notice"));
    await page.locator("#room-schedules-entry").click();
    await page.locator('.room-schedule-item[data-schedule-id="daily-report"] .icon-btn').click();
    await page.locator("#dialog footer button").last().click();
    await wait(async () => (await rpc("ListSchedules")).length === 1);
    check("Room settings and Messages overview display, toggle, navigate and delete schedules");
    await checkChannelFilter();
    assert.deepEqual(report.pageErrors, []);
    report.passed = true;
  } catch (e) {
    report.error = e.stack;
    if (page) {
      report.failureBody = await page
        .locator("body")
        .innerText()
        .catch(() => "");
      await screenshot("failure").catch(() => {});
    }
    throw e;
  } finally {
    if (browser) await browser.close();
    await stop();
    await Promise.all(registries.map((registry) => registry.close()));
    fs.writeFileSync(
      path.join(root, "report.json"),
      JSON.stringify(report, null, 2),
      { mode: 0o600 },
    );
    console.log(
      JSON.stringify({
        passed: report.passed,
        checks: report.checks.length,
        root,
      }),
    );
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});

async function checkChannelFilter() {
  const team = "fixture.team";
  const bot = "fixture.alerts";
  await installChannel(team, "团队聊天");
  await installChannel(bot, "构建通知");
  const now = Date.now();
  await emit("build", "build-1", "构建完成", { msgtime: now - 60000 }, bot);
  await emit("team-orders", "team-1", "确认发货时间", { msgtime: now - 120000 }, team);
  await sendFixture(home, team, {
    presentation: { roomid: "team-orders", name: "订单协作群", kind: "group" },
  });
  await emit("notice", "notice-2", "发布公告", { msgtime: now });
  await page.locator("#nav-overview").click();
  await page.locator("#nav-messages").click();
  const rows = page.locator(".room-item");
  const previews = () => rows.locator(".room-summary").allTextContents();
  const toggle = page.locator("#room-channel-filter");
  const option = (id) => page.locator(`[role=menuitemcheckbox][data-channel="${id}"]`);
  await wait(async () => await rows.count() === 5);
  assert.deepEqual((await previews()).slice(0, 3), ["发布公告", "构建完成", "确认发货时间"]);
  assert.equal(await rows.nth(3).locator("time").innerText(), "昨天");
  assert.match(await rows.last().locator("time").innerText(), /^\d{2}\/\d{2}$/);
  await rows.first().click();
  await toggle.click();
  await option(team).click();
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
  await search.fill("订单协作群");
  assert.equal(await rows.count(), 2);
  await toggle.click();
  await option(channel).click();
  assert.equal(await rows.count(), 1);
  await option(team).click();
  assert.equal(await toggle.innerText(), "全部渠道");
  await option(bot).click();
  await page.keyboard.press("Escape");
  assert.equal(await rows.count(), 0);
  await page.locator(".room-empty-list .link").click();
  assert.equal(await rows.count(), 2);
  assert.equal(await search.inputValue(), "订单协作群");
  await search.press("Escape");
  await toggle.click();
  await option(team).click();
  await option("").click();
  assert.equal(await rows.count(), 5);
  await toggle.click();
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Space");
  assert.equal(await page.locator('[role=menuitemcheckbox][aria-checked=true]').count(), 1);
  assert.notEqual(await toggle.innerText(), "全部渠道");
  await page.locator("#room-channel-clear").click();
  assert.equal(await rows.count(), 5);
  await screenshot("room-all-channels");
  check("Three channels merge by message time, preserve the open Room on updates, and support multi-select, Room search and reset");
}
