const { sendFixture } = require("./fixtures/channel-control.cjs");
const { launchBrowser } = require("./preview.cjs");
const assert = require("node:assert/strict");
const { execFileSync, spawn } = require("node:child_process");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { once } = require("node:events");

const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
const root = path.resolve(process.argv[3] || "build/room-attachments-" + Date.now());
const generateImage = process.argv[4] === "generate-image";
const realModel = generateImage || process.argv[4] === "real-model";
const backgroundTasks = process.argv[4] === "background-tasks";
const upstreamModel = realModel ? process.env.AICAT_TEST_MODEL : "gpt-6.2-sol";
if (realModel && (!upstreamModel || !process.env.AICAT_TEST_PROVIDER_URL || !process.env.AICAT_TEST_PROVIDER_KEY)) {
  throw Error("real-model requires AICAT_TEST_PROVIDER_URL, AICAT_TEST_PROVIDER_KEY and AICAT_TEST_MODEL");
}
const codex = process.env.AICAT_CODEX_BINARY || "codex";
const home = path.join(root, "home");
const channel = "fixture.room-attachments";
const roomid = "image-conversation";
const imageSender = "room-image-sender";
const trace = path.join(root, "codex-input.jsonl");
const itemsTrace = path.join(root, "codex-items.jsonl");
const sentLog = path.join(root, "sent.jsonl");
const imageFile = path.join(root, "vision-probe.png");
const cachedImageFile = path.join(root, "channel-cached-image.png");
const imageRequests = path.join(root, "image-requests.jsonl");
const channelMediaID = "fixture/image:original:1";
const slowMediaID = "fixture/image:slow";
const eagerFilename = "原图 1.png";
const lazyFilename = "原图 2.png";
const report = { passed: false, realModel, checks: [], command: process.argv, binarySHA256: crypto.createHash("sha256").update(fs.readFileSync(binary)).digest("hex") };
const reportFile = path.join(root, "report.json");
const scopeHash = (value) => crypto.createHash("sha256").update(value).digest("hex");
const imageMD5 = (bytes) => crypto.createHash("md5").update(bytes).digest("hex");
const readJSONL = (file) => fs.existsSync(file)
  ? fs.readFileSync(file, "utf8").trim().split("\n").filter(Boolean).map(JSON.parse) : [];

let app, browser, server, preview, token, log;
let visionCode, detailCode, expectedMD5, phase;
const providerRequests = [];
const fixtureErrors = [];

async function wait(read, timeout = 30_000) {
  const until = Date.now() + timeout;
  while (Date.now() < until) {
    const result = await read();
    if (result) return result;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw Error("Timed out: " + read);
}

async function rpc(method, ...args) {
  const response = await fetch(new URL("/rpc", preview), {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Aicat-Preview": token },
    body: JSON.stringify({ method: "Desktop." + method, args }),
  });
  if (!response.ok) throw Error(method + " " + await response.text());
  return response.json();
}

function mark(description) {
  report.checks.push(description);
  console.log("PASS", description);
}

function wrapCodex() {
  const wrapper = path.join(root, "codex-bridge.cjs");
  const isolated = path.join(root, "codex-home");
  const fixtureEnv = {
    CODEX_HOME: isolated, OPENAI_API_KEY: "wrong-personal-key", HTTP_PROXY: "http://127.0.0.1:1",
    HTTPS_PROXY: "http://127.0.0.1:1", ALL_PROXY: "http://127.0.0.1:1", NO_PROXY: "127.0.0.1,localhost",
  };
  fs.writeFileSync(wrapper, `
const { spawn } = require("node:child_process");
const { createInterface } = require("node:readline");
const fs = require("node:fs");
const child = spawn(${JSON.stringify(codex)}, process.argv.slice(2), {
  env: { ...process.env, AICAT_TEST_PROVIDER_KEY: undefined, ...${JSON.stringify(generateImage ? { CODEX_HOME: isolated } : realModel ? {} : fixtureEnv)} },
  stdio: ["pipe", "pipe", fs.openSync(${JSON.stringify(path.join(root, "codex.log"))}, "a")],
});
createInterface({ input: process.stdin }).on("line", (line) => {
  const request = JSON.parse(line);

  if (request.method === "turn/start" || request.method === "turn/steer") {
    const { clientUserMessageId, threadId, input } = request.params;
    fs.appendFileSync(${JSON.stringify(trace)}, JSON.stringify({
      method: request.method, message: clientUserMessageId, threadId,
      types: input.map((item) => item.type),
      text: input.filter((item) => item.type === "text").map((item) => item.text),
    }) + "\\n");
  }
  child.stdin.write(JSON.stringify(request) + "\\n");
}).on("close", () => child.stdin.end());
createInterface({ input: child.stdout }).on("line", (line) => {
  const event = JSON.parse(line);
  if (event.method === "item/completed" &&
      ["collabToolCall", "subAgentActivity", "imageView"].includes(event.params?.item?.type)) {
    fs.appendFileSync(${JSON.stringify(itemsTrace)}, JSON.stringify(event.params) + "\\n");
  }
  process.stdout.write(line + "\\n");
});
child.on("exit", (code) => process.exit(code ?? 1));
`);
  const quote = (value) => "'" + value.replaceAll("'", "'\\''") + "'";
  const entry = path.join(root, "codex");
  fs.writeFileSync(entry, "#!/bin/sh\nexec " + quote(process.execPath) + " " + quote(wrapper) +
    ' "$@" -c ' + quote('history.persistence="none"') + ' -c analytics.enabled=false -c ' +
    quote('web_search="disabled"') + "\n", { mode: 0o700 });
  return { entry, isolated };
}

function fixtureArchive() {
  const dir = path.join(root, "package");
  fs.mkdirSync(dir);
  fs.writeFileSync(path.join(dir, "package.json"), JSON.stringify({
    name: "@fixture/room-attachments", version: "1.0.0", type: "module",
    aicat: { api: 3, id: channel, entry: "index.mjs", identityFields: ["account"], capabilities: { send: true, sendFile: generateImage },
      fields: [{ key: "account", type: "string", required: true, label: "测试账号" }] },
  }));
  fs.copyFileSync(path.join(__dirname, "fixtures/channel-control.cjs"), path.join(dir, "channel-control.cjs"));
  fs.writeFileSync(path.join(dir, "index.mjs"), `
import { fixtureChannel } from "./channel-control.cjs";
import fs from "node:fs";
import path from "node:path";
import crypto from "node:crypto";

export function createChannel(api) {
  return fixtureChannel(api, {
    open() { return { opened: true }; },
    close() {},
    async receive(query) {
      if (!query?.message) return {};
      if (query.bytes) {
        const file = path.join(api.attachmentDirectory, query.message.image.path);
        fs.writeFileSync(file + ".next", Buffer.from(query.bytes, "base64"), { mode: 0o600 });
        fs.renameSync(file + ".next", file);
        await api.publish([query.message]);
        fs.unlinkSync(file);
      } else {
        await api.publish([query.message]);
      }
      return { acknowledged: true };
    },
    async getMedia(request) {
      if (Object.keys(request).sort().join(",") !== "directory,media_id,msgtype" || request.msgtype !== "image")
        throw Error("UNEXPECTED_IMAGE_ARGUMENTS");
      const { media_id, directory } = request;
      fs.appendFileSync(${JSON.stringify(imageRequests)}, JSON.stringify(media_id) + "\\n");
      if (media_id === ${JSON.stringify(slowMediaID)}) {
        await Bun.sleep(7000);
        return null;
      }
      if (media_id !== ${JSON.stringify(channelMediaID)} || !fs.existsSync(${JSON.stringify(cachedImageFile)})) return null;
      const bytes = fs.readFileSync(${JSON.stringify(cachedImageFile)});
      const filename = ${JSON.stringify(lazyFilename)};
      fs.writeFileSync(path.join(directory, filename), bytes, { flag: "wx", mode: 0o600 });
      return { path: filename, md5sum: crypto.createHash("md5").update(bytes).digest("hex") };
    },
    send(event) {
      fs.appendFileSync(${JSON.stringify(sentLog)}, JSON.stringify(event) + "\\n");
      return { chatId: event.data.roomid, confirmation: "fixture_platform" };
    },
  });
}
`);
  const archive = path.join(root, "fixture.tgz");
  execFileSync("tar", ["-czf", archive, "-C", root, "package"]);
  return fs.readFileSync(archive);
}

async function serve(archive) {
  server = http.createServer(async (req, res) => {
    if (req.url === "/v1/models") {
      res.setHeader("Content-Type", "application/json");
      return res.end(JSON.stringify({ data: [{id: upstreamModel}, {id: "fixture-second-model"}] }));
    }
    if (req.url === "/v1/responses" && !realModel) {
      try {
        const chunks = [];
        for await (const chunk of req) chunks.push(chunk);
        const body = JSON.parse(Buffer.concat(chunks));
        assert.equal(req.headers.authorization, "Bearer fixture-provider-key");
        assert.equal(body.model, phase.model ?? upstreamModel);
        responseFixture(req.headers, body, res);
      } catch (error) {
        fixtureErrors.push(error.stack);
        res.writeHead(400, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: { message: error.message } }));
      }
      return;
    }
    if (req.url.endsWith(".tgz")) return res.end(archive);
    const name = "@fixture/room-attachments", version = "1.0.0";
    const tarball = "http://127.0.0.1:" + server.address().port + "/fixture.tgz";
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ name, "dist-tags": { latest: version }, versions: {
      [version]: { name, version, dist: { tarball, shasum: crypto.createHash("sha1").update(archive).digest("hex") } },
    } }));
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  return "http://127.0.0.1:" + server.address().port;
}

function imageInputs(value) {
  if (!value || typeof value !== "object") return [];
  if (value.type === "input_image") {
    const [encoding, bytes] = value.image_url.split(",");
    return [{ encoding, md5sum: imageMD5(Buffer.from(bytes, "base64")) }];
  }
  return Object.values(value).flatMap(imageInputs);
}

function responseTool(tools, name, type = "function") {
  for (const tool of tools) {
    if (tool.name === name && tool.type === type) return { name };
    if (tool.type === "namespace" && tool.tools.some((item) => item.name === name && item.type === type)) {
      return { name, namespace: tool.name };
    }
  }
  return undefined;
}

function responseFixture(headers, body, res) {
  const tools = [
    ...(body.tools ?? []),
    ...body.input.filter((item) => ["additional_tools", "tool_search_output"].includes(item.type)).flatMap((item) => item.tools ?? []),
  ];
  const child = headers["x-openai-subagent"] === "collab_spawn";
  const threadId = headers["x-codex-window-id"]?.split(":")[0];
  const images = imageInputs(body.input);
  const record = { model: body.model, phase: phase.id, child, threadId, parentThreadId: headers["x-codex-parent-thread-id"], images };
  providerRequests.push(record);
  assert(threadId, "missing Codex window identity");
  const rendered = JSON.stringify(body.input);
  const id = "fixture-" + providerRequests.length;
  const md5sum = phase.md5sum ?? expectedMD5;
  const attachment = "attachments/" + md5sum + "/" + (phase.pull ? lazyFilename : eagerFilename);
  const call = (name, args) => {
    const tool = responseTool(tools, name);
    if (!tool) {
      const searched = body.input.some((item) => item.type === "tool_search_call" && item.arguments?.query === name);
      assert(!searched && tools.some((item) => item.type === "tool_search"), "Unavailable model tool: " + name +
        " (" + tools.map((item) => item.name ?? item.type).join(", ") + ")");
      record.tool = "tool_search:" + name;
      return { type: "tool_search_call", call_id: id, execution: "client", arguments: { query: name } };
    }
    record.tool = name;
    return { type: "function_call", call_id: id, arguments: JSON.stringify(args), ...tool };
  };
  const exec = (code) => {
    const tool = responseTool(tools, "exec", "custom");
    assert(tool, "Codex exec is unavailable in fixture");
    record.tool = "exec";
    return { type: "custom_tool_call", call_id: id, input: code, ...tool };
  };
  const text = (value) => ({
    id, type: "message", role: "assistant", status: "completed",
    content: [{ type: "output_text", text: value, annotations: [] }],
  });
  const toolOutput = (callId) => body.input.find((item) => item.type === "function_call_output" && item.call_id === callId)?.output;
  const write = (output) => {
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    for (const event of [
      { type: "response.created", response: { id } },
      { type: "response.output_item.done", output_index: 0, item: output },
      { type: "response.completed", response: { id, status: "completed", output: [output],
        usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2 } } },
    ]) res.write("event: " + event.type + "\ndata: " + JSON.stringify(event) + "\n\n");
    res.end();
  };
  if (phase.background) {
    const output = phase.background.respond({ child, rendered, id, call, exec, text, tools, responseTool, toolOutput }, write);
    if (output) write(output);
    return;
  }
  const reading = "识图结果（" + phase.spawnCall + "）：" + phase.result;
  let output;
  if (phase.plainReply) {
    if (!phase.sent) {
      phase.sent = true;
      output = exec("text(await tools.mcp__aicat__messages_send(" + JSON.stringify({ target_room_id: phase.roomID, text: phase.plainReply }) + ")); ");
    } else {
      output = text("delivered");
    }
  } else if (child) {
    assert(phase.spawnCall && phase.result && rendered.includes(attachment), "subagent did not receive the Room attachment path");
    assert(!rendered.includes(imageSender), "subagent inherited the main Room history");
    if (images.length === 0) {
      assert(!body.input.some((item) => item.type === "custom_tool_call" && item.input.includes("tools.view_image")),
        "view_image ran without providing image bytes");
      output = exec("image(await tools.view_image({path:" + JSON.stringify(attachment) + "}));");
    } else {
      assert.deepEqual(images, [{ encoding: "data:image/png;base64", md5sum }]);
      output = text(reading);
    }
  } else {
    assert.equal(images.length, 0, "main Room request contained image data");
    assert(!rendered.includes("data:image/"), "main Room request contained image bytes in text");
    if (!phase.result) {
      output = text("已收到纯文本。");
    } else if (phase.pull && !rendered.includes(attachment)) {
      assert(!body.input.some((item) => item.type === "custom_tool_call" && item.input.includes("mcp__aicat__messages_get_media")),
        "messages_get_media ran without returning the Room path");
      const args = { room_id: phase.roomID, media_id: channelMediaID };
      output = exec("text(await tools.mcp__aicat__messages_get_media(" + JSON.stringify(args) + "));");
    } else if (!phase.spawnCall) {
      assert(rendered.includes(attachment), "main Room context lost the attachment reference");
      const spawnTool = responseTool(tools, "spawn_agent");
      if (spawnTool) {
        phase.spawnCall = id;
        phase.v1 = spawnTool.namespace === "multi_agent_v1";
      }
      const delegation = { message: "用 view_image 读 " + attachment + "。只用文字回答：" + phase.question };
      const args = phase.v1
        ? { ...delegation, fork_context: false }
        : { ...delegation, task_name: phase.id.replaceAll("-", "_"), fork_turns: "none" };
      output = call("spawn_agent", args);
    } else if (rendered.includes(reading)) {
      record.receivedReading = true;
      if (phase.pull && !phase.sent) {
        phase.sent = true;
        output = exec("text(await tools.mcp__aicat__messages_send(" +
          JSON.stringify({ target_room_id: phase.roomID, text: phase.result }) + "));");
      } else {
        output = text(phase.result);
      }
    } else {
      const args = { timeout_ms: 10000 };
      if (phase.v1) {
        const spawned = toolOutput(phase.spawnCall);
        const match = JSON.stringify(spawned ?? "").match(/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}/);
        assert(match, "spawn_agent did not return a child thread ID");
        args.targets = [match[0]];
      }
      output = call("wait_agent", args);
    }
  }
  write(output);
}

async function emit(message, bytes) {
  return sendFixture(home, channel, { message, bytes });
}

async function completed(id) {
  return wait(async () => {
    if (fixtureErrors.length) throw Error(fixtureErrors[0]);
    const task = (await rpc("State")).messageChannels[channel].tasks.find((item) => item.trigger.msgid === id);
    if (task && ["failed", "unknown"].includes(task.status)) throw Error(task.status + ": " + task.error);
    return task?.status === "completed" && task;
  }, realModel ? 10 * 60_000 : 35_000);
}

async function main() {
  assert(!fs.existsSync(root), "Use a fresh output directory");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  report.codex = execFileSync(codex, ["--version"], { encoding: "utf8" }).trim();
  const fixtureURL = await serve(fixtureArchive());
  const { entry, isolated } = wrapCodex();
  if (!realModel || generateImage) {
    fs.mkdirSync(isolated, { mode: 0o700 });
    fs.writeFileSync(path.join(isolated, "config.toml"), [
      'model = "gpt-6.2-sol"', 'model_provider = "fixture"', '[model_providers.fixture]',
      'name = "Loopback Responses fixture"', 'base_url = "http://127.0.0.1:1/v1"', 'wire_api = "responses"',
      '[features]', 'code_mode = true',
    ].join("\n") + "\n");
  }
  const listener = http.createServer();
  listener.listen(0, "127.0.0.1");
  await once(listener, "listening");
  const port = listener.address().port;
  await new Promise((resolve) => listener.close(resolve));
  fs.writeFileSync(path.join(home, "aicat.yaml"), JSON.stringify({
    gateway: { addr: "127.0.0.1:" + port },
    systemProxy: { enabled: false }, extensions: { traffic: { enabled: false } },
    messageExecution: { codexBinary: entry },
    roomDefaults: { automatic: false },
  }));
  const previewFile = path.join(root, "preview-url");
  const osState = path.join(root, "os-state.json");
  fs.writeFileSync(osState, JSON.stringify({ services: [], trusted: true, recordProxyWrites: true }));
  log = fs.openSync(path.join(root, "app.log"), "a");
  async function startApp() {
    fs.rmSync(previewFile, { force: true });
    app = spawn(binary, ["--home", home], { env: {
      ...process.env, AICAT_E2E_BACKGROUND: "1", AICAT_E2E_PREVIEW: previewFile, AICAT_E2E_OS_STATE: osState,
    }, stdio: ["ignore", log, log] });
    await wait(() => fs.existsSync(previewFile));
    preview = fs.readFileSync(previewFile, "utf8").trim();
    token = new URL(preview).searchParams.get("token");
    await wait(async () => (await rpc("State").catch(() => null))?.gateway.state === "ready");
  }
  async function stopApp() {
    const exited = once(app, "exit");
    app.kill("SIGTERM");
    await exited;
    assert.equal(app.exitCode, 0);
  }
  await startApp();
  const providerID = await rpc("SaveProvider", { name: generateImage ? "netcat" : "Responses fixture",
    baseUrl: realModel ? process.env.AICAT_TEST_PROVIDER_URL : fixtureURL + "/v1",
    key: realModel ? process.env.AICAT_TEST_PROVIDER_KEY : "fixture-provider-key" });
  const modelID = providerID + "/" + upstreamModel;
  await rpc("InstallChannelPackage", {
    id: channel, name: "图片渠道夹具", package: "@fixture/room-attachments", version: "1.0.0",
    format: "aicat", registry: fixtureURL, publisher: "fixture", summary: "Room 图片附件验收",
  });
  await rpc("ConfigureMessageChannel", channel, { accountId: "", values: { account: "synthetic-account" } });
  await rpc("SetExtensionEnabled", channel, true);
  await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");
  const seed = { msgid: "room-seed", roomid, room_type: "direct", from: "fixture", msgtype: "text", text: { content: "seed" } };
  await emit(seed);
  const [room] = (await rpc("ListRooms")).filter((item) => item.channel === channel);
  if (generateImage) {
    await rpc("UpdateRoomSettings", room.id, { ...room.settings, model: modelID, automatic: true });
    await emit({ ...seed, msgid: "draw", text: { content: "请画一只拿着铅笔的橘猫，把画好的图片发给我。" } });
    const sent = await wait(() => readJSONL(sentLog).find(event => event.data.msgtype === "file"), 300_000);
    const task = await completed("draw");
    report.task = { id: task.id, status: task.status };
    const png = sent.data.file.path;
    assert.equal(path.dirname(png), path.join(home, "rooms", room.id));
    assert.equal(sent.data.roomid, roomid);
    assert.equal(fs.readFileSync(png).subarray(0, 8).toString("hex"), "89504e470d0a1a0a");
    fs.copyFileSync(png, path.join(root, "generated.png"));
    mark("真实 Room 消息触发 Agent，生成的 PNG 通过 messages_send 发回原测试会话");
    report.roomID = room.id;
    report.imageModel = "netcat/gpt-image-2";
    report.imageSHA256 = crypto.createHash("sha256").update(fs.readFileSync(png)).digest("hex");
    report.coverage = "Real Codex Room agent and image provider, synthetic channel with local file delivery.";
    report.passed = true;
    return;
  }
  if (backgroundTasks) {
    await rpc("UpdateRoomSettings", room.id, { ...room.settings, model: modelID, automatic: true });
    report.coverage = "Real Codex app-server, production Room policy, loopback model responses and fixture channel. No live model decision or external chat delivery.";
    await require("./fixtures/room-background.cjs").checkBackgroundTasks({
      roomID: room.id, seed, emit, completed, wait,
      sent: () => readJSONL(sentLog), setPhase: value => { phase = value; }, mark,
    });
    report.roomID = room.id;
    report.passed = true;
    return;
  }
  await rpc("UpdateRoomSettings", room.id, { ...room.settings, model: modelID, automatic: true,
    prompt: "这是合成图验收。查看图片时委派无历史的视觉子线程读取原图，主线程根据文字结果通过 messages_send 向当前 Room 回复。数字题只回复被问到的数字。对于要求回复 TEXT_OK 的纯文本，只回复 TEXT_OK。" });

  browser = await launchBrowser();
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
  visionCode = String(crypto.randomInt(100000, 1000000));
  detailCode = String(crypto.randomInt(1000, 10000));
  await page.setContent('<div id="probe" style="position:relative;width:640px;height:320px;display:grid;place-items:center;background:#fff;color:#183b60;font:bold 112px monospace">' +
    visionCode + '<span style="position:absolute;bottom:10px;right:12px;font:bold 38px monospace">' + detailCode + '</span></div>');
  const image = await page.locator("#probe").screenshot({ path: imageFile });
  expectedMD5 = imageMD5(image);
  phase = { id: "image-probe", question: "只读取中央的大号六位数字。", result: visionCode };
  const message = { ...seed, msgid: phase.id, from: imageSender, msgtype: "image", text: { content: phase.question },
    image: { path: "incoming.png", filename: eagerFilename, md5sum: expectedMD5 } };
  const result = await emit(message, image.toString("base64"));
  assert.equal(result.acknowledged, true);
  const roomDir = path.join(home, "rooms", room.id);
  const attachmentID = expectedMD5 + "/" + eagerFilename;
  const filename = path.join(roomDir, "attachments", attachmentID);
  const messages = () => readJSONL(path.join(roomDir, "context", "messages.log"));
  const entryLog = messages().find((item) => item.msgid === message.msgid);
  assert.equal(entryLog.image.attachment_id, attachmentID);
  assert.equal(entryLog.image.filename, eagerFilename);
  assert.equal(entryLog.image.md5sum, expectedMD5);
  assert.equal(entryLog.image.path, undefined);
  assert.equal(entryLog.media_status, "available");
  assert.deepEqual(fs.readFileSync(filename), image);
  const staged = path.join(home, "state", channel, scopeHash(channel), "attachments", scopeHash(room.source), message.image.path);
  assert(!fs.existsSync(staged));
  await assert.rejects(emit(message));
  assert.equal(messages().filter((item) => item.msgid === message.msgid).length, 1);
  await assert.rejects(emit({ ...message, msgid: "invalid-attachment", image: { ...message.image, path: "../incoming.png" } }));
  await assert.rejects(emit({ ...message, msgid: "missing-md5", image: { path: "missing-md5.png" } }));
  await assert.rejects(emit({ ...message, msgid: "invalid-filename",
    image: { ...message.image, filename: "../outside.png" } }));
  assert(!messages().some((item) => ["invalid-attachment", "missing-md5", "invalid-filename"].includes(item.msgid)));
  assert(!fs.existsSync(path.join(home, "state", channel, "unconfirmed.json")));
  mark("原文件名落 Room，暂存删除后再次提交返回错误，越界路径和缺失 MD5 被拒绝");

  const suppliedMD5 = "0".repeat(32);
  assert.notEqual(suppliedMD5, expectedMD5);
  const opaqueFilename = "原文件 03.dat";
  const opaqueBytes = Buffer.from("opaque fixture contents");
  const supplied = await emit({ ...message, msgid: "supplied-md5", historical: true,
    image: { path: opaqueFilename, md5sum: suppliedMD5 } }, opaqueBytes.toString("base64"));
  assert.equal(supplied.acknowledged, true);
  const suppliedID = messages().find((item) => item.msgid === "supplied-md5").image.attachment_id;
  assert.equal(suppliedID, suppliedMD5 + "/" + opaqueFilename);
  assert.deepEqual(fs.readFileSync(path.join(roomDir, "attachments", suppliedID)), opaqueBytes);
  mark("aicat 原样保存任意文件类型的字节和完整文件名");

  const task = await completed(message.msgid);
  phase = { id: "plain-text", question: "这是纯文本测试，与图片无关，请只回复 TEXT_OK。" };
  await emit({ ...seed, msgid: phase.id, text: { content: phase.question } });
  await completed(phase.id);
  phase = { id: "reread-image", question: "请回看前一张原图，识别右下角的小号四位数字。", result: detailCode };
  await emit({ ...seed, msgid: phase.id, text: { content: phase.question } });
  await completed(phase.id);

  await emit({ ...message, msgid: "same-image", historical: true }, image.toString("base64"));
  assert.equal(messages().find((item) => item.msgid === "same-image").image.attachment_id, attachmentID);
  const occupied = Buffer.from(image);
  occupied[0] ^= 1;
  fs.writeFileSync(filename, occupied);
  try {
    await assert.rejects(emit({ ...message, msgid: "occupied-attachment", historical: true }, image.toString("base64")));
    assert.deepEqual(fs.readFileSync(filename), occupied);
    assert(!messages().some((item) => item.msgid === "occupied-attachment"));
  } finally {
    fs.writeFileSync(filename, image);
  }
  mark("同一 MD5 的相同图片复用附件，已有文件字节不同时拒绝写入");

  const starts = readJSONL(trace).filter((item) => item.method === "turn/start");
  assert.deepEqual(starts.map((item) => item.message), ["image-probe", "plain-text", "reread-image"]);
  assert.equal(new Set(starts.map((item) => item.threadId)).size, 1);
  assert(starts.every((item) => JSON.stringify(item.types) === '["text"]'));
  assert(starts[0].text.some((text) => text.includes('"path":"attachments/' + attachmentID + '"')));
  assert(starts[0].text.some((text) => text.includes('"filename":"' + eagerFilename + '"')));
  assert(starts[0].text.every((text) => !text.includes('"md5sum":')));
  assert(starts.slice(1).every((item) => item.text.every((text) => !text.includes(expectedMD5))));
  mark("主 Room 的三轮输入均为文本，首次发图提供 Room 相对路径并省略 md5sum");
  if (realModel) {
    const replies = readJSONL(sentLog).map((record) => record.data.text.content);
    assert.deepEqual(replies, [visionCode, "TEXT_OK", detailCode]);
    const views = readJSONL(itemsTrace).filter((event) => event.item.type === "imageView");
    assert(views.every((event) => event.threadId !== starts[0].threadId && event.item.path === filename));
    assert.equal(new Set(views.map((event) => event.threadId)).size, 2, JSON.stringify(views));
    report.recognition = { initial: visionCode, reread: detailCode, replies, readers: views.map((event) => event.threadId) };
    mark("真实模型两次委派，分别读取同一合成图中央和右下角的随机数字，经 MCP 回复");
  } else {
    assert(providerRequests.filter((request) => !request.child).every((request) =>
      request.threadId === starts[0].threadId && request.images.length === 0));
    assert(!providerRequests.some((request) => request.child && request.phase === "plain-text"));
    const reads = providerRequests.filter((request) => request.child && request.images.length > 0);
    assert.deepEqual(reads.map((request) => request.phase), ["image-probe", "reread-image"]);
    assert.notEqual(reads[0].threadId, reads[1].threadId);
    assert(reads.every((request) => request.parentThreadId === starts[0].threadId));
    assert.deepEqual(providerRequests.filter((request) => request.receivedReading).map((request) => request.phase),
      ["image-probe", "reread-image"]);
    mark("只有两个识图子线程的模型请求含图，主线程收到文字，纯文本续轮无图");
    mark("追问启动新子线程，重新读取同一附件，发往模型的 PNG 与 Room 原图哈希一致");
  }
  phase = { id: "metadata-only-image", question: "这是没有附件的图片元数据测试，请只回复 TEXT_OK。" };
  await emit({ ...message, msgid: phase.id, text: { content: phase.question }, media_status: "metadata_only",
    image: { md5sum: expectedMD5, filesize: image.length } });
  await completed(phase.id);
  assert.equal(messages().find((item) => item.msgid === phase.id).image.md5sum, expectedMD5);
  const metadataTurn = readJSONL(trace).find((item) => item.method === "turn/start" && item.message === phase.id);
  assert(metadataTurn.text.some((text) => text.includes('"image":{"filesize":' + image.length + '}')));
  assert(metadataTurn.text.every((text) => !text.includes('"md5sum":')));
  mark("仅有元数据的图片也省略 Agent 输入中的 md5sum，保留文件大小");

  if (!realModel) {
    await page.locator("#probe").evaluate((element) => { element.style.background = "#eff2f6"; });
    const cached = await page.locator("#probe").screenshot({ path: cachedImageFile });
    const cachedMD5 = imageMD5(cached);
    const cachedName = path.join(roomDir, "attachments", cachedMD5, lazyFilename);
    const bare = { ...message, msgid: "lazy-image", text: { content: "" }, media_status: "metadata_only",
      image: { media_id: channelMediaID } };
    await emit(bare);
    assert.equal(messages().find((item) => item.msgid === bare.msgid).image.media_id, channelMediaID);
    assert(!fs.existsSync(cachedName));
    assert.deepEqual(readJSONL(imageRequests), []);
    for (const [id, question, result] of [
      ["lazy-first-read", "请读取上一张图中央的六位数字。", visionCode],
      ["lazy-reread", "请复看同一张图右下角的四位数字。", detailCode],
    ]) {
      phase = { id, question, result, pull: true, roomID: room.id, md5sum: cachedMD5 };
      await emit({ ...seed, msgid: id, text: { content: question } });
      await completed(id);
      assert.deepEqual(fs.readFileSync(cachedName), cached);
      if (fs.existsSync(cachedImageFile)) fs.unlinkSync(cachedImageFile);
    }
    const lazyTurns = readJSONL(trace).filter((item) => item.method === "turn/start" && item.message.startsWith("lazy-"));
    assert.deepEqual(lazyTurns.map((item) => item.message), ["lazy-first-read", "lazy-reread"]);
    assert(lazyTurns.every((item) => JSON.stringify(item.types) === '["text"]'));
    assert.deepEqual(readJSONL(imageRequests), [channelMediaID]);
    const lazyReads = providerRequests.filter((item) => item.child && item.phase.startsWith("lazy-") && item.images.length > 0);
    assert.deepEqual(lazyReads.map((item) => item.phase), ["lazy-first-read", "lazy-reread"]);
    assert.notEqual(lazyReads[0].threadId, lazyReads[1].threadId);
    assert.deepEqual(readJSONL(sentLog).slice(-2).map((event) => event.data.text.content), [visionCode, detailCode]);
    mark("裸图只入 Room，追问调用 MCP 按需取图，两个子线程复用原图并经主线程 MCP 回复");

    await emit({ ...bare, msgid: "slow-image", historical: true, image: { media_id: slowMediaID } });
    const response = await fetch("http://127.0.0.1:" + port + "/mcp", {
      method: "POST",
      headers: {
        Authorization: "Bearer " + fs.readFileSync(path.join(home, "mcp-token"), "utf8").trim(),
        "Content-Type": "application/json",
        Accept: "application/json, text/event-stream",
      },
      body: JSON.stringify({
        jsonrpc: "2.0", id: "default-image-timeout", method: "tools/call",
        params: { name: "messages_get_media", arguments: { room_id: room.id, media_id: slowMediaID } },
      }),
      signal: AbortSignal.timeout(12_000),
    });
    assert(response.ok);
    const timeout = await response.json();
    assert.equal(timeout.result?.isError, true, JSON.stringify(timeout));
    assert.match(timeout.result.content[0].text, /context deadline exceeded/);
    assert.deepEqual(readJSONL(imageRequests), [channelMediaID, slowMediaID]);
    mark("未声明 Room 上下文能力时只传媒体参数与暂存目录，调用保留默认超时且无重试");
  }
  if (!realModel) {
    const models = await rpc("ListRoomModels", room.id);
    assert.deepEqual(models.map(m => m.model), [modelID, providerID + "/fixture-second-model"]);
    assert(!fs.existsSync(path.join(isolated, "auth.json")));
    const beforeRestart = JSON.parse(fs.readFileSync(path.join(roomDir, "room.json"))).runtime.threadId;
    await stopApp();
    await startApp();
    await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");
    phase = { id: "api-after-restart", roomID: room.id, plainReply: "API_RESTART_OK" };
    await emit({ ...seed, msgid: phase.id, text: { content: "Reply API_RESTART_OK" } });
    await completed(phase.id);
    assert.equal(JSON.parse(fs.readFileSync(path.join(roomDir, "room.json"))).runtime.threadId, beforeRestart);
    assert(readJSONL(sentLog).some(event => event.data.text.content === "API_RESTART_OK"));
    mark("真实 Codex 无登录且个人 provider 地址不可达时，通过 aicat 调用供应商；重启恢复原会话并显式回复");

    const secondSeed = { ...seed, roomid: "second-api-room", msgid: "second-seed" };
    await emit(secondSeed);
    const secondRoom = (await rpc("ListRooms")).find(r => r.conversation === secondSeed.roomid);
    await rpc("UpdateRoomSettings", secondRoom.id, { ...secondRoom.settings, automatic: true, model: providerID + "/fixture-second-model" });
    phase = { id: "api-second-room", roomID: secondRoom.id, model: "fixture-second-model", plainReply: "SECOND_MODEL_OK" };
    await emit({ ...secondSeed, msgid: phase.id, text: { content: "Reply SECOND_MODEL_OK" } });
    await completed(phase.id);
    assert(readJSONL(sentLog).some(event => event.data.roomid === secondSeed.roomid && event.data.text.content === "SECOND_MODEL_OK"));
    phase = { id: "api-first-room-again", roomID: room.id, plainReply: "FIRST_MODEL_OK" };
    await emit({ ...seed, msgid: phase.id, text: { content: "Reply FIRST_MODEL_OK" } });
    await completed(phase.id);
    assert.equal(JSON.parse(fs.readFileSync(path.join(roomDir, "room.json"))).runtime.threadId, beforeRestart);
    mark("两个 Room 共用 Codex 进程，分别使用各自的供应商模型");

    await assert.rejects(rpc("UpdateRoomSettings", room.id, { ...(await rpc("ReadRoomByID", room.id)).settings, model: "missing/model" }));
    await rpc("SetProviderModels", providerID, ["fixture-second-model"]);
    const requestCount = providerRequests.length;
    await emit({ ...seed, msgid: "disabled-model", text: { content: "must not call model" } });
    const failed = await wait(async () => (await rpc("State")).messageChannels[channel].tasks.find(t => t.trigger.msgid === "disabled-model" && t.status === "failed"));
    assert.match(failed.error, /模型.*不可用/);
    assert.equal(providerRequests.length, requestCount);
    await rpc("SetProviderModels", providerID, [upstreamModel, "fixture-second-model"]);
    mark("未知模型不能保存，停用模型不会退回个人登录或其他模型");
  }
  await page.goto(preview);
  await page.locator("#nav-messages").click();
  await page.locator('[data-room-id="' + room.id + '"]').click();
  await page.locator('#room-drawer-toggle[aria-expanded=false]').click();
  await page.locator("#room-settings").waitFor();
  await page.locator("#room-model option[value=\"" + modelID + "\"]").waitFor({ state: "attached" });
  await wait(async () => await page.locator("#room-model").isEnabled());
  assert.equal(await page.locator("#room-agent").inputValue(), "codex");
  await page.screenshot({ path: path.join(root, "room.png"), fullPage: true });
  report.roomID = room.id;
  report.attachment = { id: attachmentID, filename: eagerFilename, md5sum: expectedMD5 };
  report.task = { id: task.id, status: task.status };
  report.passed = true;
}

main().catch((error) => {
  report.error = error.stack;
  console.error(error);
  process.exitCode = 1;
}).finally(async () => {
  if (browser) await browser.close();
  if (app?.exitCode === null) {
    const exited = once(app, "exit");
    app.kill("SIGTERM");
    const fallback = setTimeout(() => app.kill("SIGKILL"), 6000);
    await exited;
    clearTimeout(fallback);
  }
  if (server) await new Promise((resolve) => server.close(resolve));
  if (log !== undefined) fs.closeSync(log);
  if (!realModel) {
    report.providerRequests = providerRequests;
    if (fixtureErrors.length) report.fixtureErrors = fixtureErrors;
  }
  if (generateImage) fs.rmSync(path.join(home, "providers.json"), { force: true });
  if (fs.existsSync(home)) fs.writeFileSync(reportFile, JSON.stringify(report, null, 2) + "\n", { mode: 0o600 });
  console.log(JSON.stringify({ passed: report.passed, report: reportFile }));
});
