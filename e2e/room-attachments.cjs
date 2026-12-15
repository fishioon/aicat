const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const { execFileSync } = require("node:child_process");
const { freePort, launchBrowser, sha256 } = require("./lib/harness.cjs");
const { createMCPClient } = require("./lib/mocks.cjs");
const { roomDesktop } = require("./preview.cjs");
const { sendFixture } = require("./fixtures/channel-control.cjs");
const { createRegistry } = require("./fixtures/channel-registry.cjs");
const { rows: readJSONL } = require("./fixtures/room.cjs");

const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
const root = path.resolve(process.argv[3] || "build/room-attachments-" + Date.now());
const sub = process.argv[4] || "";
const imageModels = sub === "image-models";
const generateImage = sub === "generate-image" || imageModels;
const sunburst = "gpt-image-2.6-sunburst", flare = "gpt-image-2.6-flare";
const imageCalls = [];
const fixturePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNg+M8AAAICAQB7CYF4AAAAAElFTkSuQmCC";
const realModel = sub === "generate-image" || sub === "real-model";
const backgroundTasks = sub === "background-tasks";
const github = sub === "github";
const githubURL = process.env.AICAT_TEST_GITHUB_URL;
if (github) { assert.match(githubURL, /^http:\/\/127\.0\.0\.1:\d+\/mcp\/assistant$/); assert(process.env.AICAT_TEST_GITHUB_AUTH); }
const upstreamModel = realModel ? process.env.AICAT_TEST_MODEL : "gpt-6.2-sol";
if (realModel && (!upstreamModel || !process.env.AICAT_TEST_PROVIDER_URL || !process.env.AICAT_TEST_PROVIDER_KEY)) {
  throw Error("real-model requires AICAT_TEST_PROVIDER_URL, AICAT_TEST_PROVIDER_KEY and AICAT_TEST_MODEL");
}
const codex = process.env.AICAT_CODEX_BINARY || "codex";
const home = path.join(root, "home");
const channel = github ? "fixture-github" : "fixture.room-attachments";
const roomid = "image-conversation", imageSender = "room-image-sender";
const trace = path.join(root, "codex-input.jsonl"), itemsTrace = path.join(root, "codex-items.jsonl");
const sentLog = path.join(root, "sent.jsonl"), imageFile = path.join(root, "vision-probe.png");
const cachedImageFile = path.join(root, "channel-cached-image.png"), imageRequests = path.join(root, "image-requests.jsonl");
const channelMediaID = "fixture/image:original:1", slowMediaID = "fixture/image:slow";
const eagerFilename = "原图 1.png", lazyFilename = "原图 2.png";
const report = { passed: false, realModel, checks: [], command: process.argv, binarySHA256: sha256(binary) };
const reportFile = path.join(root, "report.json");
const scopeHash = (v) => crypto.createHash("sha256").update(v).digest("hex");
const imageMD5 = (b) => crypto.createHash("md5").update(b).digest("hex");
const { start: startApp, stop: stopApp, rpc } = roomDesktop(binary, root, home, 30000);
let browser, registry, preview, visionCode, detailCode, expectedMD5, phase;
const providerRequests = [], fixtureErrors = [];

async function wait(read, timeout = 30_000) {
  const until = Date.now() + timeout;
  while (Date.now() < until) {
    if (fixtureErrors.length) throw Error(fixtureErrors[0]);
    const res = await read();
    if (res) return res;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw Error("Timed out: " + read);
}
const mark = (d) => { report.checks.push(d); console.log("PASS", d); };

function wrapCodex() {
  const wrapper = path.join(root, "codex-bridge.cjs"), isolated = path.join(root, "codex-home");
  const fixtureEnv = { CODEX_HOME: isolated, OPENAI_API_KEY: "wrong-personal-key", HTTP_PROXY: "http://127.0.0.1:1", HTTPS_PROXY: "http://127.0.0.1:1", ALL_PROXY: "http://127.0.0.1:1", NO_PROXY: "127.0.0.1,localhost" };
  fs.writeFileSync(wrapper, `
const { spawn } = require("node:child_process"), { createInterface } = require("node:readline"), fs = require("node:fs");
const child = spawn(${JSON.stringify(codex)}, process.argv.slice(2), {
  env: { ...process.env, AICAT_TEST_PROVIDER_KEY: undefined, ...${JSON.stringify(sub === "generate-image" ? { CODEX_HOME: isolated } : realModel ? {} : fixtureEnv)} },
  stdio: ["pipe", "pipe", fs.openSync(${JSON.stringify(path.join(root, "codex.log"))}, "a")],
});
createInterface({ input: process.stdin }).on("line", (line) => {
  const req = JSON.parse(line);
  if (req.method === "turn/start" || req.method === "turn/steer") {
    const { clientUserMessageId, threadId, input } = req.params;
    fs.appendFileSync(${JSON.stringify(trace)}, JSON.stringify({ method: req.method, message: clientUserMessageId, threadId, types: input.map((i) => i.type), text: input.filter((i) => i.type === "text").map((i) => i.text) }) + "\\n");
  }
  child.stdin.write(JSON.stringify(req) + "\\n");
}).on("close", () => child.stdin.end());
createInterface({ input: child.stdout }).on("line", (line) => {
  const ev = JSON.parse(line);
  if (ev.method === "item/completed" && ["collabToolCall", "subAgentActivity", "imageView"].includes(ev.params?.item?.type)) {
    fs.appendFileSync(${JSON.stringify(itemsTrace)}, JSON.stringify(ev.params) + "\\n");
  }
  process.stdout.write(line + "\\n");
});
child.on("exit", (c) => process.exit(c ?? 1));
`);
  const q = (v) => "'" + v.replaceAll("'", "'\\''") + "'";
  const entry = path.join(root, "codex");
  fs.writeFileSync(entry, `#!/bin/sh\nexec ${q(process.execPath)} ${q(wrapper)} "$@" -c ${q('history.persistence="none"')} -c analytics.enabled=false -c ${q('web_search="disabled"')}\n`, { mode: 0o700 });
  return { entry, isolated };
}

function imageInputs(v) {
  if (!v || typeof v !== "object") return [];
  if (v.type === "input_image") { const [encoding, bytes] = v.image_url.split(","); return [{ encoding, md5sum: imageMD5(Buffer.from(bytes, "base64")) }]; }
  return Object.values(v).flatMap(imageInputs);
}

function responseTool(tools, name, type = "function") {
  for (const t of tools) {
    if (t.name === name && t.type === type) return { name };
    if (t.type === "namespace" && t.tools.some((i) => i.name === name && i.type === type)) return { name, namespace: t.name };
  }
}

function responseFixture(headers, body, res) {
  const tools = [...(body.tools ?? []), ...body.input.filter((i) => ["additional_tools", "tool_search_output"].includes(i.type)).flatMap((i) => i.tools ?? [])];
  const child = headers["x-openai-subagent"] === "collab_spawn", threadId = headers["x-codex-window-id"]?.split(":")[0];
  const expected = child && phase.childModel ? phase.childModel.split("/").slice(1).join("/") : phase.model ?? upstreamModel;
  assert.equal(body.model, expected);
  const images = imageInputs(body.input);
  const record = { model: body.model, phase: phase.id, child, threadId, parentThreadId: headers["x-codex-parent-thread-id"], images };
  providerRequests.push(record);
  assert(threadId, "missing Codex window identity");
  const rendered = JSON.stringify(body.input), id = "fixture-" + providerRequests.length;
  const md5sum = phase.md5sum ?? expectedMD5, attachment = "attachments/" + md5sum + "/" + (phase.pull ? lazyFilename : eagerFilename);
  const call = (name, args) => {
    const t = responseTool(tools, name);
    if (!t) {
      const searched = body.input.some((i) => i.type === "tool_search_call" && i.arguments?.query === name);
      assert(!searched && tools.some((i) => i.type === "tool_search"), "Unavailable model tool: " + name);
      record.tool = "tool_search:" + name;
      return { type: "tool_search_call", call_id: id, execution: "client", arguments: { query: name } };
    }
    record.tool = name;
    return { type: "function_call", call_id: id, arguments: JSON.stringify(args), ...t };
  };
  const exec = (code) => {
    const t = responseTool(tools, "exec", "custom"); assert(t, "Codex exec unavailable");
    record.tool = "exec"; return { type: "custom_tool_call", call_id: id, input: code, ...t };
  };
  const text = (v) => ({ id, type: "message", role: "assistant", status: "completed", content: [{ type: "output_text", text: v, annotations: [] }] });
  const toolOutput = (cid) => body.input.find((i) => i.type === "function_call_output" && i.call_id === cid)?.output;
  const write = (output) => {
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    for (const ev of [
      { type: "response.created", response: { id } },
      { type: "response.output_item.done", output_index: 0, item: output },
      { type: "response.completed", response: { id, status: "completed", output: [output], usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2 } } },
    ]) res.write(`event: ${ev.type}\ndata: ${JSON.stringify(ev)}\n\n`);
    res.end();
  };
  if (imageModels) {
    if (phase.sent) return write(text("done"));
    phase.sent = true;
    return write(exec(`
      const list = await tools.mcp__aicat__images_models_list({});
      const models = list.structuredContent ?? JSON.parse(list.content[0].text);
      if (models.items.join() !== "${sunburst},${flare}") throw Error("unexpected image models");
      const result = await tools.mcp__aicat__images_generate({prompt: "橘猫", model: ${phase.fast ? "models.items[1]" : "undefined"}});
      const image = result.structuredContent ?? JSON.parse(result.content[0].text);
      text(await tools.mcp__aicat__messages_send({target_room_id: "${phase.roomID}", file: {path: image.path}}));
    `));
  }
  if (phase.background) {
    const out = phase.background.respond({ child, rendered, id, call, exec, text, tools, responseTool, toolOutput }, write);
    if (out) write(out);
    return;
  }
  const reading = `识图结果（${phase.spawnCall}）：${phase.result}`;
  let output;
  if (phase.plainReply) {
    output = !phase.sent ? (phase.sent = true, exec(`text(await tools.mcp__aicat__messages_send(${JSON.stringify({ target_room_id: phase.roomID, text: phase.plainReply })})); `)) : text("delivered");
  } else if (child) {
    assert(phase.spawnCall && phase.result && rendered.includes(attachment));
    assert(!rendered.includes(imageSender));
    if (images.length === 0) {
      assert(!body.input.some((i) => i.type === "custom_tool_call" && i.input.includes("tools.view_image")));
      output = exec(`image(await tools.view_image({path:${JSON.stringify(attachment)}}));`);
    } else {
      assert.deepEqual(images, [{ encoding: "data:image/png;base64", md5sum }]);
      output = text(reading);
    }
  } else {
    assert.equal(images.length, 0); assert(!rendered.includes("data:image/"));
    if (!phase.result) output = text("已收到纯文本。");
    else if (phase.pull && !rendered.includes(attachment)) {
      assert(!body.input.some((i) => i.type === "custom_tool_call" && i.input.includes("mcp__aicat__messages_get_media")));
      output = exec(`text(await tools.mcp__aicat__messages_get_media(${JSON.stringify({ room_id: phase.roomID, media_id: channelMediaID })}));`);
    } else if (!phase.spawnCall) {
      assert(rendered.includes(attachment));
      const st = responseTool(tools, "spawn_agent");
      if (st) { phase.spawnCall = id; phase.v1 = st.namespace === "multi_agent_v1"; }
      const del = { model: phase.childModel, message: `用 view_image 读 ${attachment}。只用文字回答：${phase.question}` };
      output = call("spawn_agent", phase.v1 ? { ...del, fork_context: false } : { ...del, task_name: phase.id.replaceAll("-", "_"), fork_turns: "none" });
    } else if (rendered.includes(reading)) {
      record.receivedReading = true;
      output = phase.pull && !phase.sent
        ? (phase.sent = true, exec(`text(await tools.mcp__aicat__messages_send(${JSON.stringify({ target_room_id: phase.roomID, text: phase.result })}));`))
        : text(phase.result);
    } else {
      const args = { timeout_ms: 10000 };
      if (phase.v1) {
        const m = JSON.stringify(toolOutput(phase.spawnCall) ?? "").match(/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}/);
        assert(m, "spawn_agent did not return child thread ID");
        args.targets = [m[0]];
      }
      output = call("wait_agent", args);
    }
  }
  write(output);
}

async function serveProvider(req, res) {
  if (req.url === "/v1/models") {
    res.setHeader("Content-Type", "application/json");
    const data = [{ id: upstreamModel }, { id: "fixture-second-model" }];
    if (imageModels) data.push({ id: flare }, { id: sunburst });
    return res.end(JSON.stringify({ data }));
  }
  if (imageModels && req.url === "/v1/images/generations") {
    const chunks = []; for await (const c of req) chunks.push(c);
    imageCalls.push(JSON.parse(Buffer.concat(chunks)).model);
    res.setHeader("Content-Type", "application/json");
    return res.end(JSON.stringify({ data: [{ b64_json: fixturePNG }] }));
  }
  if (req.url === "/v1/responses" && !realModel) {
    try {
      const chunks = []; for await (const c of req) chunks.push(c);
      const body = JSON.parse(Buffer.concat(chunks));
      assert.equal(req.headers.authorization, "Bearer fixture-provider-key");
      responseFixture(req.headers, body, res);
    } catch (e) {
      fixtureErrors.push(e.stack);
      res.writeHead(400, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ error: { message: e.message } }));
    }
    return;
  }
  res.writeHead(404); res.end();
}

const emit = (message, bytes) => sendFixture(home, channel, { message, bytes });
const completed = (id) => wait(async () => {
  const t = (await rpc("ChannelTasks", channel)).find((i) => i.trigger.msgid === id);
  if (t && ["failed", "unknown"].includes(t.status)) throw Error(`${t.status}: ${t.error}`);
  return t?.status === "completed" && t;
}, realModel ? 10 * 60_000 : 35_000);

async function main() {
  assert(!fs.existsSync(root), "Use a fresh output directory");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  report.codex = execFileSync(codex, ["--version"], { encoding: "utf8" }).trim();
  registry = await createRegistry(root, {
    name: "@fixture/room-attachments", version: "1.0.0", type: "module",
    aicat: { api: 3, id: channel, entry: "index.mjs", identityFields: ["account"], capabilities: { send: true, sendFile: generateImage }, fields: [{ key: "account", type: "string", required: true, label: "测试账号" }] },
  }, `import { fixtureChannel } from "./channel-control.cjs"; import fs from "node:fs"; import path from "node:path"; import crypto from "node:crypto";
export function createChannel(api) { return fixtureChannel(api, {
  open() { return { opened: true }; }, close() {},
  async receive(q) {
    if (!q?.message) return {};
    if (q.bytes) {
      const f = path.join(api.attachmentDirectory, q.message.image.path);
      fs.writeFileSync(f + ".next", Buffer.from(q.bytes, "base64"), { mode: 0o600 }); fs.renameSync(f + ".next", f);
      await api.publish([q.message]); fs.unlinkSync(f);
    } else await api.publish([q.message]);
    return { acknowledged: true };
  },
  async getMedia(req) {
    if (Object.keys(req).sort().join(",") !== "directory,media_id,msgtype" || req.msgtype !== "image") throw Error("UNEXPECTED_IMAGE_ARGUMENTS");
    fs.appendFileSync(${JSON.stringify(imageRequests)}, JSON.stringify(req.media_id) + "\\n");
    if (req.media_id === ${JSON.stringify(slowMediaID)}) { await Bun.sleep(7000); return null; }
    if (req.media_id !== ${JSON.stringify(channelMediaID)} || !fs.existsSync(${JSON.stringify(cachedImageFile)})) return null;
    const b = fs.readFileSync(${JSON.stringify(cachedImageFile)});
    fs.writeFileSync(path.join(req.directory, ${JSON.stringify(lazyFilename)}), b, { flag: "wx", mode: 0o600 });
    return { path: ${JSON.stringify(lazyFilename)}, md5sum: crypto.createHash("md5").update(b).digest("hex") };
  },
  send(ev) { fs.appendFileSync(${JSON.stringify(sentLog)}, JSON.stringify(ev) + "\\n"); return { chatId: ev.data.roomid, confirmation: "fixture_platform" }; },
}); }`, { control: true, provider: serveProvider });

  const { entry, isolated } = wrapCodex();
  if (!realModel || generateImage) {
    fs.mkdirSync(isolated, { mode: 0o700 });
    fs.writeFileSync(path.join(isolated, "config.toml"), 'model = "gpt-6.2-sol"\nmodel_provider = "fixture"\n[model_providers.fixture]\nname = "Loopback Responses fixture"\nbase_url = "http://127.0.0.1:1/v1"\nwire_api = "responses"\n[features]\ncode_mode = true\n');
  }
  const port = await freePort();
  fs.writeFileSync(path.join(home, "aicat.yaml"), JSON.stringify({
    gateway: { addr: "127.0.0.1:" + port }, systemProxy: { enabled: false }, extensions: { traffic: { enabled: false } },
    messageExecution: { codexBinary: entry, mcpServers: github ? { netcat: { url: githubURL, tokenEnv: "AICAT_TEST_GITHUB_AUTH", roomHeaders: true } } : undefined },
    roomDefaults: { automatic: false },
  }));
  fs.writeFileSync(path.join(root, "os-state.json"), JSON.stringify({ services: [], trusted: true, recordProxyWrites: true }));
  preview = await startApp();
  const providerID = await rpc("SaveProvider", {
    name: generateImage ? "netcat" : "Responses fixture",
    baseUrl: realModel ? process.env.AICAT_TEST_PROVIDER_URL : registry.url + "/v1",
    key: realModel ? process.env.AICAT_TEST_PROVIDER_KEY : "fixture-provider-key",
  });
  const modelID = providerID + "/" + upstreamModel;
  await rpc("InstallChannelPackage", { id: channel, name: "图片渠道夹具", package: "@fixture/room-attachments", version: "1.0.0", format: "aicat", registry: registry.url, publisher: "fixture", summary: "Room 图片附件验收" });
  await rpc("ConfigureMessageChannel", channel, { accountId: "", values: { account: "synthetic-account" } });
  await rpc("SetExtensionEnabled", channel, true);
  await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");
  const seed = { msgid: "room-seed", roomid, room_type: "direct", from: imageSender, msgtype: "text", text: { content: "seed" } };
  await emit(seed);
  const [room] = (await rpc("ListRooms")).filter((i) => i.channel === channel);

  if (generateImage) {
    await rpc("UpdateRoomSettings", room.id, { ...room.settings, model: modelID, automatic: true });
    if (imageModels) {
      for (const fast of [false, true]) {
        phase = { id: fast ? "fast" : "default", roomID: room.id, fast };
        await emit({ ...seed, msgid: phase.id, text: { content: fast ? "请用 Flare 快速画一只橘猫" : "请画一只橘猫" } });
        await completed(phase.id);
        const files = readJSONL(sentLog).filter((ev) => ev.data.msgtype === "file");
        assert.equal(files.length, fast ? 2 : 1);
        const { file, roomid: target } = files.at(-1).data;
        assert.equal(target, roomid);
        assert.equal(path.dirname(file.path), path.join(home, "rooms", room.id));
        assert.equal(fs.readFileSync(file.path, "base64"), fixturePNG);
      }
      assert.deepEqual(imageCalls, [sunburst, flare]);
      Object.assign(report, { imageCalls, passed: true });
      mark("Room image model discovery, default Sunburst and explicit Flare PNG delivery"); return;
    }
    await emit({ ...seed, msgid: "draw", text: { content: "请画一只拿着铅笔的橘猫，把画好的图片发给我。" } });
    const sent = await wait(() => readJSONL(sentLog).find((ev) => ev.data.msgtype === "file"), 300_000);
    const task = await completed("draw");
    const png = sent.data.file.path;
    assert.equal(path.dirname(png), path.join(home, "rooms", room.id));
    assert.equal(sent.data.roomid, roomid);
    assert.equal(fs.readFileSync(png).subarray(0, 8).toString("hex"), "89504e470d0a1a0a");
    fs.copyFileSync(png, path.join(root, "generated.png"));
    Object.assign(report, { task: { id: task.id, status: task.status }, roomID: room.id, imageSHA256: crypto.createHash("sha256").update(fs.readFileSync(png)).digest("hex"), passed: true });
    mark("generate-image PNG sent back to Room"); return;
  }
  if (backgroundTasks || github) {
    await rpc("UpdateRoomSettings", room.id, { ...room.settings, model: modelID, automatic: true });
    const check = github ? require("./fixtures/room-github.cjs").checkGitHub : require("./fixtures/room-background.cjs").checkBackgroundTasks;
    await check({
      roomID: room.id, seed, emit, completed, wait, sent: () => readJSONL(sentLog), setPhase: (v) => { phase = v; }, mark,
      restart: async () => { await stopApp(); preview = await startApp(); await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected"); },
    });
    Object.assign(report, { roomID: room.id, passed: true }); return;
  }

  await rpc("UpdateRoomSettings", room.id, {
    ...room.settings, model: modelID, automatic: true,
    prompt: "这是合成图验收。查看图片时委派无历史的视觉子线程读取原图，主线程根据文字结果通过 messages_send 向当前 Room 回复。数字题只回复被问到的数字。对于要求回复 TEXT_OK 的纯文本，只回复 TEXT_OK。",
  });
  browser = await launchBrowser();
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
  visionCode = String(crypto.randomInt(100000, 1000000));
  detailCode = String(crypto.randomInt(1000, 10000));
  await page.setContent(`<div id="probe" style="position:relative;width:640px;height:320px;display:grid;place-items:center;background:#fff;color:#183b60;font:bold 112px monospace">${visionCode}<span style="position:absolute;bottom:10px;right:12px;font:bold 38px monospace">${detailCode}</span></div>`);
  const image = await page.locator("#probe").screenshot({ path: imageFile });
  expectedMD5 = imageMD5(image);
  phase = { id: "image-probe", question: "只读取中央的大号六位数字。", result: visionCode };
  const message = { ...seed, msgid: phase.id, msgtype: "image", text: { content: phase.question }, image: { path: "incoming.png", filename: eagerFilename, md5sum: expectedMD5 } };
  assert.equal((await emit(message, image.toString("base64"))).acknowledged, true);
  const roomDir = path.join(home, "rooms", room.id), attachmentID = expectedMD5 + "/" + eagerFilename;
  const filename = path.join(roomDir, "attachments", attachmentID);
  const messages = () => readJSONL(path.join(roomDir, "context", "messages.log"));
  const entryLog = messages().find((i) => i.msgid === message.msgid);
  assert.deepEqual([entryLog.image.attachment_id, entryLog.image.filename, entryLog.image.md5sum, entryLog.image.path, entryLog.media_status], [attachmentID, eagerFilename, expectedMD5, undefined, "available"]);
  assert.deepEqual(fs.readFileSync(filename), image);
  assert(!fs.existsSync(path.join(home, "state", channel, scopeHash(channel), "attachments", scopeHash(room.source), message.image.path)));
  for (const bad of [
    message,
    { ...message, msgid: "invalid-attachment", image: { ...message.image, path: "../incoming.png" } },
    { ...message, msgid: "missing-md5", image: { path: "missing-md5.png" } },
    { ...message, msgid: "invalid-filename", image: { ...message.image, filename: "../outside.png" } },
  ]) await assert.rejects(emit(bad));
  assert.equal(messages().filter((i) => i.msgid === message.msgid).length, 1);
  assert(!messages().some((i) => ["invalid-attachment", "missing-md5", "invalid-filename"].includes(i.msgid)));
  assert(!fs.existsSync(path.join(home, "state", channel, "unconfirmed.json")));
  mark("attachment staging, path/md5 validation");

  const suppliedMD5 = "0".repeat(32), opaqueFilename = "原文件 03.dat", opaqueBytes = Buffer.from("opaque fixture contents");
  assert.equal((await emit({ ...message, msgid: "supplied-md5", historical: true, image: { path: opaqueFilename, md5sum: suppliedMD5 } }, opaqueBytes.toString("base64"))).acknowledged, true);
  const suppliedID = messages().find((i) => i.msgid === "supplied-md5").image.attachment_id;
  assert.equal(suppliedID, suppliedMD5 + "/" + opaqueFilename);
  assert.deepEqual(fs.readFileSync(path.join(roomDir, "attachments", suppliedID)), opaqueBytes);

  const task = await completed(message.msgid);
  phase = { id: "plain-text", question: "这是纯文本测试，与图片无关，请只回复 TEXT_OK。" };
  await emit({ ...seed, msgid: phase.id, text: { content: phase.question } }); await completed(phase.id);
  phase = { id: "reread-image", question: "请回看前一张原图，识别右下角的小号四位数字。", result: detailCode, childModel: providerID + "/fixture-second-model" };
  await emit({ ...seed, msgid: phase.id, text: { content: phase.question } }); await completed(phase.id);

  await emit({ ...message, msgid: "same-image", historical: true }, image.toString("base64"));
  assert.equal(messages().find((i) => i.msgid === "same-image").image.attachment_id, attachmentID);
  const occupied = Buffer.from(image); occupied[0] ^= 1; fs.writeFileSync(filename, occupied);
  try {
    await assert.rejects(emit({ ...message, msgid: "occupied-attachment", historical: true }, image.toString("base64")));
    assert.deepEqual(fs.readFileSync(filename), occupied);
    assert(!messages().some((i) => i.msgid === "occupied-attachment"));
  } finally { fs.writeFileSync(filename, image); }

  const starts = readJSONL(trace).filter((i) => i.method === "turn/start");
  assert.deepEqual(starts.map((i) => i.message), ["image-probe", "plain-text", "reread-image"]);
  assert.equal(new Set(starts.map((i) => i.threadId)).size, 1);
  assert(starts.every((i) => JSON.stringify(i.types) === '["text"]'));
  assert(starts[0].text.some((t) => t.includes(`"path":"attachments/${attachmentID}"`) && t.includes(`"filename":"${eagerFilename}"`)));
  assert(starts[0].text.every((t) => !t.includes('"md5sum":')));
  assert(starts.slice(1).every((i) => i.text.every((t) => !t.includes(expectedMD5))));
  if (realModel) {
    const replies = readJSONL(sentLog).map((r) => r.data.text.content);
    assert.deepEqual(replies, [visionCode, "TEXT_OK", detailCode]);
    const views = readJSONL(itemsTrace).filter((ev) => ev.item.type === "imageView");
    assert(views.every((ev) => ev.threadId !== starts[0].threadId && ev.item.path === filename) && new Set(views.map((ev) => ev.threadId)).size === 2);
    report.recognition = { initial: visionCode, reread: detailCode, replies, readers: views.map((ev) => ev.threadId) };
  } else {
    assert(providerRequests.filter((r) => !r.child).every((r) => r.threadId === starts[0].threadId && r.images.length === 0));
    assert(!providerRequests.some((r) => r.child && r.phase === "plain-text"));
    const reads = providerRequests.filter((r) => r.child && r.images.length > 0);
    assert.deepEqual(reads.map((r) => r.phase), ["image-probe", "reread-image"]);
    assert.deepEqual(reads.map((r) => r.model), [upstreamModel, "fixture-second-model"]);
    assert.notEqual(reads[0].threadId, reads[1].threadId);
    assert(reads.every((r) => r.parentThreadId === starts[0].threadId));
    assert.deepEqual(providerRequests.filter((r) => r.receivedReading).map((r) => r.phase), ["image-probe", "reread-image"]);
  }
  phase = { id: "metadata-only-image", question: "这是没有附件的图片元数据测试，请只回复 TEXT_OK。" };
  await emit({ ...message, msgid: phase.id, text: { content: phase.question }, media_status: "metadata_only", image: { md5sum: expectedMD5, filesize: image.length } });
  await completed(phase.id);
  assert.equal(messages().find((i) => i.msgid === phase.id).image.md5sum, expectedMD5);
  const metaTurn = readJSONL(trace).find((i) => i.method === "turn/start" && i.message === phase.id);
  assert(metaTurn.text.some((t) => t.includes(`"image":{"filesize":${image.length}}`)) && metaTurn.text.every((t) => !t.includes('"md5sum":')));
  mark("vision delegation, dedup & metadata-only");

  if (!realModel) {
    await page.locator("#probe").evaluate((el) => { el.style.background = "#eff2f6"; });
    const cached = await page.locator("#probe").screenshot({ path: cachedImageFile });
    const cachedMD5 = imageMD5(cached), cachedName = path.join(roomDir, "attachments", cachedMD5, lazyFilename);
    const bare = { ...message, msgid: "lazy-image", text: { content: "" }, media_status: "metadata_only", image: { media_id: channelMediaID } };
    await emit(bare);
    assert.equal(messages().find((i) => i.msgid === bare.msgid).image.media_id, channelMediaID);
    assert(!fs.existsSync(cachedName)); assert.deepEqual(readJSONL(imageRequests), []);
    for (const [id, question, result] of [["lazy-first-read", "请读取上一张图中央的六位数字。", visionCode], ["lazy-reread", "请复看同一张图右下角的四位数字。", detailCode]]) {
      phase = { id, question, result, pull: true, roomID: room.id, md5sum: cachedMD5 };
      await emit({ ...seed, msgid: id, text: { content: question } }); await completed(id);
      assert.deepEqual(fs.readFileSync(cachedName), cached);
      if (fs.existsSync(cachedImageFile)) fs.unlinkSync(cachedImageFile);
    }
    const lazyTurns = readJSONL(trace).filter((i) => i.method === "turn/start" && i.message.startsWith("lazy-"));
    assert.deepEqual(lazyTurns.map((i) => i.message), ["lazy-first-read", "lazy-reread"]);
    assert(lazyTurns.every((i) => JSON.stringify(i.types) === '["text"]'));
    assert.deepEqual(readJSONL(imageRequests), [channelMediaID]);
    const lazyReads = providerRequests.filter((i) => i.child && i.phase.startsWith("lazy-") && i.images.length > 0);
    assert.deepEqual(lazyReads.map((i) => i.phase), ["lazy-first-read", "lazy-reread"]);
    assert.notEqual(lazyReads[0].threadId, lazyReads[1].threadId);
    assert.deepEqual(readJSONL(sentLog).slice(-2).map((ev) => ev.data.text.content), [visionCode, detailCode]);

    await emit({ ...bare, msgid: "slow-image", historical: true, image: { media_id: slowMediaID } });
    const mcp = createMCPClient(port, fs.readFileSync(path.join(home, "mcp-token"), "utf8").trim());
    const to = await mcp.tool("messages_get_media", { room_id: room.id, media_id: slowMediaID });
    assert.equal(to.status, 200);
    assert.equal(to.json.result?.isError, true, JSON.stringify(to.json));
    assert.match(to.json.result.content[0].text, /context deadline exceeded/);
    assert.deepEqual(readJSONL(imageRequests), [channelMediaID, slowMediaID]);

    assert.deepEqual((await rpc("ListRoomModels", room.id)).map((m) => m.model), [modelID, providerID + "/fixture-second-model"]);
    assert(!fs.existsSync(path.join(isolated, "auth.json")));
    const beforeRestart = JSON.parse(fs.readFileSync(path.join(roomDir, "room.json"))).runtime.threadId;
    await stopApp(); preview = await startApp();
    await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");
    phase = { id: "api-after-restart", roomID: room.id, plainReply: "API_RESTART_OK" };
    await emit({ ...seed, msgid: phase.id, text: { content: "Reply API_RESTART_OK" } }); await completed(phase.id);
    assert.equal(JSON.parse(fs.readFileSync(path.join(roomDir, "room.json"))).runtime.threadId, beforeRestart);
    assert(readJSONL(sentLog).some((ev) => ev.data.text.content === "API_RESTART_OK"));

    const secondSeed = { ...seed, roomid: "second-api-room", msgid: "second-seed" };
    await emit(secondSeed);
    const secondRoom = (await rpc("ListRooms")).find((r) => r.conversation === secondSeed.roomid);
    await rpc("UpdateRoomSettings", secondRoom.id, { ...secondRoom.settings, automatic: true, model: providerID + "/fixture-second-model" });
    phase = { id: "api-second-room", roomID: secondRoom.id, model: "fixture-second-model", plainReply: "SECOND_MODEL_OK" };
    await emit({ ...secondSeed, msgid: phase.id, text: { content: "Reply SECOND_MODEL_OK" } }); await completed(phase.id);
    assert(readJSONL(sentLog).some((ev) => ev.data.roomid === secondSeed.roomid && ev.data.text.content === "SECOND_MODEL_OK"));
    phase = { id: "api-first-room-again", roomID: room.id, plainReply: "FIRST_MODEL_OK" };
    await emit({ ...seed, msgid: phase.id, text: { content: "Reply FIRST_MODEL_OK" } }); await completed(phase.id);
    assert.equal(JSON.parse(fs.readFileSync(path.join(roomDir, "room.json"))).runtime.threadId, beforeRestart);

    await assert.rejects(rpc("UpdateRoomSettings", room.id, { ...(await rpc("ReadRoomByID", room.id)).settings, model: "missing/model" }));
    await rpc("SetProviderModels", providerID, ["fixture-second-model"]);
    const reqCount = providerRequests.length;
    await emit({ ...seed, msgid: "disabled-model", text: { content: "must not call model" } });
    const failed = await wait(async () => (await rpc("ChannelTasks", channel)).find((t) => t.trigger.msgid === "disabled-model" && t.status === "failed"));
    assert.match(failed.error, /模型.*不可用/);
    assert.equal(providerRequests.length, reqCount);
    await rpc("SetProviderModels", providerID, [upstreamModel, "fixture-second-model"]);
    mark("lazy get_media, timeout, restart resume, multi-room models, disabled model refusal");
  }

  await page.goto(preview);
  await page.locator("#nav-messages").click();
  await page.locator(`[data-room-id="${room.id}"]`).click();
  await page.locator("#room-drawer-toggle[aria-expanded=false]").click();
  await page.locator("#room-settings").waitFor();
  await page.locator(`#room-model option[value="${modelID}"]`).waitFor({ state: "attached" });
  await wait(() => page.locator("#room-model").isEnabled());
  assert.equal(await page.locator("#room-agent").inputValue(), "codex");
  await page.screenshot({ path: path.join(root, "room.png"), fullPage: true });
  Object.assign(report, { roomID: room.id, attachment: { id: attachmentID, filename: eagerFilename, md5sum: expectedMD5 }, task: { id: task.id, status: task.status }, passed: true });
}

main().catch((e) => { report.error = e.stack; console.error(e); process.exitCode = 1; }).finally(async () => {
  await browser?.close();
  await stopApp().catch((e) => { report.passed = false; report.error ??= e.stack; process.exitCode = 1; });
  await registry?.close();
  if (!realModel) { report.providerRequests = providerRequests; if (fixtureErrors.length) report.fixtureErrors = fixtureErrors; }
  if (generateImage) fs.rmSync(path.join(home, "providers.json"), { force: true });
  if (fs.existsSync(home)) fs.writeFileSync(reportFile, JSON.stringify(report, null, 2) + "\n", { mode: 0o600 });
  console.log(JSON.stringify({ passed: report.passed, report: reportFile }));
});
