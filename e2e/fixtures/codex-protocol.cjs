const fs = require("node:fs"),
  path = require("node:path"),
  assert = require("node:assert/strict");
const root = path.dirname(process.argv[1]);
const trace = (value) =>
  fs.appendFileSync(
    path.join(root, "codex-trace.jsonl"),
    JSON.stringify({ ...value, pid: process.pid }) + "\n",
  );
const emit = (value) => process.stdout.write(JSON.stringify(value) + "\n");
function roomIDFromInstructions(text) {
  const header = /^roomid: ([0-9a-f]{64})(?:\n|$)/.exec(text);
  assert(header, "missing thread Room ID");
  return header[1];
}

function mcpURL() {
  const prefix = "mcp_servers.aicat.url=";
  const arg = process.argv.find((value) => value.startsWith(prefix));
  if (!arg) throw Error("missing aicat MCP URL");
  return JSON.parse(arg.slice(prefix.length));
}

async function callTool(id, name, args, headers) {
  trace({ method: "mcp_tool_call", name, args });
  const response = await fetch(mcpURL(), {
    method: "POST",
    headers: {
      Authorization: "Bearer " + process.env.AICAT_MCP_TOKEN,
      "Content-Type": "application/json",
      Accept: "application/json, text/event-stream",
      ...headers,
    },
    body: JSON.stringify({
      jsonrpc: "2.0",
      id,
      method: "tools/call",
      params: { name, arguments: args },
    }),
  });
  const payload = await response.json();
  trace({ method: "mcp_tool_result", name, status: response.status, payload });
  return { status: response.status, payload };
}

function content(payload) {
  return (
    payload.result?.structuredContent ?? JSON.parse(payload.result?.content?.[0]?.text ?? "null")
  );
}

module.exports = { root, trace, emit, roomIDFromInstructions, callTool, content };
