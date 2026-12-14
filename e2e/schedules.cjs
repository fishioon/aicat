const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { execFileSync } = require("node:child_process");
const { freePort, sleep: pause } = require("./lib/harness.cjs");
const { createMCPClient } = require("./lib/mocks.cjs");
const { createRegistry } = require("./fixtures/channel-registry.cjs");
const { roomScenario, rows } = require("./fixtures/room.cjs");

const realAgent = process.argv[4] === "real-agent";
if (realAgent && (!process.env.AICAT_TEST_PROVIDER_URL || !process.env.AICAT_TEST_PROVIDER_KEY || !process.env.AICAT_TEST_MODEL)) {
  throw Error("real-agent requires AICAT_TEST_PROVIDER_URL, AICAT_TEST_PROVIDER_KEY and AICAT_TEST_MODEL");
}
const { root, home, report, check, channel, start, stop, rpc, wait, emit, list, room, configure, tasks, completed, sent } = roomScenario("schedules", {
  coverage: "Real Bun NPM installation, stdio channel protocol, Room storage/dispatch, authenticated HTTP MCP and real minute cron boundaries.",
});

let registry, portNum;
const transcript = [];
async function tool(name, args = {}, auth = true, method = "tools/call") {
  const token = auth ? fs.readFileSync(path.join(home, "mcp-token"), "utf8").trim() : "";
  const mcp = createMCPClient(portNum, token);
  const res = await mcp.rpc(method, method === "tools/call" ? { name, arguments: args } : {}, { auth });
  const result = res.status === 200 ? res.json : { httpStatus: res.status };
  transcript.push({ method, name, args, response: result });
  return result;
}
const receipt = (r) => { assert(!r.error && !r.result?.isError, JSON.stringify(r)); return r.result?.structuredContent || JSON.parse(r.result.content[0].text); };
const spec = (name, delay = 4000) => ({ name, prompt: "执行 " + name, at: new Date(Date.now() + delay).toISOString(), enabled: true });
const set = (room_id, id, schedule) => tool("schedules_set", { room_id, id, schedule }).then(receipt);
const schedules = (room_id) => tool("schedules_list", { room_id }).then((r) => receipt(r).items);
const remove = (room_id, id) => tool("schedules_delete", { room_id, id }).then(receipt);
const trace = () => rows(path.join(root, "codex-trace.jsonl"));
const occurrencesIn = (roomID, id) => {
  const file = path.join(home, "logs", "aicat.log");
  if (!fs.existsSync(file)) return [];
  return fs.readFileSync(file, "utf8").split("\n")
    .filter((l) => l.includes('msg="room schedule triggered"') && l.includes(` room_id=${roomID} `) && l.includes(` schedule=${id} `))
    .map((l) => ({ msgid: / trigger=(\S+)/.exec(l)[1], scheduled_for: / scheduledFor=(\S+)/.exec(l)[1] }));
};
const occurrences = async (conv, id) => occurrencesIn((await room(conv)).id, id);
const trigger = async (conv, msgid) => (await tasks(conv)).find((t) => t.trigger.msgid === msgid);
const delivered = async (conv, id) => { const ms = await occurrences(conv, id); return ms.length && await completed(conv, ms.at(-1).msgid); };
const agentActions = async (conv, id, actions) => { await emit(conv, id, "schedule-actions:" + JSON.stringify(actions)); await wait(() => completed(conv, id)); };

(async () => {
  try {
    require("./fixtures/room-provider.cjs").seedRoomProvider(home);
    portNum = await freePort();
    const codex = require("./fixtures/codex-launcher.cjs").installCodex(root);
    if (realAgent) {
      const realBinary = process.env.AICAT_CODEX_BINARY || execFileSync("which", ["codex"], { encoding: "utf8" }).trim();
      const isolatedCodex = path.join(root, "codex-home");
      fs.mkdirSync(isolatedCodex, { mode: 0o700 });
      fs.writeFileSync(path.join(isolatedCodex, "config.toml"), 'model = "gpt-6.1-sol"\nmodel_reasoning_effort = "low"\n');
      const bridge = path.join(root, "codex-bridge.cjs");
      fs.writeFileSync(bridge, `const fs=require('node:fs'),rl=require('node:readline'),{spawn}=require('node:child_process');const c=spawn(${JSON.stringify(realBinary)},process.argv.slice(2),{env:{...process.env,CODEX_HOME:${JSON.stringify(isolatedCodex)}},stdio:['pipe','pipe','inherit']});const log=(d,l)=>{try{fs.appendFileSync(${JSON.stringify(path.join(root, "real-codex-trace.jsonl"))},JSON.stringify({direction:d,...JSON.parse(l)})+'\\n')}catch{}};rl.createInterface({input:process.stdin}).on('line',l=>{log('request',l);c.stdin.write(l+'\\n')});rl.createInterface({input:c.stdout}).on('line',l=>{log('response',l);process.stdout.write(l+'\\n')});c.on('exit',x=>process.exit(x||0));`);
      require("./fixtures/codex-launcher.cjs").writeLauncher(codex, bridge);
      Object.assign(report, { codexVersion: execFileSync(realBinary, ["--version"], { encoding: "utf8" }).trim(), realCodex: true, realModel: true });
    }
    fs.writeFileSync(path.join(home, "aicat.yaml"), JSON.stringify({ ui: { language: "zh-Hans", theme: "light" }, gateway: { addr: "127.0.0.1:" + portNum }, systemProxy: { enabled: false }, extensions: { traffic: { enabled: false } }, messageExecution: { codexBinary: codex } }));
    fs.writeFileSync(path.join(root, "os-state.json"), JSON.stringify({ services: [], trusted: true, recordProxyWrites: true }));
    registry = await createRegistry(root,
      { name: "@fixture/room-channel", version: "1.0.0", type: "module", aicat: { api: 3, id: channel, entry: "index.mjs", identityFields: ["account"], fields: [{ key: "account", type: "string", required: true, label: "账号" }], capabilities: { send: true }, room: { trigger: { chat: { enabled: true }, regex: { enabled: true, pattern: ".*" } } } } },
      `import {fixtureChannel} from './channel-control.cjs';import fs from 'node:fs';import path from 'node:path';export function createChannel(api){return fixtureChannel(api,{open(){return {opened:true}},close(){},async receive(q){if(q?.message)await api.publish([q.message]);return {}},send(e){fs.appendFileSync(path.join(api.stateDirectory,'sent.jsonl'),JSON.stringify(e)+'\\n');return {confirmation:'fixture_platform',chatId:e.data.roomid}}})}`,
      { control: true });
    await start();
    await rpc("InstallChannelPackage", { id: channel, name: "定时渠道夹具", package: "@fixture/room-channel", version: "1.0.0", format: "aicat", registry: registry.url, publisher: "fixture", summary: "定时任务协议验收" });
    await rpc("ConfigureMessageChannel", channel, { accountId: "", secret: "", values: { account: "account-a" } });
    await rpc("SetExtensionEnabled", channel, true);
    await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");
    await emit("chat-a", "seed-a"); await emit("chat-b", "seed-b");
    const a = await room("chat-a"), b = await room("chat-b");

    if (realAgent) {
      const pid = await rpc("SaveProvider", { name: "Schedule test provider", baseUrl: process.env.AICAT_TEST_PROVIDER_URL, key: process.env.AICAT_TEST_PROVIDER_KEY });
      await configure("chat-a", { automatic: true, prompt: "这是隔离的定时工具验收。只使用 aicat MCP 的 schedules_set、schedules_list、schedules_delete 和 messages_send，不调用 shell 或其他工具，不访问外部消息渠道。发送时使用当前 thread 的 roomid 作为 target_room_id。按用户要求实际操作，不能只描述步骤。", model: pid + "/" + process.env.AICAT_TEST_MODEL });
      const realDone = (id) => wait(async () => { const t = (await tasks("chat-a")).find((x) => x.trigger.msgid === id); if (t && ["failed", "unknown"].includes(t.status)) throw Error(JSON.stringify(t)); return t?.status === "completed"; }, 180000);
      await emit("chat-a", "real-create", "请为当前 Room 创建一条每日总结规则，id 固定为 real-daily，name 为每日总结，prompt 为总结本 Room 当天的讨论并通过 messages_send 发到当前 thread 的 roomid 指定的 Room，cron 为 0 18 * * *，timezone 为 Asia/Taipei，enabled 为 true。创建后调用 schedules_list 核对，保留规则，然后通过 messages_send 正式回复 REAL_SCHEDULE_CREATED。");
      await realDone("real-create");
      const created = (await schedules(a.id)).find((x) => x.id === "real-daily");
      assert(created?.schedule.enabled && created.schedule.cron === "0 18 * * *" && created.schedule.timezone === "Asia/Taipei");
      assert(sent().some((x) => x.data.text.content.includes("REAL_SCHEDULE_CREATED")));
      await emit("chat-a", "real-remove", "请先用 schedules_set 将 real-daily 这条规则停用（保留它的名称、prompt、cron 和 timezone），再用 schedules_list 核对 enabled 为 false，然后用 schedules_delete 删除它，再调用 schedules_list 确认列表为空。最后通过 messages_send 正式回复 REAL_SCHEDULE_DELETED。");
      await realDone("real-remove");
      assert.equal((await schedules(a.id)).length, 0);
      assert(sent().some((x) => x.data.text.content.includes("REAL_SCHEDULE_DELETED")));
      check("real Codex model creates, pauses, lists and deletes schedules");
      report.passed = true; return;
    }

    await configure("chat-a", { automatic: true, model: "fixture/room-a" });
    await configure("chat-b", { automatic: true, model: "fixture/room-b" });
    const listed = await tool("", {}, true, "tools/list");
    for (const name of ["schedules_set", "schedules_list", "schedules_delete"]) assert(listed.result.tools.some((t) => t.name === name));
    assert.equal((await tool("schedules_list", { room_id: a.id }, false)).httpStatus, 401);
    const invalid = [
      { ...spec("invalid"), at: "2026-11-15T12:00:00" }, { ...spec("invalid"), at: "2000-01-01T00:00:00Z" },
      { ...spec("invalid"), cron: "* * * * *", timezone: "Asia/Taipei" }, { name: "invalid", prompt: "x", cron: "* * * * *", enabled: true },
      { name: "invalid", prompt: "x", cron: "* * * * * *", timezone: "UTC", enabled: true }, { name: "invalid", prompt: "x", cron: "0 0 31 2 *", timezone: "UTC", enabled: true },
      { name: "invalid", prompt: "x", cron: "* * * * *", timezone: "Invalid/Zone", enabled: true },
    ];
    for (const s of invalid) assert((await tool("schedules_set", { room_id: a.id, id: "invalid", schedule: s })).result.isError);
    assert.equal((await schedules(a.id)).length, 0);
    check("MCP schedule tools auth & validation");

    const once = spec("单次总结", 5000);
    await agentActions("chat-a", "create-once", [{ name: "schedules_set", arguments: { id: "once", schedule: once } }, { name: "schedules_list", arguments: {} }]);
    assert.equal((await schedules(a.id))[0].schedule.name, once.name);
    assert.equal((await schedules(b.id)).length, 0);
    assert(!("dynamicTools" in trace().find((x) => x.method === "thread/start").params));
    for (const name of ["schedules_set", "schedules_list"]) assert(trace().some((x) => x.method === "mcp_tool_call" && x.name === name));
    await agentActions("chat-a", "forged-room", [{ name: "schedules_set", arguments: { room_id: b.id, id: "forged", schedule: { ...spec("forged"), enabled: false } } }]);
    assert.equal((await schedules(b.id)).length, 0);

    await configure("chat-a", { trigger: { chat: { enabled: true }, regex: { enabled: false, pattern: "" } } });
    await wait(() => delivered("chat-a", "once"));
    const onceMsg = (await occurrences("chat-a", "once"))[0];
    const onceTask = await trigger("chat-a", onceMsg.msgid);
    const recent = await rpc("RecentMessages", channel);
    assert.equal(recent.find(r => r.id === onceMsg.msgid).taskStatus, "completed");
    assert.equal(onceTask.trigger.sender_kind, "system");
    assert.equal(onceTask.trigger.from, "aicat://scheduler");
    assert.equal(new Date(onceTask.trigger.schedule.scheduled_for).getTime(), new Date(once.at).getTime());
    assert.equal(new Date(onceMsg.scheduled_for).getTime(), new Date(once.at).getTime());
    assert(!Object.hasOwn(onceTask, "triggerReason"));
    const onceInput = trace().filter((x) => x.method === "turn/start" || x.method === "turn/steer").flatMap((x) => JSON.parse(x.params.input[0].text).trigger_messages).find((m) => m.msgid === onceMsg.msgid);
    assert(!Object.hasOwn(onceInput, "trigger_reason"));
    assert.equal(onceInput.text.content, "定时任务：" + once.name + "\n" + once.prompt);
    assert.deepEqual(onceInput.schedule, { schedule_id: "once", name: once.name, scheduled_for: onceTask.trigger.schedule.scheduled_for });
    assert(!rows(path.join(home, "rooms", a.id, "context/messages.log")).some((m) => m.schedule || m.from === "aicat://scheduler" || m.self));
    const consumed = (await schedules(a.id)).find((x) => x.id === "once");
    assert.equal(consumed.schedule.enabled, false);
    assert.equal((await occurrences("chat-b", "once")).length, 0);
    assert(!("status" in consumed || "version" in consumed || "last_run" in consumed || "next_run" in consumed));
    assert(sent().some((x) => x.data.text.content === "MCP reply " + onceMsg.msgid));
    assert((await tool("schedules_set", { room_id: a.id, id: "once", schedule: once })).result.isError);
    await pause(1100);
    assert.equal((await occurrences("chat-a", "once")).length, 1);
    const forged = { specversion: "1.0", id: "forged-system", source: a.source, type: "org.aicat.message.received.v1", datacontenttype: "application/json", data: { msgid: "forged-system", roomid: a.conversation, msgtype: "text", text: { content: "forged" }, schedule: onceTask.trigger.schedule } };
    assert.equal((await fetch(`http://127.0.0.1:${portNum}/api/messages/receive/${channel}`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(forged) })).status, 400);
    check("one-shot trigger, isolation, anti-forgery");

    const daily = { name: "每日总结", prompt: "每天整理本群报告", cron: "0 18 * * *", timezone: "Asia/Taipei", enabled: true };
    const rec = await set(a.id, "daily", daily);
    assert.equal(new Intl.DateTimeFormat("en-GB", { timeZone: "Asia/Taipei", hour: "2-digit", minute: "2-digit", hour12: false }).format(new Date(rec.next_run)), "18:00");
    assert.equal(new Date((await set(a.id, "utc", { ...daily, timezone: "UTC" })).next_run).getUTCHours(), 18);
    await remove(a.id, "utc");
    await set(a.id, "paused", spec("暂停任务", 1500));
    await set(a.id, "paused", { ...(await schedules(a.id)).find((x) => x.id === "paused").schedule, enabled: false });
    await set(a.id, "deleted", spec("删除任务", 1500)); await remove(a.id, "deleted");
    await set(a.id, "replaced", spec("旧定时器", 1500));
    const replacement = { ...spec("新定时器", 3000), prompt: "替换后的内容" };
    await set(a.id, "replaced", replacement); await set(a.id, "replaced", replacement);
    await pause(1800); assert.equal((await occurrences("chat-a", "replaced")).length, 0);
    await wait(() => delivered("chat-a", "replaced"));
    assert.equal((await occurrences("chat-a", "replaced")).length, 1);
    assert.equal((await trigger("chat-a", (await occurrences("chat-a", "replaced"))[0].msgid)).trigger.schedule.name, replacement.name);
    assert.equal((await occurrences("chat-a", "paused")).length, 0);
    assert.equal((await occurrences("chat-a", "deleted")).length, 0);
    await configure("chat-a", { trigger: { chat: { enabled: true }, regex: { enabled: true, pattern: ".*" } } });
    await agentActions("chat-a", "modify-task", [{ name: "schedules_set", arguments: { id: "agent-managed", schedule: spec("待修改", 12000) } }]);
    await agentActions("chat-a", "modify-task-2", [{ name: "schedules_set", arguments: { id: "agent-managed", schedule: { ...spec("已修改", 12000), enabled: false } } }, { name: "schedules_delete", arguments: { id: "agent-managed" } }]);
    assert(!(await schedules(a.id)).some((x) => x.id === "agent-managed"));

    const sentBefore = sent().length;
    await set(a.id, "send", { ...spec("报告外发", 1500), prompt: "send:总结本群并发送报告" });
    await wait(() => delivered("chat-a", "send"));
    assert.equal(sent().length, sentBefore + 1);
    assert.equal((await trigger("chat-a", (await occurrences("chat-a", "send"))[0].msgid)).trigger.schedule.schedule_id, "send");
    await set(a.id, "automatic-off", spec("关闭自动处理", 1500));
    await configure("chat-a", { automatic: false }); await pause(1800);
    assert.equal((await schedules(a.id)).find((x) => x.id === "automatic-off").schedule.enabled, false);
    await configure("chat-a", { automatic: true }); await pause(1100);
    assert.equal((await occurrences("chat-a", "automatic-off")).length, 0);
    await set(a.id, "channel-off", spec("关闭渠道", 1500));
    await rpc("SetExtensionEnabled", channel, false); await pause(1800);
    await rpc("SetExtensionEnabled", channel, true);
    await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");
    await pause(1100); assert.equal((await occurrences("chat-a", "channel-off")).length, 0);
    assert(!rows(path.join(home, "rooms", a.id, "context/messages.log")).some((m) => m.schedule || m.from === "aicat://scheduler" || m.self));
    check("tz cron, replace/pause/delete, send, disabled skips");

    const minute = { name: "周期验收", prompt: "周期总结", cron: "* * * * *", timezone: "UTC", enabled: true };
    const minuteDue = new Date((await set(a.id, "minute", minute)).next_run).getTime();
    await set(b.id, "skip-minute", minute); await configure("chat-b", { automatic: false });
    await set(a.id, "paused-minute", { ...minute, enabled: false });
    await set(a.id, "deleted-minute", minute); await remove(a.id, "deleted-minute");
    await wait(() => delivered("chat-a", "minute"), 70000);
    const firstMin = (await occurrences("chat-a", "minute"))[0];
    assert.equal(new Date(firstMin.scheduled_for).getTime(), minuteDue);
    assert(new Date((await schedules(a.id)).find((x) => x.id === "minute").next_run).getTime() > minuteDue);
    assert.equal((await occurrences("chat-a", "minute")).length, 1);
    assert.equal((await occurrences("chat-a", "paused-minute")).length, 0);
    assert.equal((await occurrences("chat-a", "deleted-minute")).length, 0);
    await configure("chat-b", { automatic: true }); await pause(1100);
    assert.equal((await occurrences("chat-b", "skip-minute")).length, 0);
    await remove(a.id, "minute"); await remove(b.id, "skip-minute");

    await set(a.id, "restart-future", spec("重启后未来触发", 6000));
    await set(a.id, "restart-missed", spec("离线错过", 1500));
    await stop(); await pause(1800); await start();
    await wait(() => delivered("chat-a", "restart-future"));
    assert.equal((await occurrences("chat-a", "restart-missed")).length, 0);
    assert.equal((await occurrences("chat-a", "once")).length, 1);
    assert((await schedules(a.id)).some((x) => x.id === "daily"));

    const missedDue = new Date((await set(a.id, "offline-minute", minute)).next_run).getTime();
    await stop(); await pause(Math.max(0, missedDue - Date.now()) + 300); await start();
    await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");
    await pause(1100);
    assert.equal((await occurrences("chat-a", "offline-minute")).length, 0);
    assert(new Date((await schedules(a.id)).find((x) => x.id === "offline-minute").next_run).getTime() > missedDue);
    await remove(a.id, "offline-minute");

    await set(a.id, "account-bound", spec("旧账号任务", 2000));
    await rpc("SetExtensionEnabled", channel, false);
    await rpc("ConfigureMessageChannel", channel, { accountId: "", secret: "", values: { account: "account-b" } });
    await rpc("SetExtensionEnabled", channel, true);
    await wait(async () => (await rpc("State")).messageChannels[channel].phase === "connected");
    await emit("chat-a", "new-account-seed"); await pause(2300);
    const newRoom = (await list()).find((r) => r.channel === channel && r.conversation === "chat-a" && r.id !== a.id);
    assert(newRoom);
    assert.equal(occurrencesIn(a.id, "account-bound").length, 0);
    assert.equal(occurrencesIn(newRoom.id, "account-bound").length, 0);
    assert.equal((await schedules(newRoom.id)).length, 0);
    assert.equal((await schedules(a.id)).find((x) => x.id === "account-bound").schedule.enabled, false);
    await remove(a.id, "account-bound");
    assert(!fs.existsSync(path.join(home, "state/schedules.json")) && fs.readFileSync(path.join(home, "aicat.yaml"), "utf8").includes("schedules:"));
    check("minute cron, restart recovery, offline skip, account isolation, yaml persistence");
    report.passed = true;
  } catch (e) {
    report.error = e.stack;
    throw e;
  } finally {
    await stop(); await registry?.close();
    fs.writeFileSync(path.join(root, "mcp.json"), JSON.stringify(transcript, null, 2), { mode: 0o600 });
    fs.writeFileSync(path.join(root, "report.json"), JSON.stringify(report, null, 2), { mode: 0o600 });
    console.log(JSON.stringify({ passed: report.passed, checks: report.checks.length, root }));
  }
})().catch((e) => { console.error(e); process.exitCode = 1; });
