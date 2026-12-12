const assert = require("node:assert/strict");

const createBackgroundTask = (roomID, outcome) => {
  const prefix = "background-" + outcome;
  const replies = [prefix + "-accepted", prefix + "-quick-reply", prefix + "-result"];
  const state = { id: prefix, roomID, replies, childFinished: false };
  let acknowledged = false, spawnCall, quickSent = false, childSent = false, failureTriggered = false;
  state.respond = ({ child, rendered, id, call, exec, text, tools, responseTool, toolOutput }, write) => {
    const send = (reply) => exec("text(await tools.mcp__aicat__messages_send(" +
      JSON.stringify({ target_room_id: roomID, text: reply }) + "));");
    if (child) {
      assert(rendered.includes(roomID), "delegation lost the destination Room");
      if (outcome === "failure" && !failureTriggered) {
        failureTriggered = true;
        return exec('throw new Error("BACKGROUND_WORK_FAILED");');
      }
      if (outcome === "failure") assert(rendered.includes("BACKGROUND_WORK_FAILED"));
      if (!childSent) {
        childSent = true;
        // Hold the child's model response until the parent has answered a new message.
        state.release = () => write(send(replies[2]));
        return;
      }
      state.childFinished = true;
      return text("Result sent through MCP.");
    }
    assert(rendered.includes("委派成功后立即结束本轮") && rendered.includes("让子任务用 messages_send"),
      "Codex did not receive the background-task policy");
    if (rendered.includes(prefix + "-followup")) {
      if (!quickSent) { quickSent = true; return send(replies[1]); }
      return text("Quick reply sent.");
    }
    if (!acknowledged) { acknowledged = true; return send(replies[0]); }
    if (!spawnCall) {
      const tool = responseTool(tools, "spawn_agent");
      if (tool) spawnCall = id;
      const delegation = {
        message: "完成耗时任务后直接调用 messages_send，目标 roomid: " + roomID +
          "。" + (outcome === "failure" ? "任务失败时发送失败说明：" : "发送最终结果：") + replies[2],
      };
      return call("spawn_agent", tool?.namespace === "multi_agent_v1"
        ? { ...delegation, fork_context: false }
        : { ...delegation, task_name: prefix.replaceAll("-", "_"), fork_turns: "none" });
    }
    assert(toolOutput(spawnCall), "parent ended before spawn_agent returned");
    return text("Delegated.");
  };
  return state;
};

exports.checkBackgroundTasks = async ({ roomID, seed, emit, completed, wait, sent, setPhase, mark }) => {
  for (const outcome of ["success", "failure"]) {
    const task = createBackgroundTask(roomID, outcome);
    setPhase({ id: task.id, background: task });
    const start = sent().length;
    await emit({ ...seed, msgid: task.id, text: { content: "请处理这项耗时任务。" } });
    await completed(task.id);
    await wait(() => task.release);
    assert.deepEqual(sent().slice(start).map(event => event.data.text.content), [task.replies[0]]);
    await emit({ ...seed, msgid: task.id + "-followup", text: { content: "你还在吗？" } });
    await completed(task.id + "-followup");
    assert.deepEqual(sent().slice(start).map(event => event.data.text.content), task.replies.slice(0, 2));
    assert.equal(task.childFinished, false);
    task.release();
    await wait(() => task.childFinished);
    const deliveries = sent().slice(start);
    assert.deepEqual(deliveries.map(event => event.data.text.content), task.replies);
    assert(deliveries.every(event => event.data.roomid === seed.roomid));
    mark("真实 Codex 主回合结束后响应新消息，后台子任务直接通过 MCP 向原 Room 发送" +
      (outcome === "failure" ? "失败说明" : "最终结果"));
  }
};
