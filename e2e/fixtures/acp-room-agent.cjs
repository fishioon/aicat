const fs = require("node:fs");
const path = require("node:path");
const readline = require("node:readline");
const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
const [root, agent, ...roomArgs] = process.argv.slice(2);
const trace = (event) =>
  fs.appendFileSync(
    path.join(root, "acp.jsonl"),
    JSON.stringify({ agent, ...event }) + "\n",
  );
let sessionId, server, headers;
const model = process.env.AICAT_MODEL ?? agent + "-model";
if (process.env.AICAT_MODEL) {
  assert.equal(process.env.AICAT_MODEL_API, "chat");
  assert.match(process.env.AICAT_MODEL_BASE_URL, /^http:\/\/127\.0\.0\.1:\d+\/v1$/);
}
const settings = {
  configOptions: [
    {
      id: "agent-model",
      type: "select",
      category: "model",
      currentValue: "default",
      options: [{ value: model, name: model }],
    },
  ],
};
const reply = (frame) =>
  process.stdout.write(JSON.stringify({ jsonrpc: "2.0", ...frame }) + "\n");

async function mcp(method, params, id) {
  const response = await fetch(server.url, {
    method: "POST",
    headers,
    body: JSON.stringify({ jsonrpc: "2.0", id, method, params }),
  });
  assert(response.ok, method + " HTTP " + response.status);
  if (id === undefined) return;
  const { result, error } = await response.json();
  assert(!error, error?.message);
  if (method === "initialize") {
    headers["Mcp-Session-Id"] = response.headers.get("mcp-session-id");
    headers["MCP-Protocol-Version"] = result.protocolVersion;
  }
  return result;
}

async function dispatch(method, params) {
  switch (method) {
    case "initialize":
      return {
        protocolVersion: 1,
        agentCapabilities: {
          loadSession: agent === "load",
          sessionCapabilities: agent === "resume" ? { resume: {} } : {},
          mcpCapabilities: { http: true },
        },
      };
    case "session/new":
    case "session/resume":
    case "session/load":
      sessionId = params.sessionId || randomUUID();
      server = params.mcpServers.find((s) => s.name === "aicat");
      assert.deepEqual(
        roomArgs,
        server ? [fs.realpathSync(params.cwd), "room=" + path.basename(params.cwd)] : [],
      );
      if (server) {
        assert.equal(server.type, "http");
        headers = Object.fromEntries(
          server.headers.map((h) => [h.name, h.value]),
        );
        assert.equal(headers["X-Aicat-Room"], path.basename(params.cwd));
        assert(headers.Authorization.startsWith("Bearer "));
        headers.Accept = "application/json, text/event-stream";
        headers["Content-Type"] = "application/json";
        await mcp(
          "initialize",
          {
            protocolVersion: "2025-11-25",
            capabilities: {},
            clientInfo: { name: "acp-fixture", version: "1" },
          },
          1,
        );
        await mcp("notifications/initialized", {});
        const { tools: catalog } = await mcp("tools/list", {}, 2);
        const send = catalog.find((tool) => tool.name === "messages_send");
        assert.deepEqual(Object.keys(send.inputSchema.properties).sort(), ["file", "text"]);
        assert(
          catalog.every(
            (tool) => !tool.outputSchema || tool.outputSchema.type === "object",
          ),
        );
        trace({ method, sessionId, room: path.basename(params.cwd) });
      }
      return { sessionId, ...settings };
    case "session/set_config_option":
      assert.equal(params.configId, "agent-model");
      assert.equal(params.value, model);
      return settings;
    case "session/prompt": {
      assert.equal(params.sessionId, sessionId);
      const text = params.prompt[0].text;
      const messages = JSON.parse(text.split("\n\n").at(-1)).trigger_messages;
      const msg = messages.at(-1).msgid;
      trace({ method, sessionId, msg });
      while (
        msg === "load-first" &&
        !fs.existsSync(path.join(root, "acp-release"))
      ) {
        await new Promise((resolve) => setTimeout(resolve, 40));
      }
      reply({
        method: "session/update",
        params: {
          sessionId,
          update: {
            sessionUpdate: "agent_message_chunk",
            content: { type: "text", text: "ACP ordinary output" },
          },
        },
      });
      const result = await mcp(
        "tools/call",
        {
          name: "messages_send",
          arguments: { text: "ACP reply " + msg },
        },
        3,
      );
      assert(!result.isError);
      return { stopReason: "end_turn" };
    }
    default:
      throw Error("unexpected method " + method);
  }
}

readline.createInterface({ input: process.stdin }).on("line", async (line) => {
  const { jsonrpc, id, method, params } = JSON.parse(line);
  try {
    assert.equal(jsonrpc, "2.0");
    reply({ id, result: await dispatch(method, params) });
  } catch (e) {
    reply({ id, error: { code: -32603, message: e.message } });
  }
});
