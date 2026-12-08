const fs = require("node:fs"),
  path = require("node:path"),
  readline = require("node:readline"),
  assert = require("node:assert/strict");
const root = path.dirname(process.argv[1]);
const trace = (value) =>
  fs.appendFileSync(
    path.join(root, "codex-trace.jsonl"),
    JSON.stringify({ ...value, pid: process.pid }) + "\n",
  );
const emit = (value) => process.stdout.write(JSON.stringify(value) + "\n");
process.on("exit", (code) => trace({ method: "process/exit", code }));
const threads = new Map(),
  active = new Map();
let seq = 0,
  mcpID = 100;

function roomIDFromInstructions(text) {
  const header = /^roomid: ([0-9a-f]{64})(?:\n|$)/.exec(text);
  assert(header, "missing thread Room ID");
  return header[1];
}

function mcpURL() {
  for (let index = 0; index < process.argv.length; index += 1) {
    const value = process.argv[index];
    if (!value.startsWith("mcp_servers.aicat.url=")) continue;
    return JSON.parse(value.slice("mcp_servers.aicat.url=".length));
  }
  throw new Error("missing aicat MCP URL");
}

async function mcpTool(name, args, thread) {
  trace({ method: "mcp_tool_call", name, args });
  const response = await fetch(mcpURL(), {
    method: "POST",
    headers: {
      Authorization: "Bearer " + process.env.AICAT_MCP_TOKEN,
      "Content-Type": "application/json",
      Accept: "application/json, text/event-stream",
      ...threads.get(thread)?.httpHeaders,
    },
    body: JSON.stringify({
      jsonrpc: "2.0",
      id: ++mcpID,
      method: "tools/call",
      params: { name, arguments: args },
    }),
  });
  const payload = await response.json();
  trace({ method: "mcp_tool_result", name, status: response.status, payload });
  assert.equal(response.status, 200);
  assert(!payload.error && !payload.result?.isError);
  return (
    payload.result?.structuredContent ??
    JSON.parse(payload.result?.content?.[0]?.text ?? "null")
  );
}

function finish(thread) {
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
        text: "ordinary output must not be published",
      },
    },
  });
  emit({
    method: "turn/completed",
    params: { threadId: thread, turn: { id: turn.id, status: "completed" } },
  });
  active.delete(thread);
}

async function reply(thread, content) {
  const turn = active.get(thread);
  if (!turn) return;
  const message = turn.messages.at(-1);
  await mcpTool("messages_send", {
    target_room_id: turn.roomID,
    text: content,
  }, thread);
  finish(thread);
}

async function schedule(thread) {
  const turn = active.get(thread);
  const actions = turn.scheduleActions.shift();
  if (!actions) return reply(thread, "schedule complete");
  await mcpTool(actions.name, { ...actions.arguments, room_id: turn.roomID }, thread);
  return schedule(thread);
}

async function processTrigger(thread) {
  const turn = active.get(thread);
  const message = turn.messages.at(-1);
  const gates = path.join(root, "codex-gates.json");
  if (
    fs.existsSync(gates) &&
    JSON.parse(fs.readFileSync(gates)).includes(message.msgid + (turn.modelSwitchDone ? "-confirmation" : ""))
  ) {
    turn.timer = setTimeout(() => processTrigger(thread), 50);
    return;
  }
  const content = message.text?.content ?? "";
  if (content.startsWith("switch-model:")) {
    const model = content.slice("switch-model:".length);
    if (!turn.modelSwitchDone) {
      const listed = await mcpTool("rooms_models_list", {}, thread);
      assert(listed.items.some(item => item.model === model));
      const changed = await mcpTool("rooms_model_set", { model }, thread);
      assert.deepEqual(changed, {room_id: turn.roomID, model, effective_from: "next_turn"});
      turn.modelSwitchDone = true;
      return processTrigger(thread);
    }
    return reply(thread, "已切换，下一条消息开始使用 " + model);
  }
  if (content.startsWith("schedule-actions:")) {
    turn.scheduleActions = JSON.parse(
      content.slice("schedule-actions:".length),
    );
    return schedule(thread);
  }
  if (content === "ordinary-only") return finish(thread);
  if (content.includes("hold-agent")) return;
  if (content === "forged-target") {
    try {
      await mcpTool("messages_send", {
        target_room_id: "not-a-room",
        text: "forged",
      });
      trace({ method: "forged_target_unexpectedly_accepted" });
    } catch (error) {
      trace({ method: "forged_target_rejected", error: error.message });
    }
    return finish(thread);
  }
  return reply(thread, "MCP reply " + message.msgid);
}

readline.createInterface({ input: process.stdin }).on("line", async (line) => {
  const message = JSON.parse(line),
    params = message.params;
  trace(message);
  if (!message.method) return;
  if (message.method === "initialize") {
    emit({ id: message.id, result: { userAgent: "fixture" } });
    return;
  }
  if (message.method === "initialized") return;
  if (message.method === "model/list") {
    if (fs.existsSync(path.join(root, "codex-models-error"))) {
      emit({id: message.id, error: {code: -1, message: "MODEL_LIST_UNAVAILABLE"}});
      return;
    }
    emit({
      id: message.id,
      result: {
        data: params.cursor
          ? [{ model: "room-b", displayName: "Room B", isDefault: false }]
          : [{ model: "room-a", displayName: "Room A", isDefault: true }],
        nextCursor: params.cursor ? null : "page2",
      },
    });
    return;
  }
  if (["thread/start", "thread/resume"].includes(message.method)) {
    assert(!params.dynamicTools);
    if (params.model === "bad-model") {
      emit({ id: message.id, error: { code: -1, message: "MODEL_UNAVAILABLE" } });
      return;
    }
    const id = params.threadId || "thread-" + process.pid + "-" + ++seq;
    const prefix = "mcp_servers.aicat.http_headers.";
    const httpHeaders = Object.fromEntries(Object.entries(params.config ?? {})
      .filter(([key]) => key.startsWith(prefix)).map(([key, value]) => [key.slice(prefix.length), value]));
    threads.set(id, { cwd: params.cwd, roomID: roomIDFromInstructions(params.developerInstructions), httpHeaders });
    emit({ id: message.id, result: { thread: { id }, model: params.model || "room-a" } });
    return;
  }
  if (message.method === "thread/inject_items") {
    const thread = threads.get(params.threadId);
    assert(thread);
    for (const item of params.items) {
      assert.equal(item.type, "message");
      assert.equal(item.content.length, 1);
      assert.equal(item.content[0].type, "input_text");
      if (item.role === "developer") {
        assert.equal(roomIDFromInstructions(item.content[0].text), thread.roomID);
      } else {
        assert.equal(item.role, "user");
        assert.deepEqual(Object.keys(JSON.parse(item.content[0].text)), ["room_context"]);
      }
    }
    emit({ id: message.id, result: {} });
    return;
  }
  if (message.method === "turn/start") {
    assert.equal(params.input.length, 1);
    assert.equal(params.input[0].type, "text");
    const input = JSON.parse(params.input[0].text);
    assert.deepEqual(Object.keys(input), ["trigger_messages"]);
    const messages = input.trigger_messages;
    const { cwd, roomID } = threads.get(params.threadId);
    const history = fs
      .readFileSync(path.join(cwd, "context/messages.log"), "utf8")
      .trim()
      .split("\n")
      .map(JSON.parse);
    for (const item of messages) {
      assert.equal(
        history.some((row) => row.msgid === item.msgid),
        !item.schedule,
      );
    }
    const id = "turn-" + ++seq;
    active.set(params.threadId, {
      id,
      messages,
      roomID,
      scheduleActions: [],
    });
    emit({ id: message.id, result: { turn: { id } } });
    if (params.model === "rerouted") {
      setTimeout(
        () =>
          emit({
            method: "model/rerouted",
            params: {
              threadId: params.threadId,
              turnId: id,
              fromModel: params.model,
              toModel: "room-a",
              reason: "fixture",
            },
          }),
        30,
      );
    }
    setTimeout(() => processTrigger(params.threadId), 80);
    return;
  }
  if (message.method === "turn/steer") {
    const turn = active.get(params.threadId);
    assert(turn && turn.id === params.expectedTurnId);
    assert.equal(params.input.length, 1);
    assert.equal(params.input[0].type, "text");
    const input = JSON.parse(params.input[0].text);
    assert.deepEqual(Object.keys(input), ["trigger_messages"]);
    turn.messages.push(...input.trigger_messages);
    emit({ id: message.id, result: {} });
    setTimeout(() => processTrigger(params.threadId), 80);
    return;
  }
  if (message.method === "turn/interrupt") {
    clearTimeout(active.get(params.threadId)?.timer);
    active.delete(params.threadId);
    emit({ id: message.id, result: {} });
    return;
  }
  if (message.method === "thread/unsubscribe") {
    threads.delete(params.threadId);
    emit({ id: message.id, result: { status: "unsubscribed" } });
    return;
  }
  if (message.id) emit({ id: message.id, result: {} });
});
