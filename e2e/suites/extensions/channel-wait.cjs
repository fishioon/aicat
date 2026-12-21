const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { buildTarball } = require("./_helpers.cjs");

async function channelWait({ page, root, rpc, wait, check }) {
  const id = "fixture-wait";
  const link = "http://127.0.0.1:6084/vnc.html?autoconnect=1&resize=scale";
  const login = path.join(root, "fixture-login");
  const aborted = path.join(root, "fixture-aborted");
  const { file } = buildTarball(root, id, {
    "package.json": JSON.stringify({
      name: "@fixture/wait", version: "1.0.0", type: "module",
      aicat: {
        id, api: 3, entry: "index.mjs", selfField: "accountId", identityFields: ["accountId"],
        fields: [{ key: "accountId", label: "账号", type: "string", required: true, prepared: true }],
        statusMessages: { "zh-Hans": { SETUP: "模拟登录", CONNECTED: "接入完成" } },
      },
    }),
    "index.mjs": `import fs from "node:fs";
      import { setTimeout as sleep } from "node:timers/promises";
      export function createChannel(api) {
        return { async open() {
          api.signal.addEventListener("abort", () => fs.writeFileSync(${JSON.stringify(aborted)}, "closed"));
          api.status("connecting", {
            steps: ["启动", "登录", "同步"], current: 1,
            hint: "请[打开登录页]({url})。帮助 https://example.org/ http://example.org/ file:///tmp/example", url: "${link}",
          });
          while (!fs.existsSync(${JSON.stringify(login)})) await sleep(100, undefined, { signal: api.signal });
          api.status("connected");
          return {values:{accountId:"fixture-user"}};
        }, close() {} };
      }`,
  });
  await rpc("SetPreferences", { language: "zh-Hans", theme: "light" });
  await rpc("InstallExtensionSource", { source: file });
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-" + id).click();
  const toggle = page.locator("#feature-" + id);
  const guide = page.locator("#channel-initialization a").first();
  await toggle.click();
  await guide.waitFor({ timeout: 5000 });
  assert.equal(await guide.getAttribute("href"), link);
  assert.equal(await guide.innerText(), "打开登录页");
  assert.equal(await page.locator("#channel-initialization [aria-current=step] .step-label").innerText(), "登录");
  assert.equal(await page.locator("#channel-initialization li").count(), 3);
  assert.equal(await page.locator("#channel-initialization a").count(), 2);
  assert.equal(await toggle.innerText(), "取消启用");
  assert(await toggle.isEnabled());
  const state = await rpc("State");
  const ext = state.extensions.find(x => x.id === id);
  assert(ext.enabling && !ext.enabled && !state.messageChannels[id].error);
  await assert.rejects(rpc("SetExtensionEnabled", id, true), /正在执行其他操作/);
  await assert.rejects(rpc("ConfigureMessageChannel", id, { values: {} }), /正在执行其他操作/);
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
  await page.locator("#nav-settings").click();
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-" + id).click();
  await guide.waitFor({timeout:3000});
  await toggle.click();
  await wait(() => fs.existsSync(aborted));
  await wait(async () => (await toggle.getAttribute("aria-label")) === "启用" && await toggle.isEnabled());
  const cancelled = await rpc("State");
  assert(!cancelled.extensions.find(x => x.id === id).enabled);
  assert(!cancelled.messageChannels[id].error && !cancelled.messageChannels[id].progress);
  assert.equal(await guide.count(), 0);
  check("等待期间可查询状态、切换页面和取消，取消后触发 AbortSignal 并清除提示");
  await toggle.click();
  await guide.waitFor({ timeout: 5000 });
  fs.writeFileSync(login, "ok");
  await page.locator("#" + id + "-status").filter({ hasText: "fixture-user" }).waitFor({timeout:5000});
  assert.equal(await guide.count(), 0);
  assert((await rpc("State")).extensions.find(x => x.id === id).enabled);
  check("再次启用后模拟扫码，无需重试即可完成绑定");
}

module.exports = { fn: channelWait, opts: {} };
