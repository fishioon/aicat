const assert = require("node:assert/strict");
const { buildTarball } = require("./_helpers.cjs");

async function channelSync({ page, root, rpc, wait, check, shot }) {
  const id = "wecom-local";
  const key = id + ":local";
  const field = { section: "消息同步", type: "string", input: "regex" };
  const { file } = buildTarball(root, id, {
    "package.json": JSON.stringify({
      name: "@aicat/wecom-local", version: "1.0.0", type: "module",
      aicat: {
        id, channel_id: "wecom", api: 4, username: "local", entry: "index.mjs",
        fields: [
          { ...field, key: "direct_remark_pattern", label: "私聊备注正则" },
          { ...field, key: "group_remark_pattern", label: "群聊备注正则", defaultValue: "^ai\\." },
        ],
        statusMessages: { "zh-Hans": {
          SETUP: "先在本机登录企业微信，再启用插件。若系统询问，请允许访问企业微信的本地文件。",
          CONNECTED: "已连接。私聊和群聊按「消息同步」中的备注正则筛选。",
        } },
      },
    }),
    "index.mjs": `import fs from "node:fs";
      const server = Bun.serve({
        hostname: "127.0.0.1", port: 0,
        async fetch(req) {
          const url = new URL(req.url);
          if (url.pathname === "/v1/connect")
            return Response.json({ channel_id: "wecom", username: "local", name: "Fixture", token: "fixture", account_id: "1000000000000001", capabilities: [] });
          if (url.pathname === "/v1/messages") {
            await Bun.sleep(150);
            return Response.json({ cursor: url.searchParams.get("cursor") || "1", messages: [] });
          }
          return new Response(null, { status: 404 });
        },
      });
      fs.writeFileSync(process.env.AICAT_PORT_FILE, "http://127.0.0.1:" + server.port + "\\n");`,
  });
  await rpc("SetPreferences", { language: "zh-Hans", theme: "light" });
  await rpc("InstallExtensionSource", { source: file });
  await rpc("ConfigureMessageChannel", id, { values: {} });
  await page.locator("#nav-extensions").click();
  const open = () => page.locator("#extension-" + id).click();
  await open();
  const toggle = page.locator(`[id="feature-${key}"]`);
  const form = page.locator("#native-channel-settings form");
  const direct = form.getByRole("combobox", { name: "私聊同步范围" });
  const group = form.getByRole("combobox", { name: "群聊同步范围" });
  const pattern = form.locator("#channel-direct_remark_pattern");
  const groupPattern = form.locator("#channel-group_remark_pattern");
  const save = form.getByRole("button", { name: "保存渠道配置" });
  const config = async () => (await rpc("ReadExtensionConfig", key)).settings;
  assert.equal(await direct.locator("option:checked").textContent(), "全部私聊");
  assert.equal(await pattern.count(), 0);
  assert.equal(await groupPattern.inputValue(), "^ai\\.");
  await wait(() => toggle.isEnabled());
  await shot("edit");
  const remove = page.locator('[data-action="extension-menu-remove-channel"]');
  await page.locator("#extension-menu").click();
  await remove.click();
  await page.getByRole("button", { name: "取消", exact: true }).click();
  await toggle.click();
  await page.locator(".xd-state-text").filter({ hasText: "已连接" }).waitFor();
  await form.getByText("停用后可编辑").waitFor();
  assert.equal(await form.locator("input,select,button").count(), 0);
  assert.match(await form.innerText(), /全部私聊/);
  assert.match(await form.innerText(), /以「ai\.」开头/);
  await page.locator("#notice").waitFor({ state: "hidden" });
  await shot("connected");
  await page.locator("#extension-menu").click();
  await page.locator("#popup").waitFor();
  assert.equal(await remove.count(), 0);
  await page.keyboard.press("Escape");
  check("停用后可从更多菜单发起并取消删除，启用后隐藏该操作");
  check("默认全部私聊和群备注前缀以只读文本展示");
  await toggle.click();
  await direct.selectOption({ label: "按备注匹配" });
  for (const value of ["", "  ", "[", "a".repeat(257)]) {
    await pattern.fill(value);
    assert.equal(await pattern.evaluate(el => el.checkValidity()), false);
    assert(await toggle.isDisabled());
  }
  await pattern.fill("^客户");
  await group.selectOption({ label: "不同步" });
  assert.equal(await groupPattern.count(), 0);
  assert.match(await form.innerText(), /停止同步和发送群消息/);
  await group.selectOption({ label: "按备注匹配" });
  assert.equal(await groupPattern.inputValue(), "^ai\\.");
  await group.selectOption({ label: "不同步" });
  await page.locator("#notice").waitFor({ state: "hidden" });
  await shot("custom");
  await save.click();
  await wait(async () => (await config())?.group_remark_pattern === "");
  assert.equal((await config()).direct_remark_pattern, "^客户");
  check("选择备注匹配时拒绝空白、非法和过长表达式，切换时保留草稿");
  await page.locator("#extensions-all").click();
  await open();
  assert.equal(await pattern.inputValue(), "^客户");
  assert.equal(await group.locator("option:checked").textContent(), "不同步");
  await direct.selectOption({ label: "全部私聊" });
  await save.click();
  await wait(async () => (await config()).direct_remark_pattern === "");
  assert.equal((await config()).group_remark_pattern, "");
  check("明确保存空字符串后群聊保持关闭，私聊可切回全部同步");
  await rpc("SetPreferences", { language: "en", theme: "dark" });
  await page.setViewportSize({ width: 820, height: 720 });
  await form.getByRole("combobox", { name: "Sync scope for Group chats" }).selectOption({ label: "Match remarks" });
  await groupPattern.fill("^" + "a".repeat(255));
  await wait(() => form.evaluate(el => el.scrollWidth <= el.clientWidth));
  assert(!(await form.innerText()).includes("a".repeat(255)));
  await groupPattern.fill("^team\\.");
  await page.locator("#notice").waitFor({ state: "hidden" });
  await shot("narrow");
  check("英文深色窄窗口可编辑长备注规则，表单不横向溢出");
}
module.exports = { fn: channelSync, opts: {} };
