const assert = require("node:assert/strict");
const { buildTarball } = require("./_helpers.cjs");

async function channelSetup({ page, root, rpc, wait }) {
  const id = "fixture-setup";
  const { file } = buildTarball(root, id, {
    "package.json": JSON.stringify({
      name: "@fixture/setup", version: "1.0.0", type: "module",
      aicat: {
        id, api: 3, entry: "index.mjs", selfField: "account",
        fields: [
          { key: "account", label: "账号", type: "string", required: true, prepared: true },
          { key: "token", label: "Token", type: "secret", required: true, hint: { "zh-Hans": "测试凭据" } },
          { key: "port", label: "端口", type: "string", input: "port", placeholder: "6080" },
        ],
        statusMessages: { "zh-Hans": { SETUP: "填写令牌", CONNECTED: "接入完成" } },
      },
    }),
    "index.mjs": `export function createChannel(api) {
      return { open() { api.status("connected"); return { values: { account: "fixture-user" } }; }, close() {} };
    }`,
  });
  await rpc("SetPreferences", { language: "zh-Hans", theme: "light" });
  await rpc("InstallExtensionSource", { source: file });
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-" + id).click();
  const toggle = page.locator("#feature-" + id);
  const form = page.locator("#native-channel-settings form");
  const token = form.locator("#channel-token");
  const port = form.locator("#channel-port");
  await token.waitFor();
  assert(await toggle.isDisabled());
  assert.equal(await form.locator("#channel-account").count(), 0);
  assert.equal(await form.locator("input:visible").count(), 1);
  assert.match(await form.innerText(), /测试凭据/);
  assert.equal(await token.getAttribute("placeholder"), "");
  assert.equal(await token.getAttribute("required"), "");
  await assert.rejects(rpc("ConfigureMessageChannel", id, { values: { account: "manual", token: "test" } }), /自动获取/);
  await token.fill("fixture-secret");
  await form.locator("summary").click();
  assert.equal(await port.getAttribute("placeholder"), "6080");
  await port.fill("65536");
  await form.locator(".acts button").click();
  assert.equal(await port.evaluate(el => el.validity.valid), false);
  assert(await toggle.isDisabled());
  await port.fill("6081");
  await form.locator(".acts button").click();
  await wait(() => toggle.isEnabled());
  assert.equal(await token.inputValue(), "");
  assert.match(await token.getAttribute("placeholder"), /已保存/);
  assert(!JSON.stringify(await rpc("State")).includes("fixture-secret"));
  assert.deepEqual((await rpc("ReadExtensionConfig", id)).settings, { port: "6081" });
  await toggle.click();
  await page.locator("#" + id + "-status").filter({ hasText: "fixture-user" }).waitFor();
  assert.equal(await form.count(), 0);
  assert.match(await page.locator(".extension-detail").innerText(), /接入完成/);
  return { passed: true, checks: ["自动字段只由插件回填，必填凭据与高级设置独立展示，启用后只读显示账号"] };
}

module.exports = { fn: channelSetup, opts: {} };
