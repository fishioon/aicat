const fs = require("node:fs");
const path = require("node:path");
const http = require("node:http");
const { randomUUID } = require("node:crypto");

function fixtureReply(body) {
  const history = body.contents ?? body.messages;
  const tools = body.contents
    ? (body.tools ?? []).flatMap((t) => t.functionDeclarations ?? [])
    : (body.tools ?? []);
  const tool = tools.find((t) => t.name?.endsWith("messages_send"));
  let tag,
    room,
    replied = false;
  for (const message of history) {
    const content = message.parts ?? message.content;
    const text =
      typeof content === "string"
        ? content
        : content.map((p) => p.text ?? "").join("");
    const trigger = text.match(/"msgid":"(real-[\w-]+-(?:one|two))"/);
    if (trigger) {
      tag = trigger[1];
      room = text.match(/roomid: ([A-Za-z0-9_-]+)/)?.[1];
      replied = false;
    }
    if (
      Array.isArray(content) &&
      content.some((p) => p.functionResponse || p.type === "tool_result")
    )
      replied = true;
  }
  if (tool && tag && room && !replied) {
    return {
      name: tool.name,
      args: { target_room_id: room, text: "Real CLI " + tag },
    };
  }
}

function geminiResponse(response, request, body, call) {
  const schema =
    body.generationConfig?.responseJsonSchema ??
    body.generationConfig?.responseSchema;
  const text = schema
    ? JSON.stringify(
        Object.fromEntries(
          Object.entries(schema.properties ?? {}).map(([key, field]) => [
            key,
            field.enum?.[0] ??
              (field.type.toLowerCase() === "integer" ? 15 : "simple"),
          ]),
        ),
      )
    : "ok";
  const data = JSON.stringify({
    candidates: [
      {
        content: {
          role: "model",
          parts: [call ? { functionCall: call } : { text }],
        },
        finishReason: "STOP",
        index: 0,
      },
    ],
    usageMetadata: {
      promptTokenCount: 100,
      candidatesTokenCount: 20,
      totalTokenCount: 120,
    },
  });
  const stream = request.url.includes("streamGenerateContent");
  response.writeHead(200, {
    "Content-Type": stream ? "text/event-stream" : "application/json",
  });
  response.end(stream ? "data: " + data + "\n\n" : data);
}

function messagesResponse(response, body, call) {
  const block = call
    ? {
        type: "tool_use",
        id: "tool_" + randomUUID(),
        name: call.name,
        input: call.args,
      }
    : { type: "text", text: "ok" };
  const message = {
    id: "msg_" + randomUUID(),
    type: "message",
    role: "assistant",
    model: body.model,
    content: [block],
    stop_reason: call ? "tool_use" : "end_turn",
    stop_sequence: null,
    usage: { input_tokens: 100, output_tokens: 20 },
  };
  if (!body.stream) {
    response.writeHead(200, { "Content-Type": "application/json" });
    return response.end(JSON.stringify(message));
  }
  response.writeHead(200, { "Content-Type": "text/event-stream" });
  const send = (type, fields) =>
    response.write(
      "event: " +
        type +
        "\ndata: " +
        JSON.stringify({ type, ...fields }) +
        "\n\n",
    );
  send("message_start", {
    message: { ...message, content: [], stop_reason: null },
  });
  send("content_block_start", {
    index: 0,
    content_block: call ? { ...block, input: {} } : { type: "text", text: "" },
  });
  send("content_block_delta", {
    index: 0,
    delta: call
      ? { type: "input_json_delta", partial_json: JSON.stringify(call.args) }
      : { type: "text_delta", text: "ok" },
  });
  send("content_block_stop", { index: 0 });
  send("message_delta", {
    delta: { stop_reason: message.stop_reason },
    usage: message.usage,
  });
  send("message_stop", {});
  response.end();
}

async function startRoomAgentModel(root) {
  const server = http.createServer(async (request, response) => {
    try {
      const chunks = [];
      for await (const chunk of request) chunks.push(chunk);
      const body = JSON.parse(Buffer.concat(chunks).toString() || "{}");
      if (body.contents)
        return geminiResponse(response, request, body, fixtureReply(body));
      if (body.messages)
        return messagesResponse(response, body, fixtureReply(body));
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end(JSON.stringify({ data: [], models: [], input_tokens: 100 }));
    } catch (error) {
      response.writeHead(400);
      response.end(error.message);
    }
  });
  await new Promise((resolve, reject) =>
    server.once("error", reject).listen(0, "127.0.0.1", resolve),
  );
  const url = "http://127.0.0.1:" + server.address().port;
  const home = path.join(root, "cli-home");
  fs.mkdirSync(path.join(home, ".gemini"), { recursive: true, mode: 0o700 });
  fs.writeFileSync(
    path.join(home, ".gemini", "settings.json"),
    JSON.stringify({
      security: { auth: { selectedType: "gemini-api-key" } },
      telemetry: { enabled: false },
    }),
  );
  const policy = path.join(home, ".gemini", "aicat.toml");
  fs.writeFileSync(
    policy,
    '[[rule]]\nmcpName = "aicat"\ntoolName = "*"\ndecision = "allow"\npriority = 900\n',
  );
  return {
    server,
    prepareRoom(agent, dir) {
      if (agent !== "claude") return;
      const settings = path.join(dir, ".claude");
      fs.mkdirSync(settings, { recursive: true, mode: 0o700 });
      const allow = ["mcp__aicat__*", `Edit(/${fs.realpathSync(dir)}/**)`];
      fs.writeFileSync(
        path.join(settings, "settings.local.json"),
        JSON.stringify({ permissions: { allow } }),
      );
    },
    acpAgents: {
      claude: { command: "claude-agent-acp" },
      gemini: {
        command: "gemini",
        args: ["--acp", "--policy", policy],
        roomArgs: ["--approval-mode", "auto_edit"],
      },
      dsh: { command: "dsh", args: ["acp"] },
    },
    env: {
      HOME: home,
      PATH: process.env.PATH,
      LANG: "en_US.UTF-8",
      TMPDIR: process.env.TMPDIR || "/tmp",
      DSH_HOME: path.join(home, ".dsh"),
      DEEPSEEK_BASE_URL: url,
      DEEPSEEK_API_KEY: "fixture",
      GOOGLE_GEMINI_BASE_URL: url,
      GEMINI_API_KEY: "fixture",
      GEMINI_CLI_TRUST_WORKSPACE: "true",
      // Keep the MCP stream in the process that the test can shut down.
      GEMINI_CLI_NO_RELAUNCH: "true",
      ANTHROPIC_BASE_URL: url,
      ANTHROPIC_API_KEY: "fixture",
      ENABLE_TOOL_SEARCH: "false",
      CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1",
      DISABLE_AUTOUPDATER: "1",
    },
  };
}

module.exports = { startRoomAgentModel };
