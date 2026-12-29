const assert = require("node:assert/strict");

// Script only the model decisions. Tool discovery, data, delegation, shell,
// restart and Room delivery must all pass through the running processes.
const issue = "https://github.com/alice/aicat/issues/1";
const pr = "https://github.com/alice/aicat/pull/7";
const helpers = `
  function unwrap(result) {
    const response = JSON.parse(result.content[0].text);
    if (!response.ok || response.data.status === "authorization_required") throw Error(JSON.stringify(response));
    return Array.isArray(response.data) ? JSON.parse(response.data[0].text) : response.data;
  }
  const desc = async operation => unwrap(await tools.mcp__aicat__netcat_netcat_api_desc({ operation }));
  const repo = { owner: "alice", repo: "aicat" };
  const call = async (name, args) => unwrap(await tools.mcp__aicat__netcat_netcat_api_call({
    operation: "github." + name, arguments: { ...repo, ...args }
  }));
  const read = async () => {
    const item = await call("issue_read", { method: "get", issue_number: 1 });
    const comments = await call("issue_read", { method: "get_comments", issue_number: 1 });
    return { ...item, comments: comments.map(c => c.body) };
  };
  const comment = body => call("add_issue_comment", { issue_number: 1, body });
  const expect = value => { if (!value) throw Error("Unexpected GitHub result"); };
`;

exports.checkGitHub = async ({ roomID, seed, emit, completed, wait, sent, setPhase, mark, restart }) => {
  let current, release, childDone = false, spawnCall;
  const messages = [];
  const responded = new Set();
  const background = { respond({ child, rendered, id, call, exec, text, tools, responseTool, toolOutput }, write) {
    const step = child ? "deliver" : current;
    const send = code => exec(helpers + `
      const send = async message => {
        const result = await tools.mcp__aicat__messages_send({ text: message });
        expect(!result.isError);
        text("delivered-" + "${step}");
      };
    ` + code);
    if (step === "continue" && responded.has(step) && !rendered.includes("delivered-continue")) {
      assert(rendered.includes("ready-to-delegate"));
      if (!spawnCall) {
        const tool = responseTool(tools, "spawn_agent");
        if (tool) spawnCall = id;
        const message = "处理 " + issue + "。验证标题为 AICat Pro，交付草稿 PR，回复 Room " + roomID;
        return call("spawn_agent", tool?.namespace === "multi_agent_v1" ? { message, fork_context: false }
          : { message, task_name: "github_delivery", fork_turns: "none" });
      }
      const spawned = JSON.parse(toolOutput(spawnCall));
      assert(spawned.agent_id || spawned.task_name);
      return send(`await send("继续处理 ${issue}");`);
    }
    if (responded.has(step)) {
      assert(rendered.includes("delivered-" + step), "Missing delivery for " + step + ": " + rendered.slice(-1100));
      if (child) childDone = true;
      return text("Done.");
    }
    responded.add(step);
    switch (step) {
      case "accept":
        return send(`
          const guide = await tools.read_mcp_resource({server:"aicat", uri:"skill://netcat/references/github.md"});
          expect(!guide.isError && JSON.stringify(guide).includes("github.search_issues"));
          const info = await desc("github");
          expect(info.tools.includes("github.issue_write") && info.instructions.includes("github.search_issues"));
          expect((await desc("github.issue_write")).inputSchema.properties.title);
          expect(!(await call("search_issues", { query: "标题" })).items.length);
          const created = await call("issue_write", {method:"create", title:"更新标题", body:"验证标题并交付草稿 PR"});
          expect(created.number === 1 && (await read()).state === "open");
          await send("已记录 " + created.url);
        `);
      case "pause":
        return send(`
          expect((await read()).state === "open");
          await comment("暂停，等候最终标题");
          await send("已暂停 " + (await read()).url);
        `);
      case "continue":
        return send(`
          const item = await read();
          expect(item.comments.at(-1).includes("暂停"));
          await comment("继续，标题改成 AICat Pro");
          text("ready-to-delegate");
        `);
      case "status":
        return send(`
          const item = await read();
          expect(item.state === "open" && item.comments.at(-1).includes("继续"));
          await send("进行中 " + item.url);
        `);
      case "deliver":
        assert(rendered.includes(issue) && rendered.includes(roomID));
        release = () => write(send(`
          const item = await read();
          expect(item.state === "open" && item.comments.at(-1).includes("AICat Pro"));
          const path = "title.js", branch = "codex/issue-1";
          const before = await call("get_file_contents", { path, ref: "main" });
          expect(before.content === 'module.exports = () => "AICat";');
          const content = before.content.replace("AICat", "AICat Pro");
          const result = await tools.exec_command({login: false, cmd:
            'test -z "$AICAT_TEST_GITHUB_AUTH$AICAT_MCP_TOKEN" || exit 41; ' +
            'if test -r ../../credentials/mcp-token || test -r ../../credentials/mcp; then exit 42; fi; ' +
            "mkdir -p aicat-1 && cd aicat-1 && echo '{}' > package.json && printf '%s' '" + content + "' > title.js && " +
            "node --preserve-symlinks --input-type=commonjs -e 'require(\\"node:assert/strict\\").equal(require(\\"./title.js\\")(), \\"AICat Pro\\")'"});
          if (result.exit_code !== 0) throw Error(JSON.stringify(result));
          await call("create_branch", { branch, from_branch:"main" });
          await call("push_files", {branch, message:"Update title for #1", files:[{path, content}]});
          expect((await call("get_file_contents", {path, ref: branch})).content === content);
          const draft = await call("create_pull_request", {head:branch, base:"main", draft:true, title:"AICat Pro", body:"Refs #1"});
          expect(draft.draft);
          await comment("标题断言通过 " + draft.html_url);
          await send("待验收 " + draft.html_url);
        `));
        return;
      case "close":
        return send(`
          const item = await read();
          const draft = await call("pull_request_read", {method:"get", pullNumber:7});
          expect(item.state === "open" && item.comments.at(-1).includes(draft.html_url));
          await call("issue_write", {method:"update", issue_number:1, state:"closed"});
          expect((await read()).state === "closed");
          await send("已关闭 " + item.url);
        `);
    }
  }};
  async function turn(id, content, reply) {
    current = id;
    setPhase({ id, background });
    await emit({ ...seed, msgid: id, from: "alice", sender_identity: { authority: "12345", subject: "alice" }, text: { content } });
    await completed(id);
    messages.push(reply);
    assert.deepEqual(sent().map(event => event.text.content), messages);
  }
  await turn("accept", "帮我在 alice/aicat 记录更新标题的需求，稍后告诉你标题。", "已记录 " + issue);
  await turn("pause", "先暂停。", "已暂停 " + issue);
  await restart();
  await turn("continue", "标题改为 AICat Pro，请委派后台子任务继续，验证后交付草稿 PR。", "继续处理 " + issue);
  mark("私聊查 Skill、官方工具和原生参数，创建并暂停，重启后读回原 Issue 继续");
  await wait(() => release);
  await turn("status", "进度怎么样？", "进行中 " + issue);
  release();
  await wait(() => childDone);
  messages.push("待验收 " + pr);
  await turn("close", "已验收，请关闭这个 Issue。", "已关闭 " + issue);
  assert(sent().every(event => event.roomid === seed.roomid));
  mark("后台命令无法读取 MCP 环境凭据或本机票据文件，运行 Node 断言，前台查进度，草稿 PR 回原 Room，验收后关单");
};
