const fs = require("node:fs"),
  path = require("node:path"),
  assert = require("node:assert/strict");
const root = path.dirname(process.argv[1]);
const trace = (value) =>
  fs.appendFileSync(
    path.join(root, "codex-trace.jsonl"),
    JSON.stringify({ ...value, pid: process.pid }) + "\n",
  );
function emit(value) {
  if (value.method === "turn/completed") trace(value);
  process.stdout.write(JSON.stringify(value) + "\n");
}
function roomIDFromInstructions(text) {
  const header = /^roomid: ([A-Za-z0-9_-]+)(?:\n|$)/.exec(text);
  assert(header, "missing thread Room ID");
  return header[1];
}

function mcpURL() {
  const prefix = "mcp_servers.aicat.url=";
  const arg = process.argv.find((value) => value.startsWith(prefix));
  if (!arg) throw Error("missing aicat MCP URL");
  return JSON.parse(arg.slice(prefix.length));
}

const mcpSessions = new Map();

async function ensureSession(url, headers) {
  const key = headers.Authorization || "";
  if (mcpSessions.has(key)) return mcpSessions.get(key);
  const res = await fetch(url, {
    method: "POST",
    headers,
    body: JSON.stringify({
      jsonrpc: "2.0",
      id: "init-" + mcpSessions.size,
      method: "initialize",
      params: { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "codex-fixture", version: "1" } },
    }),
  });
  const sid = res.headers.get("mcp-session-id") || "";
  if (res.status === 200 && sid) mcpSessions.set(key, sid);
  return sid;
}

async function callTool(id, name, args, headers) {
  trace({ method: "mcp_tool_call", name, args });
  const url = mcpURL();
  const baseHeaders = {
    ...(process.env.AICAT_MCP_TOKEN ? { Authorization: "Bearer " + process.env.AICAT_MCP_TOKEN } : {}),
    "Content-Type": "application/json",
    Accept: "application/json, text/event-stream",
    ...headers,
  };
  const sid = await ensureSession(url, baseHeaders);
  const response = await fetch(url, {
    method: "POST",
    headers: {
      ...baseHeaders,
      ...(sid ? { "Mcp-Session-Id": sid } : {}),
    },
    body: JSON.stringify({
      jsonrpc: "2.0",
      id,
      method: "tools/call",
      params: { name, arguments: args },
    }),
  });
  const payload = response.ok ? await response.json() : { error: await response.text() };
  trace({ method: "mcp_tool_result", name, status: response.status, payload });
  return { status: response.status, payload };
}

function content(payload) {
  return (
    payload.result?.structuredContent ?? JSON.parse(payload.result?.content?.[0]?.text ?? "null")
  );
}

module.exports = { root, trace, emit, roomIDFromInstructions, callTool, content };
