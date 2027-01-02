let key;
const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { execFileSync } = require("node:child_process");
const { codexEnv } = require("./lib/cli-env.cjs");
const { freePort, launchBrowser, sha256 } = require("./lib/harness.cjs");
const { createMCPClient } = require("./lib/mocks.cjs");
const { roomDesktop } = require("./lib/harness.cjs");
const { sendFixture } = require("./fixtures/channel-control.cjs");
const { createRegistry } = require("./fixtures/channel-registry.cjs");
const { rows: readJSONL, roomRecord, failures } = require("./fixtures/room.cjs");

const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
const root = path.resolve(process.argv[3] || "build/room-attachments-" + Date.now());
const sub = process.argv[4] || "";
const imageModels = sub === "image-models";
const generateImage = sub === "generate-image" || imageModels;
const sunburst = "gpt-image-2.6-sunburst", flare = "gpt-image-2.6-flare";
const imageCalls = [];
const fixturePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNg+M8AAAICAQB7CYF4AAAAAElFTkSuQmCC";
const prompt = sub === "prompt" && require("./fixtures/room-prompt.cjs").scenario(process.argv[5], process.argv[6]);
const legacyHome = prompt && process.argv[8] === "legacy";
const realModel = !!prompt || sub === "generate-image" || sub === "real-model";
const backgroundTasks = sub === "background-tasks";
const github = sub === "github";
const githubURL = process.env.AICAT_TEST_GITHUB_URL;
const githubToken = process.env.AICAT_TEST_GITHUB_AUTH;
if (github) {
  assert.match(githubURL, /^http:\/\/127\.0\.0\.1:\d+\/mcp\/assistant$/);
  assert(githubToken);
  delete process.env.AICAT_TEST_GITHUB_AUTH;
}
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
const mediaDirectory = (id) => crypto.createHash("sha256").update(id).digest("hex");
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

function wrapCodex(env) {
  const wrapper = path.join(root, "codex-bridge.cjs");
  fs.writeFileSync(wrapper, `
const { spawn } = require("node:child_process"), { createInterface } = require("node:readline"), fs = require("node:fs");
const child = spawn(${JSON.stringify(codex)}, process.argv.slice(2), {
  env: ${JSON.stringify(env)},
  stdio: ["pipe", "pipe", fs.openSync(${JSON.stringify(path.join(root, "codex.log"))}, "a")],
});
const pending = new Map();
createInterface({ input: process.stdin }).on("line", (line) => {
  const req = JSON.parse(line);
  if (req.method === "turn/start" || req.method === "turn/steer") {
    const { clientUserMessageId, threadId, input } = req.params;
    const ids = JSON.parse(input[0].text).trigger_messages.map(m => m.msgid);
    pending.set(threadId, [...(pending.get(threadId) || []), ...ids]);
    fs.appendFileSync(${JSON.stringify(trace)}, JSON.stringify({ method: req.method, message: clientUserMessageId, threadId, types: input.map((i) => i.type), text: input.filter((i) => i.type === "text").map((i) => i.text) }) + "\\n");
  }
  child.stdin.write(JSON.stringify(req) + "\\n");
}).on("close", () => child.stdin.end());
createInterface({ input: child.stdout }).on("line", (line) => {
  const ev = JSON.parse(line);
  if (ev.method === "turn/completed" && pending.has(ev.params.threadId)) {
    for (const message of pending.get(ev.params.threadId)) {
      fs.appendFileSync(${JSON.stringify(trace)}, JSON.stringify({ method: ev.method, message, status: ev.params.turn.status }) + "\\n");
    }
    pending.delete(ev.params.threadId);
  }
  if (ev.method === "item/completed" && ["collabToolCall", "subAgentActivity", "imageView", "commandExecution", "fileChange"].includes(ev.params?.item?.type)) {
    fs.appendFileSync(${JSON.stringify(itemsTrace)}, JSON.stringify(ev.params) + "\\n");
  }
  process.stdout.write(line + "\\n");
});
child.on("exit", (c) => process.exit(c ?? 1));
`);
  const q = (v) => "'" + v.replaceAll("'", "'\\''") + "'";
  const entry = path.join(root, "codex");
  fs.writeFileSync(entry, `#!/bin/sh\nexec ${q(process.execPath)} ${q(wrapper)} "$@" -c ${q('history.persistence="none"')} -c analytics.enabled=false -c ${q('web_search="disabled"')}\n`, { mode: 0o700 });
  return entry;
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
  const md5sum = phase.md5sum ?? expectedMD5, attachment = "attachments/" + mediaDirectory(phase.pull ? channelMediaID : "image-probe") + "/" + (phase.pull ? lazyFilename : eagerFilename);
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
      text(await tools.mcp__aicat__messages_send({file: {path: image.path}}));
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
    output = !phase.sent ? (phase.sent = true, exec(`text(await tools.mcp__aicat__messages_send(${JSON.stringify({ text: phase.plainReply })})); `)) : text("delivered");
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
    else if ((phase.pull || phase.id==="image-probe") && !rendered.includes(attachment)) {
      assert(!phase.requested);phase.requested=true;
      output = exec(`text(await tools.mcp__aicat__messages_get_media(${JSON.stringify({ room_id: phase.roomID, media_id: phase.pull?channelMediaID:"image-probe" })}));`);
    } else if (!phase.spawnCall) {
      assert(rendered.includes(attachment));
      const st = responseTool(tools, "spawn_agent");
      if (st) { phase.spawnCall = id; phase.v1 = st.namespace === "multi_agent_v1"; }
      const del = { model: phase.childModel, message: `用 view_image 读 ${attachment}。只用文字回答：${phase.question}` };
      output = call("spawn_agent", phase.v1 ? { ...del, fork_context: false } : { ...del, task_name: phase.id.replaceAll("-", "_"), fork_turns: "none" });
    } else if (rendered.includes(reading)) {
      record.receivedReading = true;
      output = phase.pull && !phase.sent
        ? (phase.sent = true, exec(`text(await tools.mcp__aicat__messages_send(${JSON.stringify({ text: phase.result })}));`))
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

async function serveProvider(req, res, port) {
  if (prompt.publish && req.url.startsWith("/v1/public/")) {
    return http.get({ host: "127.0.0.1", port, path: req.url.slice("/v1".length), headers: { Host: "ai.cat" } }, upstream => {
      res.writeHead(upstream.statusCode, upstream.headers);
      upstream.pipe(res);
    }).on("error", () => res.writeHead(502).end());
  }
  if (prompt && req.url === "/v1/lab") return prompt.handle(req, res);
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

const emit = message => sendFixture(home, channel, { message: {msgtime:Date.now(), ...message} });
const completed = (id) => wait(async () => {
  const t = failures(home).findLast(i => i.message === id) ?? readJSONL(trace).findLast(i => i.method === "turn/completed" && i.message === id);
  if (t && ["failed", "unknown"].includes(t.status)) throw Error(`${t.status}: ${t.error}`);
  return t?.status === "completed" && t;
}, realModel ? 10 * 60_000 : 35_000);

async function main() {
  assert(!fs.existsSync(root), "Use a fresh output directory");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  const isolated = path.join(root, "codex-home");
  fs.mkdirSync(isolated, { mode: 0o700 });
  const env = codexEnv(isolated);
  report.codex = execFileSync(codex, ["--version"], { env, encoding: "utf8" }).trim();
  registry = await createRegistry(root, {
    name: "@fixture/room-attachments", version: "1.0.0", type: "module",
    aicat: {
      api: 4, id: channel, channel_id: channel, entry: "index.mjs",
      // The comparison binary may still require a login name in addition to the platform account ID.
      ...(prompt ? { username: "fixture-login" } : {}),
      fields: [{ key: "accountId", type: "string", required: true, label: "测试账号" }],
    },
  }, `import { fixtureChannel } from "./channel-control.cjs"; import fs from "node:fs"; import path from "node:path"; import crypto from "node:crypto";
fixtureChannel({timestamp:${!!prompt},sent:${JSON.stringify(sentLog)},async media(id){
  if(id==="other-room") return new Response(null,{status:404});
  if(id==="image-probe")return new Response(Bun.file(${JSON.stringify(imageFile)}),{headers:{"content-type":"image/png","content-disposition":"attachment; filename*=UTF-8''"+encodeURIComponent(${JSON.stringify(eagerFilename)})}});
  fs.appendFileSync(${JSON.stringify(imageRequests)}, JSON.stringify(id) + "\\n");
  if (id === ${JSON.stringify(slowMediaID)}) await Bun.sleep(7000);
  if (id !== ${JSON.stringify(channelMediaID)} || !fs.existsSync(${JSON.stringify(cachedImageFile)})) return new Response(null,{status:404});
  return new Response(Bun.file(${JSON.stringify(cachedImageFile)}),{headers:{"content-type":"image/png","content-disposition":"attachment; filename*=UTF-8''"+encodeURIComponent(${JSON.stringify(lazyFilename)})}})
}});`, { control: true, provider: (req, res) => serveProvider(req, res, port) });

  const entry = wrapCodex(env);
  const configuredCLI = prompt && process.argv[7] === "configured";
  if (prompt) {
    fs.writeFileSync(path.join(isolated, "config.toml"), 'model_reasoning_effort = "high"');
  } else if (!realModel || generateImage) {
    fs.writeFileSync(path.join(isolated, "config.toml"), 'model = "gpt-6.2-sol"\nmodel_provider = "fixture"\n[model_providers.fixture]\nname = "Loopback Responses fixture"\nbase_url = "http://127.0.0.1:1/v1"\nwire_api = "responses"\n[features]\ncode_mode = true\n');
  }
  const port = await freePort();
  const gateway = { addr: "127.0.0.1:" + port };
  if (prompt.publish) {
    gateway.public = { directory: path.join(root, "public"), baseUrl: registry.url + "/v1/public/" };
    fs.mkdirSync(gateway.public.directory);
  }
  fs.writeFileSync(path.join(home, "aicat.yaml"), JSON.stringify({
    gateway, systemProxy: { enabled: false }, extensions: { traffic: { enabled: false } },
    ...(configuredCLI ? { messageExecution: { codexBinary: entry } } : {}),
    roomDefaults: { automatic: false },
  }));
  fs.writeFileSync(path.join(root, "os-state.json"), JSON.stringify({ services: [], trusted: true, recordProxyWrites: true }));
  preview = configuredCLI ? await startApp()
    : await require("./fixtures/codex-launcher.cjs").startWithCodex(root, startApp, rpc, entry);
  if (prompt) await rpc("SaveMCPService", { name: "lab", url: registry.url + "/v1/lab", enabled: true, tools: prompt.tools });
  if (github) await rpc("SaveMCPService", {
    name: "netcat", url: githubURL, token: githubToken, enabled: true, tools: ["netcat_api_desc", "netcat_api_call"],
  });
  const providerID = await rpc("SaveProvider", {
    name: generateImage ? "netcat" : "Responses fixture",
    baseUrl: realModel ? process.env.AICAT_TEST_PROVIDER_URL : registry.url + "/v1",
    key: realModel ? process.env.AICAT_TEST_PROVIDER_KEY : "fixture-provider-key",
  });
  const modelID = providerID + "/" + upstreamModel;
  await rpc("InstallChannelPackage", { id: channel, name: "图片渠道夹具", package: "@fixture/room-attachments", version: "1.0.0", format: "aicat", registry: registry.url, publisher: "fixture", summary: "Room 图片附件验收" });
  ({id:key}=await rpc("ConfigureMessageChannel", channel, { accountId: "", values: { accountId: "synthetic-account" } }));
  await rpc("SetExtensionEnabled", key, true);
  await wait(async () => (await rpc("State")).messageChannels[key].phase === "connected");
  const seed = { msgid: "room-seed", roomid, room_type: prompt.kind || "direct", from: imageSender, msgtype: "text", text: { content: "seed" } };
  await emit(seed);
  const [room] = (await rpc("ListRooms")).filter((i) => i.channel === channel);

  if (prompt) {
    assert.equal(roomRecord(home, room.id, legacyHome ? "" : "state").kind, prompt.kind);
    await prompt.run({ seed, emit, room, rpc, modelID, wait, report, sent: () => readJSONL(sentLog),
      turns: () => readJSONL(trace), items: () => readJSONL(itemsTrace), failures: () => failures(home) });
    if (prompt.publish) {
      const url = report.replies.at(-1).text.content.match(/https?:\/\/[\w.:%/-]+/)?.[0];
      assert(url?.startsWith(gateway.public.baseUrl), "未返回测试网关的公开链接");
      const response = await fetch(url, { redirect: "error" });
      assert(response.ok);
      assert.match(response.headers.get("content-type"), /^text\/html/);
      const html = await response.text();
      assert.match(html, /viewport/i);
      for (const value of ["直达", "普通", "128", "36", "45", "55"]) assert(html.includes(value), "对比文档缺少 " + value);
    }
    report.passed = true;
    return;
  }
  if (generateImage) {
    const uploaded=file=>path.join(home,"state","channels",channel,scopeHash("synthetic-account"),file.media_id);
    await rpc("UpdateRoomSettings", room.id, { ...room.settings, model: modelID, automatic: true });
    if (imageModels) {
      for (const fast of [false, true]) {
        phase = { id: fast ? "fast" : "default", roomID: room.id, fast };
        await emit({ ...seed, msgid: phase.id, text: { content: fast ? "请用 Flare 快速画一只橘猫" : "请画一只橘猫" } });
        await completed(phase.id);
        const files = readJSONL(sentLog).filter((ev) => ev.msgtype === "file");
        assert.equal(files.length, fast ? 2 : 1);
        const { file, roomid: target } = files.at(-1);
        assert.equal(target, roomid);
        assert.deepEqual(Object.keys(file),["media_id"]);
        assert.equal(fs.readFileSync(uploaded(file), "base64"), fixturePNG);
      }
      assert.deepEqual(imageCalls, [sunburst, flare]);
      Object.assign(report, { imageCalls, passed: true });
      mark("Room image model discovery, default Sunburst and explicit Flare PNG delivery"); return;
    }
    await emit({ ...seed, msgid: "draw", text: { content: "请画一只拿着铅笔的橘猫，把画好的图片发给我。" } });
    const sent = await wait(() => readJSONL(sentLog).find((ev) => ev.msgtype === "file"), 300_000);
    const task = await completed("draw");
    const png = uploaded(sent.file);
    assert.equal(sent.roomid, roomid);
    assert.equal(fs.readFileSync(png).subarray(0, 8).toString("hex"), "89504e470d0a1a0a");
    fs.copyFileSync(png, path.join(root, "generated.png"));
    Object.assign(report, { turn: { message: task.message, status: task.status }, roomID: room.id, imageSHA256: crypto.createHash("sha256").update(fs.readFileSync(png)).digest("hex"), passed: true });
    mark("generate-image PNG sent back to Room"); return;
  }
  if (backgroundTasks || github) {
    await rpc("UpdateRoomSettings", room.id, { ...room.settings, model: modelID, automatic: true });
    const check = github ? require("./fixtures/room-github.cjs").checkGitHub : require("./fixtures/room-background.cjs").checkBackgroundTasks;
    await check({
      roomID: room.id, seed, emit, completed, wait, sent: () => readJSONL(sentLog), setPhase: (v) => { phase = v; }, mark,
      restart: async () => { await stopApp(); preview = await startApp(); await wait(async () => (await rpc("State")).messageChannels[key].phase === "connected"); },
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
  phase = { id: "image-probe",roomID:room.id, question: "只读取中央的大号六位数字。", result: visionCode };
  const imageMessage = (image) => ({
    roomid, from: imageSender, msgid: phase.id, msgtype: "mixed",
    mixed: { item: [{ msgtype: "text", text: { content: phase.question } }, { msgtype: "image", image }] },
  });
  const message = imageMessage({ media_id: "image-probe" });
  const roomDir = path.join(home, "rooms", room.id), attachmentID = mediaDirectory("image-probe") + "/" + eagerFilename;
  const filename = path.join(roomDir, "attachments", attachmentID);
  const messages = () => readJSONL(path.join(roomDir, "context", "messages.log"));
  await emit({...message,msgid:"media-seed",msgtime:Date.now()-1200000});
  const mediaClient=createMCPClient(port,fs.readFileSync(path.join(home,"credentials/mcp-token"),"utf8").trim());
  await mediaClient.rpc("initialize",{protocolVersion:"2025-06-18",capabilities:{},clientInfo:{name:"fixture",version:"1"}});
  const getMedia=media_id=>mediaClient.tool("messages_get_media",{room_id:room.id,media_id});
  assert((await getMedia("other-room")).json.result.isError);
  assert(!(await getMedia("image-probe")).json.result.isError);
  assert.deepEqual(fs.readFileSync(filename),image);
  mark("Channel rejection of unknown media and binary download");
  await emit(message);
  const task=await completed(message.msgid);
  phase = { id: "plain-text", question: "这是纯文本测试，与图片无关，请只回复 TEXT_OK。" };
  await emit({ ...seed, msgid: phase.id, text: { content: phase.question } }); await completed(phase.id);
  phase = { id: "reread-image", question: "请回看前一张原图，识别右下角的小号四位数字。", result: detailCode, childModel: providerID + "/fixture-second-model" };
  await emit({ ...seed, msgid: phase.id, text: { content: phase.question } }); await completed(phase.id);

  const starts = readJSONL(trace).filter((i) => i.method === "turn/start");
  assert.deepEqual(starts.map((i) => i.message), ["image-probe", "plain-text", "reread-image"]);
  assert.equal(new Set(starts.map((i) => i.threadId)).size, 1);
  assert(starts.every((i) => JSON.stringify(i.types) === '["text"]'));
  assert(starts[0].text.some((t) => t.includes('"media_id":"image-probe"')));
  assert(starts[0].text.every((t) => !t.includes('"md5sum":')));
  assert(starts.slice(1).every((i) => i.text.every((t) => !t.includes(expectedMD5))));
  if (realModel) {
    const replies = readJSONL(sentLog).map((r) => r.text.content);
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
  await emit(imageMessage({ filesize: image.length }));
  await completed(phase.id);
  assert.deepEqual(messages().find((i) => i.msgid === phase.id).mixed.item[1].image, { filesize: image.length });
  const metaTurn = readJSONL(trace).find((i) => i.method === "turn/start" && i.message === phase.id);
  assert(metaTurn.text.some((t) => t.includes(`"image":{"filesize":${image.length}}`)) && metaTurn.text.every((t) => !t.includes('"md5sum":')));
  mark("vision delegation, dedup & metadata-only");

  if (!realModel) {
    await page.locator("#probe").evaluate((el) => { el.style.background = "#eff2f6"; });
    const cached = await page.locator("#probe").screenshot({ path: cachedImageFile });
    const cachedMD5 = imageMD5(cached), cachedName = path.join(roomDir, "attachments", mediaDirectory(channelMediaID), lazyFilename);
    const bare = { roomid, from: imageSender, msgid: "lazy-image", msgtype:"image", image: { media_id: channelMediaID } };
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
    assert.deepEqual(readJSONL(sentLog).slice(-2).map((ev) => ev.text.content), [visionCode, detailCode]);

    await emit({ ...bare, msgid: "slow-image", msgtime: Date.now()-1200000, image: { media_id: slowMediaID } });
    const mcp = createMCPClient(port, fs.readFileSync(path.join(home, "credentials/mcp-token"), "utf8").trim());
    await mcp.rpc("initialize",{protocolVersion:"2025-06-18",capabilities:{},clientInfo:{name:"fixture",version:"1"}});
    const to = await mcp.tool("messages_get_media", { room_id: room.id, media_id: slowMediaID });
    assert.equal(to.status, 200);
    assert.equal(to.json.result?.isError, true, JSON.stringify(to.json));
    assert.match(to.json.result.content[0].text, /HTTP 404/);
    assert.deepEqual(readJSONL(imageRequests), [channelMediaID, slowMediaID]);

    assert.deepEqual((await rpc("ListRoomModels", room.id)).map((m) => m.model), [modelID, providerID + "/fixture-second-model"]);
    assert(!fs.existsSync(path.join(isolated, "auth.json")));
    const beforeRestart = roomRecord(home, room.id).runtime.threadId;
    await stopApp(); preview = await startApp();
    await wait(async () => (await rpc("State")).messageChannels[key].phase === "connected");
    phase = { id: "api-after-restart", roomID: room.id, plainReply: "API_RESTART_OK" };
    await emit({ ...seed, msgid: phase.id, text: { content: "Reply API_RESTART_OK" } }); await completed(phase.id);
    assert.equal(roomRecord(home, room.id).runtime.threadId, beforeRestart);
    assert(readJSONL(sentLog).some((ev) => ev.text.content === "API_RESTART_OK"));

    const secondSeed = { ...seed, roomid: "second-api-room", msgid: "second-seed" };
    await emit(secondSeed);
    const secondRoom = (await rpc("ListRooms")).find((r) => r.conversation === secondSeed.roomid);
    await rpc("UpdateRoomSettings", secondRoom.id, { ...secondRoom.settings, automatic: true, model: providerID + "/fixture-second-model" });
    phase = { id: "api-second-room", roomID: secondRoom.id, model: "fixture-second-model", plainReply: "SECOND_MODEL_OK" };
    await emit({ ...secondSeed, msgid: phase.id, text: { content: "Reply SECOND_MODEL_OK" } }); await completed(phase.id);
    assert(readJSONL(sentLog).some((ev) => ev.roomid === secondSeed.roomid && ev.text.content === "SECOND_MODEL_OK"));
    phase = { id: "api-first-room-again", roomID: room.id, plainReply: "FIRST_MODEL_OK" };
    await emit({ ...seed, msgid: phase.id, text: { content: "Reply FIRST_MODEL_OK" } }); await completed(phase.id);
    assert.equal(roomRecord(home, room.id).runtime.threadId, beforeRestart);

    await assert.rejects(rpc("UpdateRoomSettings", room.id, { ...(await rpc("ReadRoomByID", room.id)).settings, model: "missing/model" }));
    await rpc("SetProviderModels", providerID, ["fixture-second-model"]);
    const reqCount = providerRequests.length;
    await emit({ ...seed, msgid: "disabled-model", text: { content: "must not call model" } });
    const failed = await wait(async () => failures(home).find(t => t.message === "disabled-model" && t.status === "failed"));
    assert.match(failed.error, /模型.*不可用/);
    assert.equal(providerRequests.length, reqCount);
    await rpc("SetProviderModels", providerID, [upstreamModel, "fixture-second-model"]);
    mark("lazy get_media, missing media, restart resume, multi-room models, disabled model refusal");
  }

  await page.goto(preview);
  await page.locator("#nav-messages").click();
  await page.locator(`[data-room-id="${room.id}"]`).click();
  await page.locator("#room-drawer-toggle[aria-expanded=false]").click();
  await page.locator("#room-settings").waitFor();
  await page.locator(`#room-model option[value="${modelID}"]`).waitFor({ state: "attached" });
  await wait(() => page.locator("#room-model").isEnabled());
  assert.equal((await rpc("ReadRoomByID", room.id)).settings.agent, "codex");
  await page.screenshot({ path: path.join(root, "room.png"), fullPage: true });
  Object.assign(report, { roomID: room.id, attachment: { id: attachmentID, filename: eagerFilename, md5sum: expectedMD5 }, turn: { message: task.message, status: task.status }, passed: true });
}

main().catch((e) => { report.error = e.stack; console.error(e); process.exitCode = 1; }).finally(async () => {
  await browser?.close();
  await stopApp().catch((e) => { report.passed = false; report.error ??= e.stack; process.exitCode = 1; });
  await registry?.close();
  if (!realModel) { report.providerRequests = providerRequests; if (fixtureErrors.length) report.fixtureErrors = fixtureErrors; }
  if (generateImage || prompt) fs.rmSync(path.join(home, legacyHome ? "" : "credentials", "providers.json"), { force: true });
  if (fs.existsSync(home)) fs.writeFileSync(reportFile, JSON.stringify(report, null, 2) + "\n", { mode: 0o600 });
  console.log(JSON.stringify({ passed: report.passed, report: reportFile }));
});
