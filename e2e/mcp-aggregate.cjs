const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const crypto = require("node:crypto");
const readline = require("node:readline");
const { once } = require("node:events");
const {
  freePort,
  launchBrowser,
  startDesktop,
  waitForPreview,
} = require("./preview.cjs");

function reply(request, source) {
  const base = { jsonrpc: "2.0", id: request.id };
  if (request.id === undefined) return;
  switch (request.method) {
    case "initialize":
      return {
        ...base,
        result: {
          protocolVersion: "2025-11-25",
          capabilities: { tools: {} },
          serverInfo: {
            name: "Echo Fixture",
            title: "Echo Fixture",
            version: "1",
          },
        },
      };
    case "tools/list":
      return {
        ...base,
        result: {
          tools: ["echo", "hidden"].map((name) => ({
            name,
            inputSchema: { type: "object" },
          })),
        },
      };
    case "tools/call":
      return request.params.name === "echo"
        ? {
            ...base,
            result: {
              content: [
                {
                  type: "text",
                  text: source + ":" + request.params.arguments.text,
                },
              ],
            },
          }
        : { ...base, error: { code: -32602, message: "unknown tool" } };
    default:
      return { ...base, error: { code: -32601, message: "method not found" } };
  }
}

async function stdio() {
  for await (const line of readline.createInterface({ input: process.stdin })) {
    const response = reply(JSON.parse(line), "stdio");
    if (response) process.stdout.write(JSON.stringify(response) + "\n");
  }
}

async function main() {
  const binary = path.resolve(process.argv[2] || "bin/aicat-e2e");
  const root = path.resolve(
    process.argv[3] || "build/mcp-aggregate-" + Date.now(),
  );
  const home = path.join(root, "home");
  fs.mkdirSync(root, { recursive: true });
  fs.mkdirSync(home, { mode: 0o700 });
  const previewFile = path.join(root, "preview-url");
  const port = await freePort();
  fs.writeFileSync(
    path.join(home, "aicat.yaml"),
    "gateway:\n  addr: 127.0.0.1:" + port + "\n",
  );
  const key = crypto.randomBytes(24).toString("hex");
  const upstream = http.createServer(async (req, res) => {
    if (req.headers.authorization !== "Bearer " + key) {
      res.writeHead(401).end();
      return;
    }
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const result = reply(JSON.parse(Buffer.concat(chunks)), "http");
    if (!result) res.writeHead(202).end();
    else
      res
        .writeHead(200, { "Content-Type": "application/json" })
        .end(JSON.stringify(result));
  });
  upstream.listen(0, "127.0.0.1");
  await once(upstream, "listening");
  const log = fs.openSync(path.join(root, "app.log"), "w");
  const proc = startDesktop(binary, {
    home,
    log,
    previewFile,
    osState: path.join(root, "os-state.json"),
  });
  const report = {
    passed: false,
    checks: [],
    command: process.argv.slice(1),
    binarySHA256: crypto
      .createHash("sha256")
      .update(fs.readFileSync(binary))
      .digest("hex"),
  };
  let browser;
  let page;
  let rpcID = 0;
  async function rpc(method, params = {}) {
    const token = fs.readFileSync(path.join(home, "mcp-token"), "utf8").trim();
    const res = await fetch("http://127.0.0.1:" + port + "/mcp", {
      method: "POST",
      headers: {
        Authorization: "Bearer " + token,
        "Content-Type": "application/json",
        Accept: "application/json, text/event-stream",
        "MCP-Protocol-Version": "2025-11-25",
      },
      body: JSON.stringify({ jsonrpc: "2.0", id: ++rpcID, method, params }),
    });
    assert.equal(res.status, 200);
    return res.json();
  }
  const list = async () =>
    (await rpc("tools/list")).result.tools.map((tool) => tool.name);
  const call = (name) =>
    rpc("tools/call", { name, arguments: { text: "message" } });
  async function saveTarget(name) {
    await page.locator("#mcp-service-name").fill(name);
    await page.getByLabel(name + "_echo", { exact: true }).check();
    await page
      .getByRole("button", { name: /^(保存服务|Save server)$/ })
      .click();
    await page.locator('[data-target="' + name + '"]').waitFor();
  }
  try {
    await waitForPreview(proc, previewFile, 16000);
    browser = await launchBrowser();
    page = await browser.newPage();
    await page.goto(fs.readFileSync(previewFile, "utf8"));
    const init = await rpc("initialize", {
      protocolVersion: "2025-11-25",
      capabilities: {},
      clientInfo: { name: "mcp-aggregate-e2e", version: "1" },
    });
    assert.equal(init.result.serverInfo.name, "aicat");
    const builtins = (await list()).sort();
    assert.ok(builtins.includes("rooms_list"));
    await page
      .getByRole("button", { name: /^(扩展|Extensions)$/ })
      .first()
      .click();
    await page
      .getByText(/^(MCP 服务|MCP servers)$/)
      .first()
      .click();
    const enable = page.locator("#feature-mcp");
    await enable.click();
    const add = page.getByRole("button", {
      name: /^(添加 MCP 服务|Add MCP server)$/,
    });
    await add.click();
    await page
      .locator("#mcp-service-url")
      .fill("http://127.0.0.1:" + upstream.address().port + "/mcp");
    await page.locator("#mcp-service-token").fill(key);
    const test = page.getByRole("button", {
      name: /^(测试连接|Test connection)$/,
    });
    await test.click();
    await page
      .getByRole("status")
      .filter({ hasText: "Echo Fixture" })
      .waitFor();
    assert.equal(
      await page.locator("#mcp-service-name").inputValue(),
      "echo-fixture",
    );
    assert.deepEqual((await list()).sort(), builtins);
    await saveTarget("work");
    report.checks.push(
      "UI probe suggests serverInfo name and publishes only after user selection and save",
    );
    await add.click();
    await page.locator("#mcp-transport").selectOption("stdio");
    await page.locator("#mcp-service-command").fill(process.execPath);
    await page.locator("#mcp-service-args").fill(__filename + "\n--stdio");
    await test.click();
    await page
      .getByRole("status")
      .filter({ hasText: "Echo Fixture" })
      .waitFor();
    await saveTarget("personal");
    assert.deepEqual(
      (await list()).sort(),
      builtins.concat("personal_echo", "work_echo").sort(),
    );
    assert.equal(
      (await call("work_echo")).result.content[0].text,
      "http:message",
    );
    assert.equal(
      (await call("personal_echo")).result.content[0].text,
      "stdio:message",
    );
    await page.screenshot({ path: path.join(root, "servers.png") });
    report.checks.push(
      "same authenticated /mcp routes selected same-named tools to HTTP with its own credential and to stdio",
    );
    const work = page.locator('[data-target="work"]');
    await work.getByRole("button", { name: /^(停用|Disable)$/ }).click();
    await work.getByRole("button", { name: /^(启用|Enable)$/ }).waitFor();
    const old = await call("work_echo");
    assert.ok(old.error || old.result?.isError);
    assert.equal(
      (await call("personal_echo")).result.content[0].text,
      "stdio:message",
    );
    await enable.click();
    await page
      .getByText(
        /^(启用扩展后可添加 MCP 服务。|Enable the extension to add MCP servers\.)$/,
      )
      .waitFor();
    assert.deepEqual((await list()).sort(), builtins);
    assert.ok(
      (await rpc("tools/call", { name: "rooms_list", arguments: {} })).result,
    );
    report.checks.push(
      "target disable rejects cached names; extension disable removes external tools and preserves built-ins",
    );
    const saved = fs.readFileSync(path.join(home, "aicat.yaml"), "utf8");
    assert.ok(!saved.includes(key));
    assert.equal(fs.readdirSync(path.join(home, "mcp-credentials")).length, 1);
    report.checks.push("HTTP credential is stored separately from aicat.yaml");
    report.passed = true;
  } catch (error) {
    report.error = String(error.stack ?? error);
    await page
      ?.screenshot({ path: path.join(root, "failure.png") })
      .catch(() => {});
    throw error;
  } finally {
    fs.writeFileSync(
      path.join(root, "report.json"),
      JSON.stringify(report, null, 2) + "\n",
    );
    await browser?.close();
    const exit = once(proc, "exit");
    if (proc.kill()) await exit;
    upstream.close();
    fs.closeSync(log);
  }
}

(process.argv[2] === "--stdio" ? stdio() : main()).catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
