const fs = require("node:fs");
const path = require("node:path");
const readline = require("node:readline");
const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
const [root, agent] = process.argv.slice(2);
const trace = (event) =>
  fs.appendFileSync(
    path.join(root, "acp.jsonl"),
    JSON.stringify({ agent, ...event }) + "\n",
  );
let sessionId, server;
const model = agent + "-model";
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

async function dispatch(method, params) {
  switch (method) {
    case "initialize":
      return {
        protocolVersion: 1,
        agentCapabilities: {
          loadSession: agent !== "dsh",
          sessionCapabilities: agent === "dsh" ? { resume: {} } : {},
          mcpCapabilities: { http: true },
        },
      };
    case "session/new":
    case "session/resume":
    case "session/load":
      sessionId = params.sessionId || randomUUID();
      server = params.mcpServers.find((s) => s.name === "aicat");
      if (server) {
        assert.equal(server.type, "http");
        const headers = Object.fromEntries(
          server.headers.map((h) => [h.name, h.value]),
        );
        assert.equal(headers["X-Aicat-Room"], path.basename(params.cwd));
        assert(headers.Authorization.startsWith("Bearer "));
        const response = await fetch(server.url, {
          method: "POST",
          headers: {
            ...headers,
            Accept: "application/json, text/event-stream",
            "Content-Type": "application/json",
            "MCP-Protocol-Version": "2025-11-25",
          },
          body: JSON.stringify({
            jsonrpc: "2.0",
            id: 22,
            method: "tools/list",
            params: {},
          }),
        });
        const catalog = (await response.json()).result.tools;
        assert(catalog.some((tool) => tool.name === "messages_send"));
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
      const room = /^roomid: ([a-f0-9]{64})\n/.exec(text)[1];
      const messages = JSON.parse(text.split("\n\n").at(-1)).trigger_messages;
      const msg = messages.at(-1).msgid;
      trace({ method, sessionId, msg });
      while (
        msg === "acp-first" &&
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
      const headers = Object.fromEntries(
        server.headers.map((h) => [h.name, h.value]),
      );
      const response = await fetch(server.url, {
        method: "POST",
        headers: {
          ...headers,
          "Content-Type": "application/json",
          Accept: "application/json, text/event-stream",
        },
        body: JSON.stringify({
          jsonrpc: "2.0",
          id: 1,
          method: "tools/call",
          params: {
            name: "messages_send",
            arguments: { target_room_id: room, text: "ACP reply " + msg },
          },
        }),
      });
      assert.equal(response.status, 200);
      const result = await response.json();
      assert(!result.error && !result.result.isError);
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
