const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const readline = require("node:readline");
const http = require("node:http");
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
      const token = fs.readFileSync(path.join(home, "credentials/mcp-token"), "utf8").trim();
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
      assert(await page.locator(".main-header #mcp-add").isVisible());
      await editWork.click();
      assert.equal(await page.evaluate(() => document.activeElement.id), "mcp-service-url");
      assert.equal(await add.count(), 0);
      assert.match(await page.locator(".main-header:visible").innerText(), /work/);
      await page.locator("#mcp-service-form").getByRole("button", { name: /^(取消|Cancel)$/ }).click();
      assert(await editWork.evaluate(el => document.activeElement === el));
      await editWork.click();
      await test.click();
      await page.getByRole("status").filter({ hasText: "Echo Fixture" }).waitFor();
      await saveTarget("work");
      assert(await editWork.evaluate(el => document.activeElement === el));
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
      assert.equal(fs.readdirSync(path.join(home, "credentials/mcp")).length, 1);
      check("per-server settings survive restart, built-ins stay available and credentials stay separate");
      await editWork.click();
      await page.locator("#mcp-service-name").fill("unsaved");
      const remove = page.locator("#mcp-service-form .acts").last().locator("button").last();
      const confirm = page.locator("#dialog[open]");
      await remove.click();
      assert.match(await confirm.innerText(), /work_echo/);
      assert.doesNotMatch(await confirm.innerText(), /unsaved/);
      assert(await confirm.locator("button").first().evaluate(el=>el===document.activeElement));
      await page.keyboard.press("Escape");
      assert.equal(await page.locator("#mcp-service-name").inputValue(), "unsaved");
      await remove.click();
      await confirm.locator("button").first().click();
      assert.equal(await page.locator("#mcp-service-name").inputValue(), "unsaved");
      assert.equal(await work.count(), 0);
      await remove.click();
      await confirm.locator("button.danger").click();
      await personal.waitFor();
      assert.equal(await work.count(), 0);
      check("MCP deletion confirms the stored server and tools, escape and cancel keep the draft");
    });
  },

  connect: () => runE2E({ scenario: "connect" }, async ({ page, root, home, proxyPort, current, wait, stop, launch, check, rpc, shot }) => {
    await setLocale(page, "zh-Hans");
    await page.locator("#nav-overview").click();
    const base = `http://127.0.0.1:${proxyPort}`;
    const token = fs.readFileSync(path.join(home, "credentials/mcp-token"), "utf8").trim();
    const dialog = page.locator("#service-access");
    const noLeak = async () => {
      assert(!(await page.locator("body").textContent()).includes(token));
      assert(!JSON.stringify(await current()).includes(token));
    };
    assert.equal(await page.locator("#home-connect, #connect-agent").count(), 0);
    assert.equal(await dialog.isVisible(), false);
    assert(!(await page.locator("#overview").innerText()).includes(base));
    await page.locator("#access-guide").click();
    await expectClipboard(page, "#copy-models-url", base + "/v1", wait);
    assert.equal(await dialog.locator("#copy-mcp-url").count(), 0);
    await page.locator("#service-models").press("ArrowRight");
    assert.equal(await page.locator("#service-mcp").getAttribute("aria-checked"), "true");
    await expectClipboard(page, "#copy-mcp-url", base + "/mcp", wait);
    await page.locator("#service-mcp").press("ArrowLeft");
    assert.equal(await page.locator("#service-models").getAttribute("aria-checked"), "true");
    assert.match(await dialog.innerText(), /无需密钥/);
    assert.equal(await dialog.locator("select").count(), 0);
    await dialog.getByText("接入供应商").click();
    await page.locator("#provider-name").waitFor();
    await page.locator("#nav-overview").click();
    const provider = http.createServer(async (req, res) => {
      res.setHeader("Content-Type", "application/json");
      if (req.url === "/v1/models") return res.end(JSON.stringify({data: [{id:"first"}, {id:"second"}, {id:"off"}]}));
      if (req.method !== "POST" || req.url !== "/v1/responses") return res.writeHead(404).end();
      let body = "";
      for await (const part of req) body += part;
      res.end(JSON.stringify({url:req.url, model: JSON.parse(body).model, authorized:req.headers.authorization === "Bearer fixture-key"}));
    });
    await new Promise(resolve => provider.listen(0, "127.0.0.1", resolve));
    try {
      const id = await rpc("SaveProvider", { name: "Fixture", baseUrl: `http://127.0.0.1:${provider.address().port}/v1`, key: "fixture-key" });
      await rpc("SetProviderModels", id, ["first","second"]);
      await page.getByText("2 个可用对话模型").waitFor();
      await page.locator("#notice").waitFor({state:"hidden"});
      assert.equal(await page.locator("#usage-period-today").count(), 0);
      await shot("home-services");
      assert.equal(await page.locator(".ov-empty button").count(), 0);
      await page.locator("#access-guide").click();
      const models = page.locator("#api-model");
      assert.deepEqual(await models.locator("option").allTextContents(), [id+"/first",id+"/second"]);
      await models.selectOption(id+"/second");
      await expectClipboard(page, "#copy-model", id+"/second", wait);
      await dialog.locator("summary").click();
      const sample = await dialog.locator("pre").innerText();
      assert(sample.startsWith("POST "+base+"/v1/responses"));
      assert(!sample.includes("fixture-key"));
      const response = await fetch(base+"/v1/responses",{method:"POST",headers:{"Content-Type":"application/json"},body:sample.slice(sample.indexOf("{"))});
      assert.deepEqual(await response.json(),{url:"/v1/responses",model:"second",authorized:true});
      await shot("model-api");
      await page.keyboard.press("Escape");
      await page.locator("#usage-period-today[aria-checked=true]").waitFor();
      check("Enabled models, copy controls and live Responses request via local gateway");
    } finally { provider.close(); }
    await page.locator("#access-guide").click();
    await page.locator("#service-mcp").click();
    await dialog.locator("summary").click();
    assert.equal(await dialog.locator("pre").innerText(), "Authorization: Bearer <token>");
    await expectClipboard(page, "#copy-mcp-token", token, wait);
    await noLeak();
    await shot("mcp-access");
    await page.keyboard.press("Escape");
    check("MCP token copied natively without exposing it in the DOM or state");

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
    await page.setViewportSize({width:860, height:700});
    await page.locator("#access-guide").click();
    await page.locator("#service-mcp").click();
    assert((await dialog.innerText()).includes("Copy token"));
    await noLeak(); await shot("mcp-en-dark");
    await stop(); await launch();
    await page.locator("#access-guide").click();
    await page.locator("#service-mcp").click();
    await expectClipboard(page, "#copy-mcp-token", token, wait);
    await noLeak();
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
