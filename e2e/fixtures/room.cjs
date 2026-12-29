const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
const { DatabaseSync } = require("node:sqlite");
const { sendFixture } = require("./channel-control.cjs");
const { roomDesktop, sha256 } = require("../lib/harness.cjs");

function rows(file) {
  return fs.existsSync(file) ? fs.readFileSync(file, "utf8").split("\n").filter(Boolean).map(JSON.parse) : [];
}

function failures(home) {
  const file = path.join(home, "logs", "aicat.log");
  if (!fs.existsSync(file)) return [];
  const events = fs.readFileSync(file, "utf8").split('msg="aicat ready at"').at(-1).split("\n");
  return events.filter(line => line.includes('msg="room agent turn failed"')).map(line => {
    const fields = {};
    for (const [, key, value] of line.matchAll(/(\w+)=("(?:[^"\\]|\\.)*"|\S+)/g))
      fields[key] = value.startsWith('"') ? JSON.parse(value) : value;
    return fields;
  });
}

function roomRecord(home, id, stateDir = "state") {
  const db = new DatabaseSync(path.join(home, stateDir, "rooms.db"), { readOnly: true });
  try {
    const row = db.prepare("SELECT room_id AS id, channel_id AS channel, account_id, conversation, kind, peer_id, settings_json, runtime_json FROM rooms WHERE room_id = ? AND registered = 1").get(id);
    assert(row, "Missing Room row " + id);
    return {
      id: row.id,
      channel: row.channel,
      accountId: row.account_id,
      conversation: row.conversation,
      kind: row.kind,
      peer_id: row.peer_id,
      settings: row.settings_json ? JSON.parse(row.settings_json) : undefined,
      runtime: row.runtime_json ? JSON.parse(row.runtime_json) : undefined,
    };
  } finally {
    db.close();
  }
}

function roomScenario(name, { channel = "fixture.room-channel", sender = "peer", timeout, coverage } = {}) {
  const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
  const root = path.resolve(process.argv[3] || "build/" + name + "-" + Date.now());
  const home = path.join(root, "home");
  assert(!fs.existsSync(root), "Use a fresh output directory");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  const report = { passed: false, checks: [], command: process.argv, binarySHA256: sha256(binary), coverage };
  const desktop = roomDesktop(binary, root, home, timeout);
  const { rpc } = desktop;

  function check(label, condition = true) {
    assert(condition, label);
    report.checks.push(label);
    console.log("PASS", label);
  }
  function emit(roomid, msgid, text = msgid, extra = {}, target = channel) {
    return sendFixture(home, target, { message: {
      roomid, msgid, from: sender, msgtype: "text", msgtime: Date.now(), text: { content: text }, ...extra,
    } });
  }
  const list = () => rpc("ListRooms");
  async function room(conversation) {
    const row = (await list()).find(r => r.channel === channel && r.conversation === conversation);
    assert(row, "Missing Room " + conversation);
    return rpc("ReadRoomByID", row.id);
  }
  async function configure(conversation, patch) {
    const r = await room(conversation);
    await rpc("UpdateRoomSettings", r.id, patch);
    return r.id;
  }
  const trace = () => rows(path.join(root, "codex-trace.jsonl"));
  let offset = 0;
  async function executions(conversation) {
    const { id } = await room(conversation);
    const events = trace().slice(offset);
    const results = new Map(events.filter(e => e.method === "turn/completed")
      .map(e => [e.pid + "/" + e.params.turn.id, e.params.turn.status]));
    const inputs = events.filter(e => e.roomID === id && e.turnId).flatMap(e => {
      const status = results.get(e.pid + "/" + e.turnId) ?? "running";
      return JSON.parse(e.params.input[0].text).trigger_messages.map(m => ({ message: m.msgid, status }));
    });
    return inputs.concat(failures(home).filter(e => e.room_id === id));
  }
  async function completed(conversation, id, status = "completed") {
    return (await executions(conversation)).findLast(event => event.message === id)?.status === status;
  }
  function sent() {
    const dir = path.join(home, "state", "channels", channel);
    return fs.existsSync(dir) ? fs.readdirSync(dir).filter(x => /^[a-f0-9]{64}$/.test(x))
      .flatMap(x => rows(path.join(dir, x, "sent.jsonl"))) : [];
  }
  return { ...desktop, start(...args) { offset = trace().length; return desktop.start(...args); }, binary, root, home, channel, report, check, emit, list, room, configure, executions, completed, sent };
}

module.exports = { failures, roomScenario, rows, roomRecord };
