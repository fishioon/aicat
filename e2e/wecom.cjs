const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { spawn, execFileSync } = require("node:child_process");
const { WebSocketServer } = require("ws");
const { freePort, launchBrowser, startDesktop, stopDesktop, waitForPreview, desktopRPC, wait: poll, sleep: pause, sha256 } = require("./lib/harness.cjs");
const { createMCPClient } = require("./lib/mocks.cjs");

const wait = (fn, ms = 20000) => poll(fn, ms);
const alive = (pid) => { if (!Number.isInteger(pid) || pid <= 0) return false; try { process.kill(pid, 0); return true; } catch { return false; } };
const sub = process.argv[4] || "";
const agentScenario = sub === "agent", gifScenario = sub === "gif";
const sourceBinary = path.resolve(process.argv[2] || "bin/aicat-e2e");
const root = path.resolve(process.argv[3] || "build/wecom-e2e-" + new Date().toISOString().replace(/[:.]/g, "-"));
fs.mkdirSync(root, { recursive: true });
const bundle = path.join(root, "aicat.app", "Contents");
fs.mkdirSync(path.join(bundle, "MacOS"), { recursive: true });
fs.mkdirSync(path.join(bundle, "Resources"), { recursive: true });
const binary = path.join(bundle, "MacOS", "aicat");
fs.copyFileSync(sourceBinary, binary); fs.chmodSync(binary, 0o755);
fs.writeFileSync(path.join(bundle, "Info.plist"), fs.readFileSync("packaging/darwin/Info.plist", "utf8").replaceAll("@VERSION@", "0.1.0").replace("ai.netcat.aicat", "ai.netcat.aicat.e2e.wecom"));
fs.cpSync(path.join(path.dirname(sourceBinary), "channel-host"), path.join(bundle, "Resources", "channel-host"), { recursive: true, dereference: true });
const home = path.join(root, "home"); fs.mkdirSync(home, { recursive: true, mode: 0o700 });
const secret = "synthetic-secret-private-e2e";
const packagedRuntime = path.join(bundle, "Resources/channel-host");
const pluginPath = path.join(home, "extensions/wecom/2026.10.30/node_modules/@wecom/wecom-openclaw-plugin");
const sdkPath = path.join(home, "extensions/wecom/2026.10.30/node_modules/@wecom/aibot-node-sdk");
const report = { passed: false, checks: [], pids: [], binarySHA256: sha256(binary), command: process.argv, runtime: { manifest: JSON.parse(fs.readFileSync(path.join(packagedRuntime, "manifest.json"))), bunSHA256: sha256(path.join(packagedRuntime, "bun")) } };
const check = (name) => report.checks.push(name);

function treeDigest(dir) {
  const hash = crypto.createHash("sha256");
  const visit = (rel) => {
    for (const name of fs.readdirSync(path.join(dir, rel)).sort()) {
      const entry = path.join(rel, name), full = path.join(dir, entry);
      if (fs.statSync(full).isDirectory()) visit(entry);
      else { hash.update(entry); hash.update(fs.readFileSync(full)); }
    }
  };
  visit(""); return hash.digest("hex");
}

const frames = [], deliveries = [], sockets = new Set(), errors = [];
let rejectAuthentication = false, hold = false, holdAt = Infinity, proc, browser, page, rpc, gifDownloads = 0;
const gifBytes = Buffer.from("R0lGODlhBAADAAAAACH/C05FVFNDQVBFMi4wAwEAAAAh+QQACAAAACwAAAAABAADAID/AAAAAP8CA4SPVgAh+QQADAAAACwAAAAABAADAID/AAAAAP8CA4yPVgA7", "base64");
const gifKey = Buffer.alloc(32, 7);

const server = http.createServer((req, res) => {
  if (req.url === "/two-frames.gif") {
    gifDownloads++;
    const pad = 32 - (gifBytes.length % 32);
    const cipher = crypto.createCipheriv("aes-256-cbc", gifKey, gifKey.subarray(0, 16));
    cipher.setAutoPadding(false);
    const data = Buffer.concat([cipher.update(Buffer.concat([gifBytes, Buffer.alloc(pad, pad)])), cipher.final()]);
    res.writeHead(200, { "Content-Disposition": "attachment; filename=two-frames.gif", "Content-Type": "application/octet-stream" });
    return res.end(data);
  }
  res.writeHead(404); res.end();
});
const wss = new WebSocketServer({ server });
wss.on("connection", (ws) => {
  sockets.add(ws);
  ws.on("close", () => sockets.delete(ws));
  ws.on("message", (raw) => {
    const frame = JSON.parse(raw);
    frames.push(JSON.parse(JSON.stringify(frame).replaceAll(secret, "[redacted]")));
    if (frame.cmd === "aibot_subscribe") {
      assert.equal(frame.body.bot_id, "synthetic-bot"); assert.equal(frame.body.secret, secret);
      if (rejectAuthentication) return ws.send(JSON.stringify({ headers: frame.headers, errcode: 40001, errmsg: "invalid credentials" }));
    }
    if (["aibot_send_msg", "aibot_respond_msg"].includes(frame.cmd)) {
      deliveries.push(frame);
      if (hold || deliveries.length === holdAt) return;
    }
    ws.send(JSON.stringify({ headers: frame.headers, errcode: 0, errmsg: "ok" }));
  });
});

const state = async () => (await rpc("State")).messageChannels.wecom;
const stop = () => stopDesktop(proc, 15000);
async function start() {
  const previewFile = path.join(root, "preview-url");
  fs.rmSync(previewFile, { force: true });
  proc = startDesktop(binary, {
    home, previewFile, osState: path.join(root, "os-state.json"), append: true,
    env: { PATH: "/usr/bin:/bin", AICAT_E2E_WECOM_URL: "ws://127.0.0.1:" + server.address().port },
  });
  report.pids.push(proc.pid);
  const url = await waitForPreview(proc, previewFile, 20000);
  rpc = desktopRPC(url);
  await wait(() => rpc("State"));
  if (!page) {
    page = await browser.newPage({ viewport: { width: 1180, height: 1000 } });
    page.on("pageerror", (e) => errors.push(e.message));
  }
  await page.goto(url); await page.waitForFunction(() => !!window.desktop?.state());
  await page.locator("#nav-extensions").click();
  await page.locator("#extensions-all").click();
  await page.locator("#directory-extension-wecom").click();
}
async function manage() {
  if (!(await page.locator("#feature-wecom").count())) { await page.locator("#nav-extensions").click(); await page.locator("#extension-wecom").click(); }
}
const configure = async () => { await manage(); await page.locator("#wecom-settings").waitFor(); };
const toggle = async () => { await manage(); await page.locator("#feature-wecom").click(); };

function publish(id, user = "alice", type = "text", timestamp, group = "", image = { url: "https://must-not-fetch.invalid/image" }) {
  const body = { msgid: id, create_time: timestamp === undefined ? undefined : Math.floor(timestamp / 1000), chattype: group ? "group" : "single", ...(group ? { chatid: group } : {}), from: { userid: user }, msgtype: type, text: { content: "hello " + id }, image };
  for (const ws of sockets) ws.send(JSON.stringify({ cmd: "aibot_msg_callback", headers: { req_id: "req-" + id }, body }));
}
const event = (id, text = "MCP outgoing") => ({ specversion: "1.0", id, source: "aicat-agent://mcp", type: "org.aicat.message.send.requested.v1", datacontenttype: "application/json", data: { action: "send", roomid: "alice", msgtype: "text", text: { content: text } } });
async function mcp(outgoing, auth = true) {
  const room = (await rpc("ListRooms")).find((v) => v.conversation === outgoing.data.roomid);
  assert(room, "missing MCP target Room");
  const port = Number((await rpc("State")).gateway.addr.split(":").pop());
  const bearer = fs.readFileSync(path.join(home, "mcp-token"), "utf8").trim();
  const client = createMCPClient(port, bearer);
  if (auth) await client.rpc("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "wecom-e2e", version: "1" } });
  const res = await client.tool("messages_send", { target_room_id: room.id, text: outgoing.data.text.content }, { auth, headers: { "MCP-Protocol-Version": "2025-06-18" } });
  if (res.status !== 200) return { httpStatus: res.status };
  assert(!res.json.error, JSON.stringify(res.json));
  return res.json.result;
}
const receipt = (r) => r.structuredContent || JSON.parse(r.content[0].text);
const logs = () => fs.existsSync(path.join(home, "rooms"))
  ? fs.readdirSync(path.join(home, "rooms")).map((dir) => ({
    dir, records: fs.readFileSync(path.join(home, "rooms", dir, "context/messages.log"), "utf8").trim().split("\n").filter(Boolean).map(JSON.parse),
  })) : [];

async function checkGIF(agent = false) {
  publish("incoming-gif", "alice", "image", Date.now(), "", { url: `http://127.0.0.1:${server.address().port}/two-frames.gif`, aeskey: gifKey.toString("base64") });
  const gifRoom = await wait(() => logs().find((l) => l.records.some((r) => r.msgid === "incoming-gif")));
  const gifMsg = gifRoom.records.find((r) => r.msgid === "incoming-gif");
  assert.equal(gifMsg.msgtype, "image"); assert.equal(gifMsg.media_status, "available"); assert.equal(gifDownloads, 1);
  assert.deepEqual(fs.readFileSync(path.join(home, "rooms", gifRoom.dir, "attachments", gifMsg.image.attachment_id)), gifBytes);
  if (agent) { await wait(() => deliveries.length === 1); assert.equal(deliveries[0].body.markdown.content, "已收到 GIF 原件"); }
  else assert.equal(deliveries.length, 0);
  check("GIF decrypted & original bytes preserved" + (agent ? " + Agent reply" : ""));
}

const installAgentFixture = () => require("./fixtures/codex-launcher.cjs").installCodex(root, "codex-agent.cjs", "codex-fixture");

async function runAgent() {
  installAgentFixture();
  const trace = () => fs.existsSync(path.join(root, "codex-trace.jsonl")) ? fs.readFileSync(path.join(root, "codex-trace.jsonl"), "utf8").trim().split("\n").map(JSON.parse) : [];
  const completed = async (id) => (await rpc("ChannelTasks", ["wecom"])).some((t) => t.status === "completed" && t.trigger.msgid === id);
  await toggle(); await wait(async () => (await state()).phase === "connected");
  publish("expired", "alice", "text", Date.now() - 11 * 60 * 1000);
  publish("unsupported", "alice", "image", Date.now());
  await wait(() => logs().flatMap((l) => l.records).length >= 2);
  assert.equal(trace().length, 0);
  publish("seed-bob", "bob", "image", Date.now());
  await wait(async () => (await rpc("ListRooms")).length === 2);
  for (const r of await rpc("ListRooms")) await rpc("UpdateRoomSettings", [r.id, { ...r.settings, automatic: true }]);
  publish("first", "alice", "text", Date.now()); await wait(() => completed("first"));
  publish("start-steer", "alice", "text", Date.now());
  await wait(() => trace().some((x) => x.method === "turn/start" && JSON.stringify(x).includes("start-steer")));
  publish("follow", "alice", "text", Date.now()); publish("other", "bob", "text", Date.now());
  await wait(async () => (await completed("start-steer")) && (await completed("follow")) && (await completed("other")));
  assert(trace().some((x) => x.method === "turn/steer"));
  assert.equal(trace().filter((x) => x.method === "thread/start").length, 2);
  for (const log of logs()) {
    for (const p of ["messages.jsonl", "tasks", "outbound"]) assert(!fs.existsSync(path.join(home, "rooms", log.dir, p)));
    assert(log.records.every((m) => m.msgid && m.msgtype && !m.event && !m.status && !m.self));
  }
  assert(!fs.existsSync(path.join(home, "messages/receipts")));
  const before = deliveries.length;
  await stop(); await start(); await wait(async () => (await state()).phase === "connected");
  assert.deepEqual(await rpc("ChannelTasks", ["wecom"]), []);
  assert.equal(deliveries.length, before);
  publish("after-app-restart", "alice", "text", Date.now()); await wait(() => completed("after-app-restart"));
  assert(trace().some((x) => x.method === "thread/resume"));

  publish("long-response", "alice", "text", Date.now());
  const longBefore = deliveries.length; await wait(() => completed("long-response"));
  assert.equal(deliveries.slice(longBefore).map((x) => x.body.markdown.content).join(""), "长🙂\n".repeat(1200));

  publish("group-seed", "alice", "image", Date.now(), "group-room");
  await wait(async () => (await rpc("ListRooms")).some((r) => r.conversation === "group-room"));
  const groupRoom = (await rpc("ListRooms")).find((r) => r.conversation === "group-room");
  await rpc("UpdateRoomSettings", [groupRoom.id, { ...groupRoom.settings, automatic: true, trigger: { ...groupRoom.settings.trigger, regex: { enabled: true, pattern: ".*" } } }]);
  publish("group-alice", "alice", "text", Date.now(), "group-room"); publish("group-bob", "bob", "text", Date.now(), "group-room");
  await wait(async () => (await completed("group-alice")) && (await completed("group-bob")));
  const groupLog = logs().find((l) => l.dir === groupRoom.id).records;
  assert(groupLog.some((m) => m.from === "alice" && m.room_type === "group") && groupLog.some((m) => m.from === "bob" && m.room_type === "group"));
  assert(deliveries.some((d) => d.body.chatid === "group-room" && d.body.markdown.content.includes("group-alice")));

  publish("hold-agent-disable", "alice", "text", Date.now());
  await wait(async () => (await rpc("ChannelTasks", ["wecom"])).some((t) => t.status === "running" && t.trigger.msgid === "hold-agent-disable"));
  await toggle(); await wait(async () => (await state()).phase === "stopped");
  report.pids.push(...trace().filter((x) => x.method === "spawn").map((x) => x.pid));
  await wait(() => report.pids.filter((pid) => pid !== proc.pid).every((pid) => !alive(pid)));
  assert(!trace().some((x) => x.fixtureError));
  check("agent start/steer, restart resume, long split, group room, disable reap");
}

async function runRecovery() {
  await rpc("SetExtensionEnabled", ["wecom", true]);
  await wait(async () => (await state()).phase === "connected");
  const connectionPID = (await state()).pid;
  const subCount = () => frames.filter((f) => f.cmd === "aibot_subscribe").length;
  const subscribedBefore = subCount();
  const guardResult = await new Promise((resolve, reject) => {
    const child = spawn(process.execPath, ["e2e/wecom-live.cjs", path.join(root, "live-guard")], {
      env: { ...process.env, AICAT_LIVE_SOURCE_HOME: home, AICAT_LIVE_BINARY: binary }, stdio: ["ignore", "pipe", "pipe"],
    });
    let output = "";
    child.stdout.on("data", (d) => (output += d)); child.stderr.on("data", (d) => (output += d));
    child.on("error", reject); child.on("exit", (code) => resolve({ code, output }));
  });
  assert.notEqual(guardResult.code, 0);
  assert(guardResult.output.includes("原机器人连接正在运行"), guardResult.output);
  assert.equal((await state()).pid, connectionPID); assert.equal((await state()).phase, "connected");
  assert.equal(subCount(), subscribedBefore);

  const longText = "甲🙂".repeat(1800), before = deliveries.length;
  assert.equal(receipt(await mcp(event("long-mcp", longText))).status, "sent");
  assert.equal(deliveries.slice(before).map((f) => f.body.markdown.content).join(""), longText);
  assert.equal(deliveries.length, before + 4);

  const partialBefore = deliveries.length; holdAt = partialBefore + 2;
  const partial = mcp(event("partial-mcp", "乙🙂".repeat(2200)));
  await wait(() => deliveries.length === holdAt);
  const failedPID = (await state()).pid; report.pids.push(failedPID); process.kill(failedPID, "SIGKILL");
  assert.equal(receipt(await partial).status, "unknown");
  holdAt = Infinity; await wait(async () => (await state()).phase === "connected");
  report.pids.push((await state()).pid);
  assert.equal(deliveries.length, partialBefore + 2);

  await rpc("SetExtensionEnabled", ["wecom", false]);
  const hostFile = path.join(packagedRuntime, "host.mjs"), originalHost = fs.readFileSync(hostFile, "utf8");
  const reg = "if (channel?.id !== 'wecom') throw Error('CHANNEL_REGISTRATION_MISMATCH');";
  const fault = `const startAccount=channel.gateway.startAccount;channel.gateway.startAccount=ctx=>{const m=path.join(root,'fixture-failed-once');if(!fs.existsSync(m)){fs.writeFileSync(m,String(process.pid));return Promise.reject(Error('SYNTHETIC_PLUGIN_FAILURE'));}return startAccount(ctx);};`;
  try {
    fs.writeFileSync(hostFile, originalHost.replace(reg, reg + fault));
    await rpc("SetExtensionEnabled", ["wecom", true]);
    await wait(async () => (await state()).phase === "connected");
    const failed = Number(fs.readFileSync(path.join(home, "state/channel-host/fixture-failed-once")));
    const recovered = (await state()).pid;
    report.pids.push(failed, recovered);
    assert.notEqual(recovered, failed); assert(!alive(failed));
  } finally {
    await rpc("SetExtensionEnabled", ["wecom", false]);
    fs.writeFileSync(hostFile, originalHost);
  }

  await rpc("SetExtensionEnabled", ["wecom", true]);
  await wait(async () => (await state()).phase === "connected");
  for (const ws of sockets) ws.send(JSON.stringify({ cmd: "aibot_event_callback", headers: { req_id: "kicked" }, body: { msgtype: "event", event: { eventtype: "disconnected_event" } } }));
  await wait(async () => (await state()).pid === 0 && (await state()).error === "ACCOUNT_CONNECTED_ELSEWHERE");
  const kickedSub = subCount(); await pause(2000); assert.equal(subCount(), kickedSub);

  await rpc("SetExtensionEnabled", ["wecom", false]);
  rejectAuthentication = true; await rpc("SetExtensionEnabled", ["wecom", true]);
  await wait(async () => (await state()).pid === 0 && (await state()).error === "AUTHENTICATION_FAILED", 65000);
  const refusedSub = subCount(); await pause(2000); assert.equal(subCount(), refusedSub);
  rejectAuthentication = false; await rpc("SetExtensionEnabled", ["wecom", false]);
  check("live guard, segment split, partial kill, plugin failure restart, kick & auth exhaustion");
}

(async () => {
  try {
    await new Promise((r) => server.listen(0, "127.0.0.1", r));
    require("./fixtures/room-provider.cjs").seedRoomProvider(home);
    const port = await freePort();
    fs.writeFileSync(path.join(home, "aicat.yaml"), `ui:\n  language: zh-Hans\n  theme: light\ngateway:\n  addr: 127.0.0.1:${port}\nroomDefaults:\n  model: fixture/room-a\n  automatic: false\nmessageExecution:\n  codexBinary: ${JSON.stringify(path.join(root, "codex-fixture"))}\nextensions:\n  traffic:\n    enabled: false\n`, { mode: 0o600 });
    fs.writeFileSync(path.join(root, "os-state.json"), JSON.stringify({ trusted: false, proxy: { http: { enabled: false }, https: { enabled: false } } }));
    browser = await launchBrowser();
    await start();
    assert.equal((await state()).pid, 0); assert.equal(sockets.size, 0); assert.equal(frames.length, 0);
    assert(!fs.existsSync(path.join(home, "state/channel-host")));
    await page.screenshot({ path: path.join(root, "wecom-off.png") });
    assert(!fs.existsSync(path.join(packagedRuntime, "node_modules")));
    assert.equal((await rpc("State")).extensions.find((x) => x.id === "wecom").installed, false);
    await assert.rejects(() => rpc("SetExtensionEnabled", ["wecom", true]));
    await page.locator("#extension-install").click();
    await wait(async () => (await rpc("State")).extensions.find((x) => x.id === "wecom").installed, 180000);
    assert.equal(sockets.size, 0);
    report.runtime.pluginBefore = treeDigest(pluginPath); report.runtime.sdkBefore = treeDigest(sdkPath);
    await page.locator("#feature-wecom").waitFor();
    assert.equal(await page.locator("#feature-wecom").isDisabled(), true);

    await page.locator("#wecom-config").waitFor();
    await page.locator("#extension-codex").click(); await page.locator("#history-back").click();
    await page.locator('.extension-detail[data-extension="wecom"]').waitFor();
    await configure();
    assert.equal(await page.locator("#nav-extensions").getAttribute("aria-current"), "page");
    assert.equal(await page.locator("#extension-wecom").getAttribute("aria-current"), "true");
    await page.locator("#nav-settings").click(); await page.locator("#settings-general").waitFor();
    assert.equal(await page.locator("#settings-extensions").count(), 0);
    await page.locator("#history-back").click(); await page.locator("#wecom-settings").waitFor();
    await page.screenshot({ path: path.join(root, "wecom-settings.png") });
    check("install, extension settings and navigation history");

    rejectAuthentication = true;
    await assert.rejects(() => rpc("ConfigureMessageChannel", ["wecom", { accountId: "synthetic-bot", secret }]));
    assert.equal((await state()).validated, false);
    await assert.rejects(() => rpc("SetExtensionEnabled", ["wecom", true]));
    await wait(() => sockets.size === 0); assert.equal(deliveries.length, 0);
    rejectAuthentication = false;
    await page.locator("#wecom-bot-id").fill("synthetic-bot");
    await page.locator("#wecom-secret").fill(secret);
    await page.locator("#wecom-save").click();
    await wait(async () => (await state()).validated);
    await wait(async () => (await state()).phase === "connected");
    await page.locator("#wecom-config").waitFor({state:"detached"});
    await page.locator("#wecom-status").waitFor();
    assert.match(await page.locator("#wecom-status").innerText(), /synthetic-bot/);
    await toggle();
    await wait(async () => (await state()).phase === "stopped");
    await page.locator("#wecom-secret").waitFor();
    assert.equal(await page.locator("#wecom-secret").inputValue(), "");
    assert.equal(fs.statSync(path.join(home, "credentials/wecom.json")).mode & 0o777, 0o600);
    assert(!JSON.stringify(await rpc("State")).includes(secret));
    assert(!fs.readFileSync(path.join(home, "aicat.yaml"), "utf8").includes(secret));
    await wait(() => sockets.size === 0);
    assert.equal(await page.locator("#wecom-agent-enabled,#wecom-agent-binary,#wecom-agent-save").count(), 0);
    check("auth validation & private credentials");

    if (agentScenario) {
      await runAgent();
    } else if (gifScenario) {
      installAgentFixture(); await toggle(); await wait(async () => (await state()).phase === "connected");
      report.pids.push((await state()).pid);
      publish("gif-room-seed");
      const room = await wait(async () => (await rpc("ListRooms")).find((i) => i.conversation === "alice"));
      await rpc("UpdateRoomSettings", [room.id, { ...room.settings, automatic: true }]);
      await checkGIF(true); await page.screenshot({ path: path.join(root, "wecom-gif.png") });
    } else {
      await toggle(); await wait(async () => (await state()).phase === "connected");
      const pid = (await state()).pid; report.pids.push(pid);
      assert(pid > 0 && sockets.size === 1);
      const cmd = execFileSync("/bin/ps", ["-p", String(pid), "-o", "command="], { encoding: "utf8" });
      assert(cmd.includes(path.join(bundle, "Resources/channel-host/bun")) && !cmd.includes(secret));
      const savedConfig = fs.readFileSync(path.join(home, "aicat.yaml"), "utf8");
      const installedRec = fs.readFileSync(path.join(home, "extensions/wecom/current.json"), "utf8");
      await assert.rejects(rpc("UpdateExtensionConfig", ["wecom", { agent: { enabled: true } }]), /unknown method/);
      await assert.rejects(rpc("UpdateExtension", ["wecom"]));
      await assert.rejects(rpc("UninstallExtension", ["wecom"]));
      assert.equal(fs.readFileSync(path.join(home, "aicat.yaml"), "utf8"), savedConfig);
      assert.equal(fs.readFileSync(path.join(home, "extensions/wecom/current.json"), "utf8"), installedRec);
      assert.equal((await state()).pid, pid);
      assert(!JSON.stringify(await rpc("ReadExtensionConfig", ["wecom"])).includes(secret));

      publish("incoming-a1"); publish("incoming-a2"); publish("incoming-b", "bob");
      await wait(() => logs().reduce((n, l) => n + l.records.length, 0) >= 3);
      await pause(1200); assert.equal(deliveries.length, 0);
      const incoming = logs(); assert.equal(incoming.length, 2);
      for (const l of incoming) for (const r of l.records) assert(r.msgtype === "text" && r.account === undefined && r.message === undefined && typeof r.msgtime === "number");
      const pendingFile = path.join(home, "state/channel-host/unconfirmed.json");
      await wait(() => Object.keys(JSON.parse(fs.readFileSync(pendingFile))).length === 0);

      fs.renameSync(path.join(home, "rooms"), path.join(home, "rooms-kept"));
      fs.writeFileSync(path.join(home, "rooms"), "blocked");
      publish("retry-after-log-failure");
      await wait(async () => (await state()).error.includes("Room"));
      await wait(() => Object.keys(JSON.parse(fs.readFileSync(pendingFile))).length === 1);
      process.kill(pid, "SIGKILL");
      await wait(async () => (await state()).phase === "connected" && (await state()).pid > 0 && (await state()).pid !== pid);
      report.pids.push((await state()).pid);
      assert.equal(Object.keys(JSON.parse(fs.readFileSync(pendingFile))).length, 1);
      fs.unlinkSync(path.join(home, "rooms")); fs.renameSync(path.join(home, "rooms-kept"), path.join(home, "rooms"));
      await wait(() => logs().some((l) => l.records.some((r) => r.msgid === "retry-after-log-failure")));
      await wait(() => Object.keys(JSON.parse(fs.readFileSync(pendingFile))).length === 0);

      publish("incoming-image", "alice", "image");
      await wait(() => logs().some((l) => l.records.some((r) => r.msgtype === "unsupported")));
      assert.equal(deliveries.length, 0);
      await checkGIF();

      assert.equal((await mcp(event("unauth"), false)).httpStatus, 401);
      assert.equal(receipt(await mcp(event("mcp-1"))).status, "sent");
      assert.equal(deliveries.length, 1);
      assert.equal(deliveries[0].body.chatid, "alice");
      assert.equal(deliveries[0].body.markdown.content, "MCP outgoing");
      const uncertainPid = (await state()).pid; hold = true;
      const uncertain = mcp(event("mcp-unknown", "uncertain outgoing"));
      await wait(() => deliveries.length === 2);
      process.kill(uncertainPid, "SIGKILL");
      assert.equal(receipt(await uncertain).status, "unknown");
      hold = false;
      await wait(async () => (await state()).phase === "connected" && (await state()).pid > 0 && (await state()).pid !== uncertainPid);
      report.pids.push((await state()).pid); assert.equal(deliveries.length, 2);

      const recoveryPid = (await state()).pid; await stop(); await wait(() => !alive(recoveryPid));
      const compat = path.join(home, "extensions/wecom/2026.10.30/node_modules/openclaw");
      fs.rmSync(compat, { recursive: true, force: true });
      fs.cpSync(path.join(packagedRuntime, "shim"), compat, { recursive: true });
      fs.appendFileSync(path.join(compat, "sdk.mjs"), "\nthrow Error('STALE_SHIM_MUST_NOT_LOAD');\n");
      await start();
      assert.equal(fs.realpathSync(compat), fs.realpathSync(path.join(packagedRuntime, "shim")));
      await wait(async () => (await state()).phase === "connected");
      report.pids.push((await state()).pid); assert.equal(deliveries.length, 2);
      assert(!fs.existsSync(path.join(home, "messages/receipts")));
      publish("after-app-restart");
      await wait(() => logs().some((l) => l.records.some((r) => r.msgid === "after-app-restart")));

      const finalPid = (await state()).pid; await toggle();
      await wait(async () => (await state()).phase === "stopped" && (await state()).pid === 0);
      await wait(() => !alive(finalPid) && sockets.size === 0);
      const before = frames.length; await pause(2200); assert.equal(frames.length, before);
      assert.equal((await mcp(event("disabled"))).isError, true);
      assert(!fs.readFileSync(path.join(root, "app.log"), "utf8").includes(secret));
      assert(!JSON.stringify(logs()).includes(secret));
      assert.deepEqual(errors, []);
      await stop(); await start();
      assert.equal((await state()).pid, 0); assert.equal((await state()).configured, true); assert.equal(sockets.size, 0);
      check("receive/ack/crash recovery, explicit MCP send, shim migration, disable & restart");
      await runRecovery();
    }
    report.runtime.pluginAfter = treeDigest(pluginPath); report.runtime.sdkAfter = treeDigest(sdkPath);
    assert.equal(report.runtime.pluginBefore, report.runtime.pluginAfter);
    assert.equal(report.runtime.sdkBefore, report.runtime.sdkAfter);
    check("official plugin and SDK files unchanged");
    report.passed = true;
  } catch (e) {
    report.error = e.stack;
  } finally {
    if (page && !report.passed) await page.screenshot({ path: path.join(root, "failure.png") }).catch(() => {});
    await browser?.close(); await stop();
    for (const ws of wss.clients) ws.terminate();
    await Promise.race([new Promise((r) => wss.close(r)), pause(2000)]);
    server.closeAllConnections();
    await Promise.race([new Promise((r) => server.close(r)), pause(2000)]);
    await pause(300);
    report.livePids = report.pids.filter(alive);
    if (report.livePids.length) report.passed = false;
    report.errors = errors;
    fs.writeFileSync(path.join(root, "platform-frames.json"), JSON.stringify(frames, null, 2));
    fs.writeFileSync(path.join(root, "report.json"), JSON.stringify(report, null, 2));
    console.log(JSON.stringify({ ...report, artifacts: root }, null, 2));
    process.exitCode = report.passed ? 0 : 1;
  }
})();
