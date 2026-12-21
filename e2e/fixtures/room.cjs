const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
const { DatabaseSync } = require("node:sqlite");
const { sendFixture, accountKey } = require("./channel-control.cjs");
const { roomDesktop, sha256 } = require("../preview.cjs");

function rows(file) {
  return fs.existsSync(file) ? fs.readFileSync(file, "utf8").split("\n").filter(Boolean).map(JSON.parse) : [];
}

function roomRecord(home, id) {
  const db = new DatabaseSync(path.join(home, "rooms.db"), { readOnly: true });
  try {
    const row = db.prepare("SELECT room_id AS id, channel_id AS channel, username, conversation, kind, peer_id, settings_json, runtime_json FROM rooms WHERE room_id = ? AND registered = 1").get(id);
    assert(row, "Missing Room row " + id);
    return {
      id: row.id,
      channel: row.channel,
      username: row.username,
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
  async function tasks(conversation) {
    const r = await room(conversation);
    return (await rpc("ChannelTasks", accountKey(channel,r.username))).filter(t => t.room === conversation && t.username === r.username);
  }
  async function completed(conversation, id, status = "completed") {
    return (await tasks(conversation)).some(t => t.trigger.msgid === id && t.status === status);
  }
  function sent() {
    const dir = path.join(home, "state", "channels", channel);
    return fs.existsSync(dir) ? fs.readdirSync(dir).filter(x => /^[a-f0-9]{64}$/.test(x))
      .flatMap(x => rows(path.join(dir, x, "sent.jsonl"))) : [];
  }
  return { ...desktop, binary, root, home, channel, report, check, emit, list, room, configure, tasks, completed, sent };
}

module.exports = { roomScenario, rows, roomRecord };
