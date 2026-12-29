const assert = require("node:assert/strict");
const { buildTarball } = require("./_helpers.cjs");

async function channelSetup({ page, root, rpc, wait }) {
  const id = "fixture-setup";
  const { file } = buildTarball(root, id, {
    "package.json": JSON.stringify({
      name: "@fixture/setup", version: "1.0.0", type: "module",
      aicat: {
        id, channel_id: id, api: 4, username: "local", entry: "index.mjs",
        fields: [
          { key: "token", label: "Token", type: "secret", required: true, hint: { "zh-Hans": "测试凭据" } },
          { key: "port", label: "端口", type: "string", input: "port", placeholder: "6080" },
        ],
        statusMessages: { "zh-Hans": { SETUP: "填写令牌", CONNECTED: "接入完成" } },
      },
    }),
    "index.mjs": `import fs from "node:fs";
      const server = Bun.serve({
        hostname: "127.0.0.1", port: 0,
        async fetch(req) {
          const url = new URL(req.url);
          if (req.method === "POST" && url.pathname === "/v1/connect") {
            const body = await req.json();
            if (body.username !== "local") return Response.json({ error: "INVALID_REQUEST" }, { status: 400 });
            return Response.json({ channel_id: ${JSON.stringify(id)}, username: "local", name: "Fixture", token: "sess-setup", account_id: "fixture-user", capabilities: [] });
          }
          if (req.method === "GET" && url.pathname === "/v1/messages") {
            const cursor = url.searchParams.get("cursor") || "1";
            await new Promise((r) => setTimeout(r, 150));
            return Response.json({ cursor, messages: [] });
          }
          return new Response("not found", { status: 404 });
        },
      });
      fs.writeFileSync(process.env.AICAT_PORT_FILE, "http://127.0.0.1:" + server.port + "\\n");`,
  });
  await rpc("SetPreferences", { language: "zh-Hans", theme: "light" });
  await rpc("InstallExtensionSource", { source: file });
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-" + id).click();
  const add = page.locator("#add-account");
  await add.waitFor();
  assert.equal(await page.locator("#feature-" + id + ", #native-channel-settings, #account-triggers").count(), 0);
  await add.click();
  const form = page.locator("#native-channel-settings form");
  const token = form.locator("#channel-token");
  const port = form.locator("#channel-port");
  await token.waitFor();
  assert.equal(await page.locator("#feature-" + id).count(),0);
  assert.equal(await form.locator("input:visible").count(), 1);
  assert.match(await form.innerText(), /测试凭据/);
  assert.equal(await token.getAttribute("placeholder"), "");
  assert.equal(await token.getAttribute("required"), "");
  await token.fill("fixture-secret");
  await form.locator("summary").click();
  assert.equal(await port.getAttribute("placeholder"), "6080");
  await port.fill("65536");
  await form.locator(".acts button").click();
  assert.equal(await port.evaluate(el => el.validity.valid), false);
  assert.equal(await page.locator("#feature-" + id).count(),0);
  await port.fill("6081");
  await form.locator(".acts button").click();
  const key=await wait(async ()=>(await rpc("State")).extensions.find(x=>x.channelId===id && x.packageSource==="managed")?.id);
  assert.equal(key, "channel@fixture-setup:fixture-user");
  const toggle=page.locator(`[id="feature-${key}"]`);
  await wait(() => toggle.isEnabled());
  assert.equal(await token.inputValue(), "");
  assert.match(await token.getAttribute("placeholder"), /已保存/);
  assert(!JSON.stringify(await rpc("State")).includes("fixture-secret"));
  assert.deepEqual((await rpc("ReadExtensionConfig", key)).settings, { port: "6081" });
  await toggle.click();
  await page.locator(".xd-state-text").filter({hasText:"已连接"}).waitFor();
  assert.equal(await page.locator(`[id="extension-${key}"]`).count(),0);
  await page.locator(`[data-account="${key}"] button.trunc`).filter({ hasText: /^fixture-user$/ }).waitFor();
  assert.equal(await form.count(), 0);
  assert.match(await page.locator(".extension-detail").innerText(), /接入完成/);
  return { passed: true, checks: ["添加和启用旧版 API 4 插件时传递清单声明的固定 username", "API 4 托管 HTTP 插件必填凭据与高级设置独立展示，启用后只读显示账号"] };
}

module.exports = { fn: channelSetup, opts: {} };
