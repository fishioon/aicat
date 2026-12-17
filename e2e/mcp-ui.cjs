const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const readline = require("node:readline");
const { execFileSync } = require("node:child_process");
const { runE2E, setLocale, expectClipboard } = require("./lib/harness.cjs");
const { createMCPClient } = require("./lib/mocks.cjs");

function reply(req, source) {
  if (req.id === undefined) return;
  const base = { jsonrpc: "2.0", id: req.id };
  if (req.method === "initialize") {
    return { ...base, result: { protocolVersion: "2025-11-25", capabilities: { tools: {} }, serverInfo: { name: "Echo Fixture", title: "Echo Fixture", version: "1" } } };
  }
  if (req.method === "tools/list") {
    return { ...base, result: { tools: ["echo", "hidden"].map((name) => ({ name, inputSchema: { type: "object" } })) } };
  }
  if (req.method === "tools/call") {
    return req.params.name === "echo"
      ? { ...base, result: { content: [{ type: "text", text: source + ":" + req.params.arguments.text }] } }
      : { ...base, error: { code: -32602, message: "unknown tool" } };
  }
  return { ...base, error: { code: -32601, message: "method not found" } };
}

async function stdio() {
  for await (const line of readline.createInterface({ input: process.stdin })) {
    const res = reply(JSON.parse(line), "stdio");
    if (res) process.stdout.write(JSON.stringify(res) + "\n");
  }
}

const scenarios = {
  "mcp-aggregate": () => {
    const key = crypto.randomBytes(24).toString("hex");
    return runE2E({
      scenario: "mcp-aggregate",
      config: "",
      upstream: async (req, res) => {
        assert.equal(req.headers["x-aicat-room"], undefined);
        assert.equal(req.headers["x-aicat-peer"], undefined);
        if (req.headers.authorization !== "Bearer " + key) return res.writeHead(401).end();
        const chunks = [];
        for await (const c of req) chunks.push(c);
        const result = reply(JSON.parse(Buffer.concat(chunks)), "http");
        if (!result) res.writeHead(202).end();
        else res.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify(result));
      },
    }, async ({ page, home, proxyPort, fixturePort, shot, check, wait, stop, launch }) => {
      const token = fs.readFileSync(path.join(home, "mcp-token"), "utf8").trim();
      const mcp = createMCPClient(proxyPort, token);
      const rpc = async (method, params = {}) => {
        const res = await mcp.rpc(method, params, { headers: { "MCP-Protocol-Version": "2025-11-25" } });
        assert.equal(res.status, 200);
        return res.json;
      };
      const list = async () => (await rpc("tools/list")).result.tools.map((t) => t.name);
      const call = (name) => rpc("tools/call", { name, arguments: { text: "message" } });
      const saveTarget = async (name) => {
        await page.locator("#mcp-service-name").fill(name);
        await page.getByLabel(name + "_echo", { exact: true }).check();
        await page.getByRole("button", { name: /^(保存服务|Save server)$/ }).click();
        await page.locator("#mcp-service-form").waitFor({ state: "hidden" });
        await page.locator(`[data-target="${name}"]`).waitFor();
      };

      const init = await rpc("initialize", { protocolVersion: "2025-11-25", capabilities: {}, clientInfo: { name: "mcp-aggregate-e2e", version: "1" } });
      assert.equal(init.result.serverInfo.name, "aicat");
      const builtins = (await list()).sort();
      assert.ok(builtins.includes("rooms_list"));

      const openServers = async () => {
        await page.locator("#nav-settings").click();
        await page.locator("#settings-mcp").click();
        await page.locator("#mcp-services").waitFor();
        assert.equal(await page.locator("#feature-mcp").count(), 0);
      };
      await openServers();
      const add = page.getByRole("button", { name: /^(添加 MCP 服务|Add MCP server)$/ });
      const test = page.getByRole("button", { name: /^(测试连接|Test connection)$/ });

      await add.click();
      await page.locator("#mcp-service-url").fill(`http://127.0.0.1:${fixturePort}/mcp`);
      await page.locator("#mcp-service-token").fill(key);
      await test.click();
      await page.getByRole("status").filter({ hasText: "Echo Fixture" }).waitFor();
      assert.equal(await page.locator("#mcp-service-name").inputValue(), "echo-fixture");
      assert.deepEqual((await list()).sort(), builtins);
      await saveTarget("work");
      check("UI probe suggests serverInfo name and publishes only after save");

      const work = page.locator('[data-target="work"]');
      const editWork = work.getByRole("button", { name: /^(编辑|Edit)$/ });
      await editWork.click();
      await test.click();
      await page.getByRole("status").filter({ hasText: "Echo Fixture" }).waitFor();
      await saveTarget("work");
      assert.equal((await call("work_echo")).result.content[0].text, "http:message");
      check("editing the HTTP service keeps its credential and tools");

      await add.click();
      await page.locator("#mcp-transport").selectOption("stdio");
      await page.locator("#mcp-service-command").fill(process.execPath);
      await page.locator("#mcp-service-args").fill(__filename + "\n--stdio");
      await test.click();
      await page.getByRole("status").filter({ hasText: "Echo Fixture" }).waitFor();
      await saveTarget("personal");
      assert.deepEqual((await list()).sort(), builtins.concat("personal_echo", "work_echo").sort());
      assert.equal((await call("work_echo")).result.content[0].text, "http:message");
      assert.equal((await call("personal_echo")).result.content[0].text, "stdio:message");
      await shot("servers");
      check("authenticated /mcp routes same-named tools to HTTP and stdio");

      await work.getByRole("button", { name: /^(停用|Disable)$/ }).click();
      await work.getByRole("button", { name: /^(启用|Enable)$/ }).waitFor();
      const old = await call("work_echo");
      assert.ok(old.error || old.result?.isError);
      assert.equal((await call("personal_echo")).result.content[0].text, "stdio:message");
      await stop();
      await launch();
      await rpc("initialize", { protocolVersion: "2025-11-25", capabilities: {}, clientInfo: { name: "mcp-aggregate-e2e", version: "1" } });
      await wait(async () => (await list()).includes("personal_echo"));
      assert.deepEqual((await list()).sort(), builtins.concat("personal_echo").sort());
      await openServers();
      await work.getByRole("button", { name: /^(启用|Enable)$/ }).waitFor();
      const personal = page.locator('[data-target="personal"]');
      await personal.getByRole("button", { name: /^(停用|Disable)$/ }).click();
      await personal.getByRole("button", { name: /^(启用|Enable)$/ }).waitFor();
      assert.deepEqual((await list()).sort(), builtins);
      assert.ok((await rpc("tools/call", { name: "rooms_list", arguments: {} })).result);
      assert.ok(!fs.readFileSync(path.join(home, "aicat.yaml"), "utf8").includes(key));
      assert.equal(fs.readdirSync(path.join(home, "mcp-credentials")).length, 1);
      check("per-server settings survive restart, built-ins stay available and credentials stay separate");
    });
  },

  connect: () => runE2E({ scenario: "connect" }, async ({ page, root, home, proxyPort, current, wait, stop, launch, check }) => {
    await setLocale(page, "zh-Hans");
    await page.locator("#nav-overview").click();
    await page.locator("#connect-agent").click();
    const tokenPath = path.join(home, "mcp-token");
    assert.equal((await current()).mcpTokenPath, tokenPath);
    const token = fs.readFileSync(tokenPath, "utf8").trim();
    const actualToken = (val) => assert.equal(val, token, "command reads only this instance's credential");
    const snapshot = () => page.locator("#connect").innerText();
    const noLeak = async () => {
      assert(!(await snapshot()).includes(token), "credential is not rendered");
      assert(!JSON.stringify(await current()).includes(token), "state contains path, not credential");
    };
    const shot = async (name) => {
      await page.locator("#notice").waitFor({ state: "hidden" });
      await page.screenshot({ path: path.join(root, name + ".png") });
    };
    const cli = path.join(root, "stub-bin");
    fs.mkdirSync(cli);
    fs.writeFileSync(path.join(cli, "claude"), "#!/usr/bin/env node\nprocess.stdout.write(JSON.stringify(process.argv.slice(2)));\n", { mode: 0o700 });
    const shell = (code) => execFileSync("/bin/zsh", ["-f", "-c", code], {
      cwd: root, env: { ...process.env, PATH: cli + path.delimiter + process.env.PATH }, encoding: "utf8", timeout: 5000,
    });

    const command = await page.locator("#snippet").innerText();
    assert(command.includes("cat ") && !command.includes("~/.aicat/mcp-token"));
    await expectClipboard(page, "#copy-snippet", command, wait);
    const args = JSON.parse(shell(command));
    assert.deepEqual(args.slice(0, 5), ["mcp", "add", "--transport", "http", "aicat"]);
    const endpoint = args[5];
    assert.equal(new URL(endpoint).pathname, "/mcp");
    assert.equal(args[6], "--header");
    actualToken(args[7].replace(/^Authorization: Bearer /, ""));
    await noLeak(); await shot("claude-zh-light");
    check("Claude snippet & stub execution");

    await page.locator("#client-codex").click();
    const config = await page.locator("#snippet").innerText();
    assert(config.includes(`url = "${endpoint}"`) && config.includes('bearer_token_env_var = "AICAT_MCP_TOKEN"'));
    await expectClipboard(page, "#copy-snippet", config, wait);
    const envCmd = await page.locator("#token-command").innerText();
    await expectClipboard(page, "#copy-token-command", envCmd, wait);
    actualToken(shell(envCmd + '\nnode -e "process.stdout.write(process.env.AICAT_MCP_TOKEN)"'));
    await noLeak(); await shot("codex-zh-light");
    check("Codex config & token env command");

    await page.locator("#client-cursor").click();
    const cursor = await page.locator("#snippet").innerText();
    await expectClipboard(page, "#copy-snippet", cursor, wait);
    const data = JSON.parse(cursor).mcpServers.aicat;
    assert.equal(data.url, endpoint);
    assert.match(data.headers.Authorization, /^Bearer </);
    const readToken = await page.locator("#token-command").innerText();
    await expectClipboard(page, "#copy-token-command", readToken, wait);
    actualToken(shell(readToken).trim());
    await noLeak();
    check("Cursor JSON & token command");

    await page.locator("#client-other").click();
    assert((await page.locator("#snippet").innerText()).includes(endpoint));
    actualToken(shell(await page.locator("#token-command").innerText()).trim());
    for (const btn of await page.locator("#connect-endpoints button").all()) {
      const expected = await btn.locator("..").locator("code").innerText();
      await expectClipboard(page, btn, expected, wait);
    }
    check("Generic MCP endpoints copy");

    const mcp = createMCPClient(proxyPort, token);
    const init = await mcp.rpc("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "connect-e2e", version: "1" } });
    assert.equal(init.status, 200);
    assert.equal(init.json.result.protocolVersion, "2025-06-18");
    const tools = await mcp.listTools();
    assert.equal(tools.status, 200);
    assert.deepEqual(tools.json.result.tools.map((t) => t.name).sort(), [
      "images_generate", "images_models_list", "messages_get_media", "messages_relay_direct", "messages_send",
      "rooms_get", "rooms_list", "rooms_model_set", "rooms_models_list",
      "schedules_delete", "schedules_list", "schedules_set",
      "traffic_body", "traffic_get", "traffic_list",
    ]);
    assert.equal((await mcp.listTools({ auth: false })).status, 401);
    assert.equal((await mcp.listTools({ headers: { Authorization: "Bearer " + "0".repeat(64) } })).status, 401);
    assert.equal((await mcp.listTools({ headers: { Origin: "http://localhost" } })).status, 403);
    assert(!fs.existsSync(path.join(root, "AICAT_UNEXPECTED")));
    check("MCP init, tool list, auth 401 & CORS 403");

    await setLocale(page, "en", "dark");
    await page.locator("#nav-overview").click();
    await page.locator("#connect-agent").click();
    await page.locator("#client-cursor").click();
    assert((await snapshot()).includes("Read the token in a terminal"));
    assert.match(JSON.parse(await page.locator("#snippet").innerText()).mcpServers.aicat.headers.Authorization, /contents of the token file/);
    await noLeak(); await shot("cursor-en-dark");
    await stop(); await launch();
    await page.locator("#connect-agent").click();
    actualToken(JSON.parse(shell(await page.locator("#snippet").innerText()))[7].replace(/^Authorization: Bearer /, ""));
    assert.equal((await current()).mcpTokenPath, tokenPath);
    check("English/dark mode and token persistence across restart");
  }),
};

if (process.argv[2] === "--stdio") {
  stdio().catch((e) => { console.error(e); process.exitCode = 1; });
} else {
  const sub = process.argv[4] || "mcp-aggregate";
  const fn = scenarios[sub];
  if (!fn) {
    console.error(`Unknown mcp-ui subscenario: ${sub}. Available: ${Object.keys(scenarios).join(", ")}`);
    process.exit(1);
  }
  fn().catch((e) => { console.error(e); process.exitCode = 1; });
}
