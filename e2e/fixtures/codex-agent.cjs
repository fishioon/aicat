const fs = require("node:fs"),
  path = require("node:path"),
  readline = require("node:readline"),
  assert = require("node:assert/strict");
const { root, trace, emit, roomIDFromInstructions, callTool, content } = require("./codex-protocol.cjs");
const roomMode = process.env.AICAT_CODEX_MODE === "room" || process.argv.includes("--room");
if (roomMode) process.on("exit", (code) => trace({ method: "process/exit", code }));
const threads = new Map(),
  active = new Map();
let seq = 0,
  mcpID = roomMode ? 100 : 1000;

function parseInput(params) {
  assert.equal(params.input.length, 1);
  assert.equal(params.input[0].type, "text");
  const input = JSON.parse(params.input[0].text);
  assert.deepEqual(Object.keys(input), ["trigger_messages"]);
  if (!roomMode) {
    assert(input.trigger_messages.length);
    for (const msg of input.trigger_messages) {
      assert(msg.msgid);
      assert.equal(msg.msgtype, msg.msgid === "incoming-gif" ? "image" : "text");
    }
  }
  return input.trigger_messages;
}

async function mcpTool(name, args, thread) {
  const { status, payload } = await callTool(++mcpID, name, args, threads.get(thread)?.httpHeaders);
  if (roomMode) {
    assert.equal(status, 200);
    assert(!payload.error && !payload.result?.isError);
  } else {
    const failed = status !== 200 || payload.error || payload.result?.isError;
    trace({ method: failed ? "mcp_tool_error" : "mcp_tool_ok", name });
  }
  return content(payload);
}

function completeTurn(thread) {
  const turn = active.get(thread);
  if (!turn) return;
  emit({
    method: "item/completed",
    params: {
      threadId: thread,
      turnId: turn.id,
      item: {
        type: "agentMessage",
        id: "ordinary",
        phase: "final_answer",
        text: roomMode ? "ordinary output must not be published" : "ordinary output must not be forwarded",
      },
    },
  });
  emit({ method: "turn/completed", params: { threadId: thread, turn: { id: turn.id, status: "completed" } } });
  active.delete(thread);
}

async function replyRoom(thread, text) {
  const turn = active.get(thread);
  if (!turn) return;
  await mcpTool("messages_send", { text }, thread);
  completeTurn(thread);
}

async function processRoom(thread) {
  const turn = active.get(thread);
  const msg = turn.messages.at(-1);
  const gates = path.join(root, "codex-gates.json");
  if (fs.existsSync(gates) && JSON.parse(fs.readFileSync(gates)).includes(msg.msgid + (turn.modelSwitchDone ? "-confirmation" : ""))) {
    turn.timer = setTimeout(() => processRoom(thread), 50);
    return;
  }
  const text = msg.text?.content ?? msg.schedule?.prompt ?? "";
  if (text.startsWith("switch-model:")) {
    const reset = text === "switch-model:default";
    const model = reset ? "" : text.slice("switch-model:".length);
    if (!turn.modelSwitchDone) {
      const listed = await mcpTool("rooms_models_list", {}, thread);
      assert(reset || listed.items.some((item) => item.model === model));
      const changed = await mcpTool("rooms_model_set", reset ? { use_default: true } : { model }, thread);
      assert.deepEqual(changed, { room_id: turn.roomID, model, effective_from: "next_turn" });
      turn.modelSwitchDone = true;
      return processRoom(thread);
    }
    return replyRoom(thread, "已切换，下一条消息开始使用 " + model);
  }
  if (text.startsWith("schedule-actions:")) {
    for (const action of JSON.parse(text.slice("schedule-actions:".length))) {
      await mcpTool(action.name, { ...action.arguments, room_id: turn.roomID }, thread);
    }
    return replyRoom(thread, "schedule complete");
  }
  if (text === "ordinary-only") return completeTurn(thread);
  if (text.includes("hold-agent")) return;
  if (text === "forged-target") {
    try {
      await mcpTool("messages_send", { target_room_id: "not-a-room", text: "forged" }, thread);
      trace({ method: "forged_target_unexpectedly_accepted" });
    } catch (error) {
      trace({ method: "forged_target_rejected", error: error.message });
    }
    return completeTurn(thread);
  }
  return replyRoom(thread, "MCP reply " + msg.msgid);
}

async function finishPlain(thread) {
  const turn = active.get(thread);
  if (!turn) return;
  for (let i = turn.next || 0; i < turn.messages.length; i++) {
    turn.next = i + 1;
    const msg = turn.messages[i];
    let text = msg.msgid === "long-response" ? "长🙂\n".repeat(1200) : "Codex reply " + msg.msgid;
    if (msg.msgid === "incoming-gif") {
      const original = fs.readFileSync(path.join(threads.get(thread).cwd, msg.image.path));
      assert.match(original.subarray(0, 6).toString("ascii"), /^GIF8[79]a$/);
      text = "已收到 GIF 原件";
    }
    await mcpTool("messages_send", { text }, thread);
  }
  completeTurn(thread);
}

function schedulePlain(thread) {
  const turn = active.get(thread);
  clearTimeout(turn.timer);
  if (!turn.messages.some((m) => m.text.content.includes("hold-agent"))) {
    turn.timer = setTimeout(() => finishPlain(thread), 100);
  }
}

readline.createInterface({ input: process.stdin }).on("line", async (line) => {
  const message = JSON.parse(line),
    params = message.params;
  if (!["turn/start", "turn/steer"].includes(message.method)) trace(message);
  if (!message.method || message.method === "initialized") return;
  if (message.method === "initialize") return emit({ id: message.id, result: { userAgent: "fixture" } });
  if (process.argv.includes("--forced-login-method")) {
    assert(process.env.CODEX_HOME.endsWith(path.join("agents", "codex", "account")));
    assert(process.argv.includes('model_provider="openai"'));
    assert(!process.argv.some(arg => /model_catalog_json|model_providers.aicat/.test(arg)));
    const signedOut = path.join(process.env.CODEX_HOME, "signed-out");
    if (message.method === "account/read") {
      const account = fs.existsSync(signedOut) ? null : { type: "chatgpt" };
      return emit({ id: message.id, result: { account } });
    }
    if (message.method === "account/logout") {
      fs.writeFileSync(signedOut, "");
      return emit({ id: message.id, result: {} });
    }
    if (message.method === "account/login/start") {
      if (fs.existsSync(path.join(process.env.CODEX_HOME, "hold-login"))) return;
      return emit({ id: message.id, error: { code: -1, message: "fixture sign-in disabled" } });
    }
    if (message.method === "model/list") {
      assert.equal(params.includeHidden, false);
      const first = { model: "account-a", displayName: "Account Alpha", isDefault: true };
      const result = params.cursor === "more"
        ? { data: [first, { model: "account-b", displayName: "Account Beta" }] }
        : { data: [first, { model: "hidden", hidden: true }], nextCursor: "more" };
      return emit({ id: message.id, result });
    }
    if (message.method.startsWith("thread/")) assert.equal(params.modelProvider, undefined);
  }
  if (["thread/start", "thread/resume"].includes(message.method)) {
    assert(!params.dynamicTools);
    if (!roomMode) {
      assert.equal(params.permissions, "aicat-room");
      assert.equal(params.approvalPolicy, "never");
    } else if (params.model === "fixture/bad-model") {
      return emit({ id: message.id, error: { code: -1, message: "MODEL_UNAVAILABLE" } });
    }
    const id = params.threadId || "thread-" + process.pid + "-" + ++seq;
    const prefix = "mcp_servers.aicat.http_headers.";
    const httpHeaders = Object.fromEntries(
      Object.entries(params.config ?? {}).filter(([k]) => k.startsWith(prefix)).map(([k, v]) => [k.slice(prefix.length), v]),
    );
    threads.set(id, { cwd: params.cwd, roomID: roomIDFromInstructions(params.developerInstructions), httpHeaders });
    return emit({ id: message.id, result: roomMode ? { thread: { id }, model: params.model || "room-a" } : { thread: { id } } });
  }
  if (message.method === "thread/inject_items") {
    const thread = threads.get(params.threadId);
    assert(thread);
    if (roomMode) {
      for (const item of params.items) {
        assert.equal(item.type, "message");
        assert.equal(item.content.length, 1);
        assert.equal(item.content[0].type, "input_text");
        if (item.role === "developer") assert.equal(roomIDFromInstructions(item.content[0].text), thread.roomID);
        else {
          assert.equal(item.role, "user");
          assert.deepEqual(Object.keys(JSON.parse(item.content[0].text)), ["room_context"]);
        }
      }
    }
    return emit({ id: message.id, result: {} });
  }
  if (message.method === "turn/start") {
    if (!roomMode) assert(!active.has(params.threadId));
    const messages = parseInput(params);
    const { cwd, roomID } = threads.get(params.threadId);
    const history = fs.readFileSync(path.join(cwd, "context/messages.log"), "utf8").trim().split("\n").map(JSON.parse);
    for (const item of messages) assert.equal(history.some((row) => row.msgid === item.msgid), !item.schedule);
    const id = "turn-" + ++seq;
    active.set(params.threadId, { id, messages, roomID });
    trace({ ...message, roomID, turnId: id });
    emit({ id: message.id, result: { turn: { id } } });
    if (roomMode) {
      if (params.model === "fixture/rerouted") {
        setTimeout(() => emit({
          method: "model/rerouted",
          params: { threadId: params.threadId, turnId: id, fromModel: params.model, toModel: "room-a", reason: "fixture" },
        }), 30);
      }
      return setTimeout(() => processRoom(params.threadId), 80);
    }
    if (messages.some((m) => m.msgid === "oversized-agent")) {
      return emit({ method: "fixture/oversized", params: { text: "x".repeat(17 * 1024 * 1024) } });
    }
    if (messages.some((m) => m.text.content.includes("tool-check"))) {
      try {
        await mcpTool("messages_send", { target_room_id: "unauthorized-room", text: "forbidden" }, params.threadId);
      } catch (error) {
        trace({ method: "forbidden_send_rejected", error: error.message });
      }
      return finishPlain(params.threadId);
    }
    return schedulePlain(params.threadId);
  }
  if (message.method === "turn/steer") {
    const turn = active.get(params.threadId);
    assert(turn && turn.id === params.expectedTurnId);
    turn.messages.push(...parseInput(params));
    trace({ ...message, roomID: turn.roomID, turnId: turn.id });
    emit({ id: message.id, result: {} });
    return roomMode ? setTimeout(() => processRoom(params.threadId), 80) : schedulePlain(params.threadId);
  }
  if (message.method === "turn/interrupt") {
    clearTimeout(active.get(params.threadId)?.timer);
    active.delete(params.threadId);
    return emit({ id: message.id, result: {} });
  }
  if (roomMode && message.method === "thread/unsubscribe") {
    threads.delete(params.threadId);
    return emit({ id: message.id, result: { status: "unsubscribed" } });
  }
  if (roomMode) {
    if (message.id) emit({ id: message.id, result: {} });
  } else {
    assert.fail("unexpected method: " + message.method);
  }
});
