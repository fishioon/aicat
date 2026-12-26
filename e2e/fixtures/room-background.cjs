const assert = require("node:assert/strict");

const createBackgroundTask = (outcome) => {
  const prefix = "background-" + outcome;
  const progress = outcome === "success";
  const ping = prefix + "-report-progress";
  const replies = [prefix + "-accepted", prefix + "-quick-reply"];
  if (progress) replies.push(prefix + "-progress");
  replies.push(prefix + "-result");
  const plan = "用你给的四句原文，卡通主播轻松口播，普通话女声，15 秒竖屏，带字幕、无配乐，发 MP4 到这里。按这个方案开工吗？";
  const state = { id: prefix, replies, plan, childFinished: false };
  let asked = false;
  let acknowledged = false, spawnCall, quickSent = false, childSent = false, failureTriggered = false;
  let target, forwarded = false, reported = false;
  state.respond = ({ child, rendered, id, call, exec, text, tools, responseTool, toolOutput }, write) => {
    const send = (reply) => exec("text(await tools.mcp__aicat__messages_send(" +
      JSON.stringify({ text: reply }) + "));");
    if (child) {
      if (outcome === "failure" && !failureTriggered) {
        failureTriggered = true;
        return exec('throw new Error("BACKGROUND_WORK_FAILED");');
      }
      if (outcome === "failure") assert(rendered.includes("BACKGROUND_WORK_FAILED"));
      if (!state.release) {
        state.release = () => write(exec('text("BACKGROUND_STEP_DONE")'));
        return;
      }
      assert(rendered.includes("BACKGROUND_STEP_DONE"), "follow-up interrupted background work");
      if (progress && !reported) {
        assert(rendered.includes(ping), "child missed the request for progress");
        reported = true;
        return send(replies[2]);
      }
      if (!childSent) { childSent = true; return send(replies.at(-1)); }
      state.childFinished = true;
      return text("Result sent through MCP.");
    }
    assert.match(rendered, /<multi_agent_mode>[^<]*自主决定是否委派/, "Codex did not receive the Room delegation policy");
    assert.match(rendered, /子任务[^。]*messages_send[^。]*原会话[^。]*进展/, "missing direct progress reporting instructions");
    if (!rendered.includes(prefix + "-confirmed")) {
      if (!asked) { asked = true; return send(plan); }
      return text("Waiting for confirmation.");
    }
    assert(rendered.includes(plan) && rendered.includes("确认，按这个方案开工"), "missing plan or confirmation");
    if (rendered.includes(prefix + "-followup")) {
      if (!quickSent) { quickSent = true; return send(replies[1]); }
      if (progress && !forwarded) {
        const name = responseTool(tools, "send_message") ? "send_message" : "send_input";
        forwarded = !!responseTool(tools, name);
        return call(name, name === "send_input" ? { target, message: ping, interrupt: false } : { target, message: ping });
      }
      return text("Quick reply sent.");
    }
    if (!spawnCall) {
      const tool = responseTool(tools, "spawn_agent");
      if (tool) spawnCall = id;
      const delegation = {
        message: "已确认方案：" + plan + " 直接用 messages_send 回报进度和结果。" + (outcome === "failure" ? "任务失败时发送失败说明：" : "发送最终结果：") + replies.at(-1),
      };
      return call("spawn_agent", tool?.namespace === "multi_agent_v1"
        ? { ...delegation, fork_context: false }
        : { ...delegation, task_name: prefix.replaceAll("-", "_"), fork_turns: "none" });
    }
    const spawned = JSON.parse(toolOutput(spawnCall));
    target = spawned.agent_id ?? spawned.task_name;
    assert(target, "spawn_agent did not identify the child");
    if (!acknowledged) { acknowledged = true; return send(replies[0]); }
    return text("Delegated.");
  };
  return state;
};

exports.checkBackgroundTasks = async ({ seed, emit, completed, wait, sent, setPhase, mark, restart }) => {
  for (const outcome of ["success", "failure", "shutdown"]) {
    const task = createBackgroundTask(outcome);
    setPhase({ id: task.id, background: task });
    const before = sent().length;
    await emit({ ...seed, msgid: task.id, text: { content: "把我给的四句话做成一个主播口播视频。" } });
    await completed(task.id);
    assert.deepEqual(sent().slice(before).map(event => event.text.content), [task.plan]);
    assert.equal(task.release, undefined);
    const start = sent().length;
    await emit({ ...seed, msgid: task.id + "-confirmed", text: { content: "确认，按这个方案开工。" } });
    await completed(task.id + "-confirmed");
    await wait(() => task.release);
    if (outcome === "shutdown") {
      await restart();
      assert.deepEqual(sent().slice(start).map(event => event.text.content), [task.replies[0]]);
      mark("子任务仍在等待模型响应时可正常重启，未重复发送");
      return;
    }
    mark("口播方案和发起人的确认在同一会话中传递，确认后再委派");
    assert.deepEqual(sent().slice(start).map(event => event.text.content), [task.replies[0]]);
    await emit({ ...seed, msgid: task.id + "-followup", text: { content: outcome === "success" ? "进度怎么样了？" : "你还在吗？" } });
    await completed(task.id + "-followup");
    assert.deepEqual(sent().slice(start).map(event => event.text.content), task.replies.slice(0, 2));
    assert.equal(task.childFinished, false);
    task.release();
    await wait(() => task.childFinished);
    const deliveries = sent().slice(start);
    assert.deepEqual(deliveries.map(event => event.text.content), task.replies);
    assert(deliveries.every(event => event.roomid === seed.roomid));
    mark(outcome === "failure" ? "主线程响应新消息后，子任务向原 Room 发送失败说明" :
      "主线程先回应追问，再转达给正在工作的子任务，子任务继续执行并向原 Room 发送进度和最终结果");
  }
};
