const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const { freePort, launchBrowser } = require("./lib/harness.cjs");
const { createMCPClient } = require("./lib/mocks.cjs");
const { sendFixture } = require("./fixtures/channel-control.cjs");
const { createRegistry } = require("./fixtures/channel-registry.cjs");
const { roomScenario, rows } = require("./fixtures/room.cjs");

const { root, home, report, check, channel, start, stop, rpc, wait, list, room, configure, tasks, completed, sent } = roomScenario("room-relay", {
  coverage: "Real Bun NPM installation, stdio channel protocol, Room storage/dispatch, authenticated HTTP MCP messages_relay_direct, cross-room media pull, Codex thread reuse and headless UI.",
});

const directConv = "S:bot-1_user-alice";
const groupConv = "R:group-1";
const mediaRequestsFile = path.join(root, "media-requests.jsonl");
const gifBytes = Buffer.from("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;", "binary");
const gifMD5 = crypto.createHash("md5").update(gifBytes).digest("hex");

let registry, portNum, browser, page;

async function tool(name, args = {}, headers = {}) {
  const token = fs.readFileSync(path.join(home, "mcp-token"), "utf8").trim();
  const mcp = createMCPClient(portNum, token);
  const res = await mcp.rpc("tools/call", { name, arguments: args }, { headers });
  assert.equal(res.status, 200, JSON.stringify(res));
  return res.json;
}

const payload = (r) => {
  assert(!r.error && !r.result?.isError, JSON.stringify(r));
  return r.result?.structuredContent || JSON.parse(r.result.content[0].text);
};
const trace = () => rows(path.join(root, "codex-trace.jsonl"));
const turnInput = (frame) => JSON.parse(frame.params.input[0].text);

(async () => {
  try {
    require("./fixtures/room-provider.cjs").seedRoomProvider(home);
    portNum = await freePort();
    const codex = require("./fixtures/codex-launcher.cjs").installCodex(root);
    fs.writeFileSync(path.join(home, "aicat.yaml"), JSON.stringify({
      ui: { language: "zh-Hans", theme: "light" },
      gateway: { addr: "127.0.0.1:" + portNum },
      systemProxy: { enabled: false },
      extensions: { traffic: { enabled: false } },
      messageExecution: { codexBinary: codex },
    }));
    fs.writeFileSync(path.join(root, "os-state.json"), JSON.stringify({ services: [], trusted: true, recordProxyWrites: true }));

    const channelScript = `
      import { fixtureChannel } from './channel-control.cjs';
      import fs from 'node:fs';
      import path from 'node:path';
      const gifData = Buffer.from(${JSON.stringify(gifBytes.toString("base64"))}, 'base64');
      const gifMD5 = ${JSON.stringify(gifMD5)};
      const mediaLog = ${JSON.stringify(mediaRequestsFile)};
      export function createChannel(api) {
        return fixtureChannel(api, {
          open() { return { opened: true }; },
          close() {},
          async receive(q) {
            if (q?.presentation) await api.updateRoom(q.presentation);
            if (q?.message) await api.publish([q.message]);
            return {};
          },
          async getMedia(req) {
            fs.appendFileSync(mediaLog, JSON.stringify(req) + '\\n');
            if (req.media_id === 'emo-gif-99' && req.roomid === ${JSON.stringify(groupConv)} && req.msgtype === 'emotion') {
              fs.writeFileSync(path.join(req.directory, 'funny.gif'), gifData);
              return { path: 'funny.gif', md5sum: gifMD5 };
            }
            return null;
          },
          send(e) {
            fs.appendFileSync(path.join(api.stateDirectory, 'sent.jsonl'), JSON.stringify(e) + '\\n');
            return { confirmation: 'fixture_platform', chatId: e.data.roomid };
          },
        });
      }
    `;

    registry = await createRegistry(root, {
      name: "@fixture/room-channel", version: "1.0.0", type: "module",
      aicat: {
        api: 3, id: channel, entry: "index.mjs",
        identityFields: ["account"], selfField: "account",
        fields: [{ key: "account", type: "string", required: true, label: "账号" }],
        capabilities: { send: true, getMedia: { roomContext: true } },
        room: { trigger: { chat: { enabled: true } } },
      },
    }, channelScript, { control: true });

    const preview = await start();
    await rpc("InstallChannelPackage", {
      id: channel, name: "接力渠道夹具", package: "@fixture/room-channel", version: "1.0.0",
      format: "aicat", registry: registry.url, publisher: "fixture", summary: "群聊私聊接力验收",
    });
    await rpc("ConfigureMessageChannel", channel, { accountId: "", secret: "", values: { account: "bot-1" } });
    await rpc("SetExtensionEnabled", channel, true);
    await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");

    await sendFixture(home, channel, {
      presentation: {
        roomid: directConv, name: "Alice", avatar: "", kind: "direct",
        members: { "bot-1": { name: "虾虾", avatar: "" }, "user-alice": { name: "Alice", avatar: "" } },
      },
    });
    await sendFixture(home, channel, {
      presentation: {
        roomid: groupConv, name: "测试群", avatar: "", kind: "group",
        members: {
          "bot-1": { name: "虾虾", avatar: "" },
          "user-alice": { name: "Alice", avatar: "" },
          "user-bob": { name: "Bob", avatar: "" },
          "user-stranger": { name: "Stranger", avatar: "" },
        },
      },
    });

    await sendFixture(home, channel, {
      message: {
        roomid: directConv, room_type: "direct", msgid: "d-seed-1", from: "user-alice",
        sender_identity: { authority: "corp-1", subject: "alice" },
        msgtype: "text", msgtime: Date.now(), text: { content: "你好" },
      },
    });
    await sendFixture(home, channel, {
      message: {
        roomid: groupConv, room_type: "group", msgid: "g-gif-1", from: "user-bob",
        msgtype: "emotion", msgtime: Date.now(), emotion: { media_id: "emo-gif-99", type: 2 },
      },
    });

    const directRoom = await room(directConv);
    const groupRoom = await room(groupConv);
    await configure(directConv, { automatic: true, model: "fixture/room-a" });
    await configure(groupConv, { automatic: true, model: "fixture/room-b" });

    await sendFixture(home, channel, {
      message: {
        roomid: directConv, room_type: "direct", msgid: "d-warm-1", from: "user-alice",
        sender_identity: { authority: "corp-1", subject: "alice" },
        msgtype: "text", msgtime: Date.now(), text: { content: "先热身一下" },
      },
    });
    await wait(() => completed(directConv, "d-warm-1"));
    const warmTurn = trace().find((f) => f.method === "turn/start" && f.params.clientUserMessageId === "d-warm-1");
    assert(warmTurn, "expected warm direct turn");
    const directThreadID = warmTurn.params.threadId;

    await sendFixture(home, channel, {
      message: {
        roomid: groupConv, room_type: "group", msgid: "g-req-1", from: "user-alice",
        sender_identity: { authority: "corp-1", subject: "alice" },
        reply_to: "g-gif-1", mention_status: "parsed", mention_ids: ["bot-1"],
        msgtype: "text", msgtime: Date.now(), text: { content: "@虾虾 这个动图帮我加入个人收藏" },
      },
    });
    await wait(() => completed(groupConv, "g-req-1"));
    const groupStart = trace().find((f) => f.method === "thread/start" && f.params.cwd.endsWith(groupRoom.id));
    assert(groupStart, "expected group thread start");
    assert(!groupStart.params.config?.["mcp_servers.aicat.http_headers.X-Aicat-Peer"]);
    assert(!groupStart.params.config?.["mcp_servers.aicat.http_headers.X-Aicat-Peer-Identity"]);
    check("group message with sender_identity keeps personal MCP headers empty in group room");

    const groupHeaders = {
      "X-Aicat-Room": groupRoom.id,
      "X-Aicat-Channel": groupRoom.channel,
      "X-Aicat-Scope": groupRoom.source,
    };
    const relayRes = payload(await tool("messages_relay_direct", {
      source_message_id: "g-req-1",
      message: "用户请求在个人空间处理群内引用的动图",
    }, groupHeaders));
    assert.equal(relayRes.status, "relayed");
    assert(relayRes.relay_id && relayRes.relay_id.startsWith("relay-"));
    assert(!Object.hasOwn(relayRes, "target_room_id"));
    assert(!fs.existsSync(path.join(home, "rooms", directRoom.id, "room.json")));
    assert(!fs.existsSync(path.join(home, "rooms", directRoom.id, "presentation.json")));

    const listedFromGroup = payload(await tool("rooms_list", {}, groupHeaders)).items;
    const directListed = listedFromGroup.find((r) => r.id === directRoom.id);
    const groupListed = listedFromGroup.find((r) => r.id === groupRoom.id);
    assert(directListed && !directListed.lastMessage, "rooms_list from group must omit other room lastMessage");
    assert(groupListed && groupListed.lastMessage, "rooms_list keeps current room lastMessage");
    check("messages_relay_direct relays via rooms.db and rooms_list hides other rooms' lastMessage");

    await wait(() => completed(directConv, relayRes.relay_id));
    const relayTurn = trace().find((f) => f.method === "turn/start" && f.params.clientUserMessageId === relayRes.relay_id);
    assert(relayTurn, "expected direct turn for relayed message");
    assert.equal(relayTurn.params.threadId, directThreadID, "relayed message must reuse the existing direct thread");
    const directStart = trace().find((f) => f.method === "thread/start" && f.params.cwd.endsWith(directRoom.id));
    assert.equal(directStart.params.config["mcp_servers.aicat.http_headers.X-Aicat-Peer"], "user-alice");
    assert.equal(directStart.params.config["mcp_servers.aicat.http_headers.X-Aicat-Peer-Identity"], "corp-1/alice");
    const relayInput = turnInput(relayTurn).trigger_messages[0];
    assert.equal(relayInput.from, "aicat://relay");
    assert.equal(relayInput.sender_kind, "relay");
    assert.deepEqual(relayInput.sender_identity, { authority: "corp-1", subject: "alice" });
    assert.equal(relayInput.relay.source_message_id, "g-req-1");
    assert.deepEqual(relayInput.relay.messages.map((m) => m.msgid), ["g-gif-1", "g-req-1"]);
    assert(!Object.hasOwn(relayInput.relay, "source_room_id"));
    assert(!Object.hasOwn(relayInput.relay, "source_conversation"));
    assert(!Object.hasOwn(relayInput.relay, "source_room_name"));
    assert(!Object.hasOwn(relayInput, "text"));
    assert(!Object.hasOwn(relayInput, "summary"));
    assert(sent().some((x) => x.data.roomid === directConv && x.data.text.content.includes(relayRes.relay_id)));
    check("direct room reuses thread with verified personal headers and receives sanitized relay context");

    const mediaRes = payload(await tool("messages_get_media", {
      room_id: directRoom.id,
      media_id: "emo-gif-99",
    }, {
      "X-Aicat-Room": directRoom.id,
      "X-Aicat-Channel": directRoom.channel,
      "X-Aicat-Scope": directRoom.source,
    }));
    assert.equal(mediaRes.status, "available");
    assert.equal(mediaRes.filename, "funny.gif");
    const directFile = path.join(home, "rooms", directRoom.id, mediaRes.path);
    assert(fs.existsSync(directFile) && fs.readFileSync(directFile).equals(gifBytes));
    const mediaCalls = rows(mediaRequestsFile);
    assert.equal(mediaCalls.length, 1);
    assert.equal(mediaCalls[0].roomid, groupConv);
    check("direct room transparently pulls relayed group GIF media into direct workspace");

    await sendFixture(home, channel, {
      message: {
        roomid: groupConv, room_type: "group", msgid: "g-stranger-1", from: "user-stranger",
        msgtype: "text", msgtime: Date.now(), text: { content: "@虾虾 帮我查一下" },
      },
    });
    const beforeCount = (await list()).length;
    const noRoomRes = payload(await tool("messages_relay_direct", {
      source_message_id: "g-stranger-1",
    }, groupHeaders));
    assert.equal(noRoomRes.status, "no_direct_room");
    assert.equal((await list()).length, beforeCount);
    check("requester without existing direct room gets no_direct_room without creating a room");

    const fromDirectRes = await tool("messages_relay_direct", {
      source_message_id: "d-warm-1",
    }, {
      "X-Aicat-Room": directRoom.id,
      "X-Aicat-Channel": directRoom.channel,
      "X-Aicat-Scope": directRoom.source,
    });
    assert(fromDirectRes.result?.isError, "relay from direct room must be rejected");
    check("relay from direct room is rejected");

    browser = await launchBrowser();
    page = await browser.newPage({ viewport: { width: 1280, height: 960 } });
    const pageErrors = [];
    page.on("pageerror", (e) => pageErrors.push(e.message));
    await page.goto(preview);
    await page.waitForFunction(() => !!window.desktop?.state());
    await page.locator("#nav-messages").click();
    await page.locator(`[data-room-id="${directRoom.id}"]`).click();
    await page.getByText("内部转交").first().waitFor();
    await page.locator(".msg-row", { hasText: "内部转交" }).first().click();
    await page.getByText("来源会话").waitFor();
    await page.getByText("g-req-1").waitFor();
    await page.screenshot({ path: path.join(root, "relay-direct-ui.png"), fullPage: true });
    assert.equal(pageErrors.length, 0, JSON.stringify(pageErrors));
    check("headless UI renders internal relay badge and source details cleanly");

    report.passed = true;
  } catch (e) {
    report.error = e.stack;
    if (page) {
      await page.screenshot({ path: path.join(root, "failure.png"), fullPage: true }).catch(() => {});
    }
    throw e;
  } finally {
    await stop();
    if (browser) await browser.close();
    await registry?.close();
    fs.writeFileSync(path.join(root, "report.json"), JSON.stringify(report, null, 2), { mode: 0o600 });
    console.log(JSON.stringify({ passed: report.passed, checks: report.checks.length, root }));
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
