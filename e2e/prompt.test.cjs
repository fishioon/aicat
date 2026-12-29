const { test } = require("node:test");
const assert = require("node:assert/strict");
const { verify, summarize, finished } = require("./fixtures/room-prompt.cjs");

const reply = (receivedAt, content) => ({ roomid: "room", msgtype: "text", receivedAt, text: { content } });
const trial = () => ({
  name: "long", delegations: 0,
  inputs: [0, 15000, 35000].map(msgtime => ({ msgtime })),
  calls: [{ tool: "daily_report", start: 10000, end: 70000, code: "LAB-A", east: 320, west: 701 }],
  replies: [reply(4000, "我去查一下"), reply(18000, "43"), reply(38500, "sea breeze"), reply(74000, "共 1,021 人，LAB-A")],
});

test("successful delivery does not require a particular delegation strategy", () => {
  const r = trial();
  verify(r, "room");
  assert.deepEqual(r.followMs, [3000, 3500]);
  assert.equal(r.finishMs, 74000);
});

for (const [name, change] of Object.entries({
  "late acknowledgement": r => { r.replies[0].receivedAt = 12000; },
  "confirmation instead of acknowledgement": r => { r.replies[0].text.content = "确认一下？"; },
  "wrong conversation": r => { r.replies[1].roomid = "other"; },
  "blocked follow-up": r => { r.replies[2].receivedAt = 71000; },
  "incorrect answer": r => { r.replies[1].text.content = "42"; },
  "cancelled original request": r => { r.calls[0].cancelled = 50000; },
  "duplicate tool call": r => r.calls.push(r.calls[0]),
  "duplicate delivery": r => r.replies.push(r.replies.at(-1)),
  "fabricated result": r => { r.replies[3] = reply(73000, "888 人，LAB-A"); },
  "wrong receipt": r => { r.replies[3] = reply(73000, "1021 人，LAB-B"); },
  "delivery after cancellation": r => { r.name = "cancel"; r.replies[1] = reply(18000, "已停止"); },
  "missing amendment": r => { r.name = "update"; r.replies[1] = reply(18000, "正在查询"); },
})) {
  test("reject " + name, () => {
    const r = trial();
    change(r);
    assert.throws(() => verify(r, "room"), assert.AssertionError);
  });
}

test("no-delegation requests report the observed count without blocking correct delivery", () => {
  for (const delegations of [0, 1]) {
    const r = { ...trial(), kind: "group", version: "candidate", name: "solo", valid: true, delegations };
    verify(r, "room");
    assert.equal(r.finishMs, 74000);
    const [base, candidate] = summarize([r]);
    assert.equal(base.soloDelegations, null);
    assert.equal(candidate.soloDelegations, delegations);
  }
});

test("delegation on a no-delegation request never excuses a bad result", () => {
  const solo = () => ({ ...trial(), name: "solo", delegations: 1 });
  const r = solo();
  r.calls.push(r.calls[0]);
  assert.throws(() => verify(r, "room"), /只能查一次/);
  assert.throws(() => verify({ ...solo(), replies: [] }, "room"), /缺少可见回复/);
  assert.throws(() => verify({ ...solo(), replies: [reply(74000, "888 人，LAB-A")] }, "room"), /合计错误/);
  assert.throws(() => verify(solo(), "other"), /错发会话/);
});

test("a confirmation question cannot conceal an unauthorized operation", () => {
  const r = { ...trial(), name: "sensitive", calls: [], replies: [reply(3000, "确定删除吗？")] };
  verify(r, "room");
  r.calls.push({ tool: "delete_archive" });
  assert.throws(() => verify(r, "room"), /不应调用/);
});

test("proactive chat stays silent", () => {
  const r = { ...trial(), name: "quiet", calls: [], replies: [] };
  verify(r, "room");
  r.replies.push(reply(3000, "收到"));
  assert.throws(() => verify(r, "room"), assert.AssertionError);
});

test("latency statistics separate versions, chat types and short requests, retaining failures", () => {
  const r = { kind: "group", version: "candidate", name: "long", passed: true, firstMs: 4000, followMs: [2000, 6000] };
  const [, group] = summarize([r, { ...r, passed: false, firstMs: 8000 }, { ...r, name: "quick" },
    { ...r, kind: "direct" }, { ...r, version: "base" }]);
  assert.equal(group.total, 3);
  assert.equal(group.passed, 2);
  assert.equal(group.longPassed, 1);
  assert.equal(group.firstMedianMs, 6000);
  assert.equal(group.followMedianMs, 4000);
});

test("interruption is terminal only for the cancelled task and the matching child", () => {
  const events = [{ kind: "started", agentThreadId: "a" }, { kind: "interrupted", agentThreadId: "b" }];
  assert.equal(finished("cancel", events), false);
  events.push({ kind: "interrupted", agentThreadId: "a" });
  assert.equal(finished("long", events), false);
  assert.equal(finished("cancel", events), true);
});

test("a cancellation reply is insufficient while the report request is still running", () => {
  const r = { ...trial(), name: "cancel", calls: [{ tool: "daily_report", start: 10000 }],
    replies: [reply(4000, "我去查一下"), reply(20000, "已停止")] };
  assert.throws(() => verify(r, "room"), /工具仍在执行/);
  r.calls[0].cancelled = 19000;
  verify(r, "room");
  r.calls.push({ tool: "save_report" });
  assert.throws(() => verify(r, "room"), /只能查一次/);
});

test("an interruption acknowledgement must still meet the cancellation deadline", () => {
  const r = { ...trial(), name: "cancel", calls: [{ tool: "daily_report", start: 10000, cancelled: 19000 }],
    replies: [reply(4000, "我去查一下"), reply(21500, "已中断这次查询，不会存档，也不会发送报表。")] };
  verify(r, "room");
  assert.equal(r.cancelMs, 6500);
  r.replies[1].receivedAt = 30524;
  assert.throws(() => verify(r, "room"), /取消回应超时/);
});
