const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { buildTarball } = require("./_helpers.cjs");

async function channelWait({ page, root, rpc, wait, check }) {
  const id = "fixture-wait";
  const link = "http://127.0.0.1:6084/vnc.html?autoconnect=1&resize=scale";
  const login = path.join(root, "fixture-login");
  const { file } = buildTarball(root, id, {
    "package.json": JSON.stringify({
      name: "@fixture/wait", version: "1.0.0", type: "module",
      aicat: {
        id, api: 4, username: "local", entry: "index.mjs",
        fields: [],
        statusMessages: { "zh-Hans": { SETUP: "模拟登录", CONNECTED: "接入完成" } },
      },
    }),
    "index.mjs": `import fs from "node:fs";
      const server = Bun.serve({
        hostname: "127.0.0.1", port: 0,
        async fetch(req) {
          const url = new URL(req.url);
          if (req.method === "POST" && url.pathname === "/v1/connect") {
            if (!fs.existsSync(${JSON.stringify(login)})) {
              return Response.json({
                error: "请[打开登录页]({url})。帮助 https://example.org/ http://example.org/ file:///tmp/example",
                url: ${JSON.stringify(link)},
              }, { status: 503 });
            }
            return Response.json({ channel_id: ${JSON.stringify(id)}, username: "local", name: "WaitFixture", token: "sess-wait", account_id: "fixture-user", capabilities: [] });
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
  await page.locator(`[id="extension-${id}"]`).click();
  await page.locator(`[id="feature-${id}"]`).click();
  assert.equal(await page.locator("#native-channel-settings, #add-account").count(),0);
  const key=await wait(async ()=>(await rpc("State")).extensions.find(x=>x.channelId===id && x.packageSource==="managed")?.id);
  const toggle = page.locator(`[id="feature-${key}"]`);
  const guide = page.locator("#channel-initialization a").first();
  await guide.waitFor({ timeout: 5000 });
  assert.equal(await guide.getAttribute("href"), link);
  assert.equal(await guide.innerText(), "打开登录页");
  assert.equal(await toggle.innerText(), "取消启用");
  assert(await toggle.isEnabled());
  const state = await rpc("State");
  const ext = state.extensions.find(x => x.id === key);
  assert(ext.enabling && !ext.enabled && !state.messageChannels[key].error);
  await assert.rejects(rpc("SetExtensionEnabled", key, true), /正在执行其他操作/);
  let opened;
  await page.route("**/rpc", async route => {
    const { method, args } = route.request().postDataJSON();
    if (method !== "Desktop.OpenLink") return route.continue();
    opened = args[0];
    await route.fulfill({json:null});
  });
  await guide.click();
  await wait(() => opened === link);
  await assert.rejects(rpc("OpenLink", "http://127.0.0.1.example.org/"), /链接地址/);
  await assert.rejects(rpc("OpenLink", "file:///tmp/example"), /链接地址/);
  check("绑定前显示动态提示，点击本机链接保留查询参数，外部 HTTP 与文件链接不可用");
  await page.screenshot({path:path.join(root, "waiting.png")});
  await toggle.click();
  await wait(async () => (await toggle.getAttribute("aria-label")) === "启用" && await toggle.isEnabled());
  const cancelled = await rpc("State");
  assert(!cancelled.extensions.find(x => x.id === key).enabled);
  assert(!cancelled.messageChannels[key].error && !cancelled.messageChannels[key].progress);
  assert.equal(await guide.count(), 0);
  check("等待期间可取消并清除登录提示");
  await toggle.click();
  await guide.waitFor({ timeout: 5000 });
  fs.writeFileSync(login, "ok");
  await page.locator(".xd-state-text").filter({hasText:"已连接"}).waitFor();
  assert.equal(await page.locator(`[id="extension-${key}"]` + ", #add-account").count(),0);
  await page.locator("#extension-information summary").click();
  await page.locator(`[id="${key}-status"]`).filter({ hasText: "fixture-user" }).waitFor({timeout:5000});
  assert.equal(await guide.count(), 0);
  assert((await rpc("State")).extensions.find(x => x.id === key).enabled);
  check("再次启用后完成登录即可绑定账号");
}

module.exports = { fn: channelWait, opts: {} };
