const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
const { buildTarball } = require("./_helpers.cjs");

async function channelSync({ page, root, rpc, wait, check, shot, fixture, settled }) {
  const id = "wecom-local";
  const key = "channel@wecom:A";
  const accountFile=path.join(root,"signed-in");
  const requests=path.join(root,"sync-requests");
  fs.writeFileSync(accountFile,"A");
  const field = { section: "群聊发送", type: "string", input: "regex" };
  const { file } = buildTarball(root, id, {
    "package.json": JSON.stringify({
      name: "@aicat/wecom-local", version: "1.0.0", type: "module",
      aicat: {
        id, channel_id: "wecom", api: 4, entry: "index.mjs",
        fields: [
          { ...field, key: "group_remark_pattern", label: "群聊备注正则", defaultValue: "^ai\\." },
        ],
        statusMessages: { "zh-Hans": {
          SETUP: "先在本机登录企业微信，再启用插件。若系统询问，请允许访问企业微信的本地文件。",
          CONNECTED: "已连接。",
        } },
      },
    }),
    "index.mjs": `import fs from "node:fs";
      const selected = () => fs.readFileSync(${JSON.stringify(accountFile)},"utf8");
      const account = process.env.AICAT_ACCOUNT_ID || selected();
      let settings;
      const server = Bun.serve({
        hostname: "127.0.0.1", port: 0,
        async fetch(req) {
          const url = new URL(req.url);
          if (selected() !== account)
            return Response.json({error:"ACCOUNT_INACTIVE"},{status:409});
          if (url.pathname === "/v1/connect") {
            const body=await req.json();
            if("username" in body) return new Response(null,{status:400});
            settings=body.config ?? {};
            return Response.json({ channel_id: "wecom", name: "Fixture", token: "fixture", account_id: account, capabilities: ["rooms"] });
          }
          if (url.pathname === "/v1/room") {
            const id=url.searchParams.get("roomid");
            return Response.json({id,type:id==="same"?"direct":"group",name:id,members:[]});
          }
          if (url.pathname === "/v1/messages") {
            await Bun.sleep(150);
            const cursor=url.searchParams.get("cursor");
            fs.appendFileSync(${JSON.stringify(requests)},JSON.stringify({account,cursor,settings})+"\\n");
            const messages=cursor?[]:["same","team"].map(roomid=>({roomid,msgid:roomid,from:"peer",msgtype:"text",msgtime:1,text:{content:account}}));
            return Response.json({cursor:"from-"+account,messages});
          }
          return new Response(null, { status: 404 });
        },
      });
      fs.writeFileSync(process.env.AICAT_PORT_FILE, "http://127.0.0.1:" + server.port + "\\n");`,
  });
  await rpc("SetPreferences", { language: "zh-Hans", theme: "light" });
  await rpc("InstallExtensionSource", { source: file });
  await page.locator("#nav-extensions").click();
  const open = () => page.locator("#extension-" + id).click();
  await open();
  const add = page.locator("#add-account");
  await add.waitFor();
  assert.equal(await page.locator("#feature-wecom-local, #account-triggers, #native-channel-settings, [data-account]").count(), 0);
  assert.match(await page.locator(".extension-detail").innerText(), /先在本机登录企业微信/);
  await shot("no-accounts");
  await add.click();
  await page.locator(`[data-account="${key}"]`).waitFor();
  assert.equal(await page.locator("#extension-settings-page").getAttribute("data-extension"), key);
  check("未添加账号时只显示添加入口，添加后才显示该账号的设置");
  const toggle = page.locator(`[id="feature-${key}"]`);
  const form = page.locator("#native-channel-settings form");
  const direct = page.locator("#account-direct-automatic");
  const group = page.locator("#account-group-automatic");
  const chat = page.locator("#account-direct-trigger-chat");
  const groupPattern = form.locator("#channel-group_remark_pattern");
  const save = form.getByRole("button", { name: "保存账号设置" });
  const config = async () => (await rpc("ReadExtensionConfig", key)).settings;
  assert.equal(await direct.getAttribute("aria-checked"),"false");
  assert.equal(await group.getAttribute("aria-checked"),"false");
  assert.equal(await form.locator("#channel-direct_remark_pattern").count(),0);
  assert.equal(await groupPattern.inputValue(), "^ai\\.");
  await wait(() => toggle.isEnabled());
  const advanced = form.locator("summary");
  assert.equal(await groupPattern.isVisible(),false);
  assert.equal(await page.locator(".xd-head-top .switch").count(),0);
  assert.equal(await page.locator(`[data-account="${key}"] [role=switch]`).getAttribute("aria-checked"),"false");
  assert.doesNotMatch(await page.locator(".extension-detail").innerText(),/先在本机登录企业微信/);
  const row = page.locator(`[data-account="${key}"]`);
  const nameBox = await row.locator("button.account-name").boundingBox();
  const hintBox = await row.locator(".account-hint").boundingBox();
  const toggleBox = await toggle.boundingBox();
  assert(hintBox.y >= nameBox.y + nameBox.height - 1);
  assert(toggleBox.x + toggleBox.width > nameBox.x + (await row.boundingBox()).width - 32);
  await shot("edit");
  const remove = page.locator('[data-action="extension-menu-remove-channel"]');
  await page.locator("#extension-menu").click();
  await page.locator("#popup").waitFor();
  assert.equal(await remove.count(), 0);
  await page.keyboard.press("Escape");
  fixture({ denyPostEvent: true });
  await toggle.click();
  await page.locator(".xd-state-text").filter({ hasText: "已连接" }).waitFor();
  assert(!fixture({}).postEventRequested);
  const focus = () => page.evaluate(() => window.dispatchEvent(new Event("focus")));
  const access = page.getByRole("button", { name: "打开系统设置" });
  assert.equal(await access.count(), 0);
  await advanced.click();
  await form.getByText("停用后可编辑").waitFor();
  assert(await groupPattern.isDisabled());
  await advanced.click();
  check("单账号在账号行核对启用，高级设置默认收起，连接时只读");
  const defaults = async () => (await rpc("State")).messageChannels[key].triggerDefaults;
  const rooms = async () => (await rpc("ListRooms")).filter(r=>r.accountId==="A");
  await wait(async () => (await rooms()).length===2);
  const room = async kind => (await rooms()).find(r=>r.room.type===kind);
  assert((await rooms()).every(r=>!r.settings.automatic));
  await shot("connected-paused");
  check("只同步时可连接并收到私聊和群聊，未申请模拟按键权限");
  await direct.click();
  await access.waitFor();
  assert(fixture({}).postEventRequested);
  assert.equal(await direct.getAttribute("aria-checked"), "false");
  assert.equal(await toggle.getAttribute("aria-checked"), "true");
  assert(!(await defaults()).direct.automatic);
  await shot("accessibility");
  await access.click();
  await wait(() => fixture({}).accessibilityOpened);
  fixture({ postEventRequested: false });
  await focus();
  await settled();
  assert(!(await defaults()).direct.automatic);
  assert(!fixture({}).postEventRequested);
  await page.locator("#account-triggers").getByRole("button",{ name: "取消", exact: true }).click();
  await access.waitFor({ state: "hidden" });
  await direct.click();
  await access.waitFor();
  fixture({ denyPostEvent: false });
  await focus();
  await wait(async () => (await room("direct")).settings.automatic);
  assert.equal((await room("group")).settings.automatic,false);
  check("新账号连接后私聊和群聊都保存消息，单独开启私聊不会开启群聊");
  await access.waitFor({ state: "hidden" });
  assert(!(await defaults()).group.automatic);
  check("主动请求被拒后保留连接，可取消或授权后返回，只启用私聊 Agent");
  fixture({ denyPostEvent: true, postEventRequested: false });
  await focus();
  await access.waitFor();
  assert(!fixture({}).postEventRequested);
  fixture({ denyPostEvent: false });
  await focus();
  await access.waitFor({ state: "hidden" });
  check("已开启的 Agent 仅检查授权，失效时提醒，恢复后提示消失");
  await chat.click();
  await wait(async () => !(await defaults()).direct.trigger.chat.enabled);
  await page.locator("#account-triggers .room-drawer-entry").first().click();
  await page.locator("#account-direct-trigger-regex").check();
  await page.locator("#account-direct-regex-pattern").fill("^你好");
  await page.locator(".room-modal .primary").click();
  await wait(async () => (await defaults()).direct.trigger.regex.pattern==="^你好");
  await group.click();
  await wait(async () => (await defaults()).group.automatic);
  assert.equal((await room("group")).settings.trigger.chat.enabled,true);
  assert.equal((await room("direct")).settings.trigger.regex.enabled,true);
  await rpc("UpdateRoomSettings",(await room("group")).id,{trigger:{chat:{enabled:false}}});
  await page.locator("#account-group-trigger-proactive").click();
  await wait(async () => (await room("group")).settings.trigger.proactive.enabled);
  assert.equal((await room("group")).settings.trigger.chat.enabled,false);
  assert.equal((await room("direct")).settings.trigger.proactive.enabled,false);
  check("启用期间可分别修改私聊和群聊默认规则，Room 只覆盖已改字段");
  await page.locator("#notice").waitFor({ state: "hidden" });
  await shot("connected");
  await page.locator("#extension-menu").click();
  await page.locator("#popup").waitFor();
  assert.equal(await remove.count(), 0);
  await page.keyboard.press("Escape");
  check("停用和启用时均无删除渠道操作");
  await toggle.click();
  await wait(()=>groupPattern.isEnabled());
  await advanced.click();
  await groupPattern.fill("");
  await save.click();
  await wait(async () => (await config())?.group_remark_pattern === "");
  assert.equal((await defaults()).direct.automatic,true);
  assert.equal((await defaults()).direct.trigger.regex.pattern,"^你好");
  await shot("custom");
  await add.click();
  await page.locator("#notice").filter({hasText:"该账号已接入"}).waitFor();
  assert.equal((await config()).group_remark_pattern, "");
  assert.equal(await page.locator("[data-account]").count(), 1);
  check("重新保存渠道配置保留触发规则");
  const switchTo=async account=>{
    const key = "channel@wecom:"+account;
    fs.writeFileSync(accountFile,account);
    fs.writeFileSync(requests,"");
    assert.equal((await rpc("ConfigureMessageChannel",id,{values:{}})).id,key);
    await rpc("SetExtensionEnabled",key,true);
    await wait(()=>fs.readFileSync(requests,"utf8").trim().split("\n").length>=2);
    assert.equal((await rpc("State")).messageChannels[key].accountId,account);
    await rpc("SetExtensionEnabled",key,false);
    return JSON.parse(fs.readFileSync(requests,"utf8").split("\n")[0]);
  };
  const first=(await rpc("ListRooms")).find(r=>r.accountId==="A");
  assert(first);
  const second=await switchTo("B");
  assert.equal(second.cursor,null);
  assert.deepEqual(second.settings,{});
  const other=(await rpc("ListRooms")).find(r=>r.accountId==="B");
  assert(other && other.id!==first.id);
  assert((await rpc("ListRooms")).filter(r=>r.accountId==="B").every(r=>!r.settings.automatic));
  await page.locator('[data-account="channel@wecom:B"] button.account-name').click();
  await wait(async () => (await groupPattern.inputValue()) === "^ai\\.");
  assert(!(await groupPattern.isVisible()));
  await advanced.click();
  await groupPattern.fill("^discard");
  assert(await add.isDisabled());
  assert(await page.locator(`[data-account="${key}"] button.account-name`).isDisabled());
  await form.getByText("放弃修改").click();
  assert.equal(await groupPattern.inputValue(), "^ai\\.");
  await groupPattern.fill("^other");
  await save.click();
  await wait(async () => (await rpc("ReadExtensionConfig","channel@wecom:B")).settings?.group_remark_pattern === "^other");
  await page.locator(`[data-account="${key}"] button.account-name`).click();
  await wait(async () => (await groupPattern.inputValue()) === "");
  assert.equal(await direct.getAttribute("aria-checked"),"true");
  check("选择账号后切换表单，保存 B 的规则不影响 A 的设置");
  const back=await switchTo("A");
  assert.equal(back.cursor,"from-A");
  assert.equal(back.settings.group_remark_pattern,"");
  assert.equal((await rpc("ListRooms")).length,4);
  assert.equal((await rpc("State")).messageChannels["channel@wecom:B"].triggerDefaults.direct.trigger.regex.enabled,false);
  assert.equal((await rpc("ReadRoomByID",first.id)).accountId,"A");
  check("切换账号不需要解绑，同名会话隔离，切回后恢复账号规则和游标");
  const bKey = "channel@wecom:B";
  await rpc("SetExtensionEnabled", key, true);
  await rpc("SetExtensionEnabled", bKey, true);
  const phases = async (a, b) => {
    const channels = (await rpc("State")).messageChannels;
    return channels[key].phase === a && channels[bKey].phase === b;
  };
  await wait(() => phases("connected", "standby"));
  await page.locator('[data-account="channel@wecom:B"]').getByText("等待切换").waitFor();
  fs.writeFileSync(accountFile, "C");
  await wait(() => phases("standby", "standby"));
  assert(!(await rpc("State")).messageChannels["channel@wecom:C"]);
  fs.writeFileSync(requests, "");
  fs.writeFileSync(accountFile, "B");
  await wait(() => phases("standby", "connected"));
  await wait(() => fs.readFileSync(requests,"utf8").trim());
  const resumed = JSON.parse(fs.readFileSync(requests,"utf8").split("\n")[0]);
  assert.equal(resumed.account, "B");
  assert.equal(resumed.cursor, "from-B");
  assert.equal(resumed.settings.group_remark_pattern, "^other");
  await page.locator("#extensions-all").click();
  await open();
  await page.locator(`[data-account="${bKey}"] button[aria-current="true"]`).waitFor();
  assert.equal(await direct.getAttribute("aria-checked"),"false");
  await page.locator(`[data-account="${key}"] button.account-name`).click();
  assert.equal(await direct.getAttribute("aria-checked"),"true");
  await page.locator(`[data-account="${bKey}"] button.account-name`).click();
  await page.locator(`#extension-settings-page[data-extension="${bKey}"]`).waitFor();
  assert.equal(await direct.getAttribute("aria-checked"),"false");
  assert.equal(await page.locator("dialog[open]").count(),0);
  await shot("select-connected");
  check("返回插件优先显示已连接账号，等待和已连接账号均可直接查看自己的设置");
  await rpc("SetExtensionEnabled", key, false);
  await rpc("SetExtensionEnabled", bKey, false);
  check("已绑定账号可以在后台启用并等待，切到未知账号全部暂停，切回只恢复当前账号");
  await page.locator('[data-account="channel@wecom:A"] button.account-name').click();
  await rpc("SetPreferences", { language: "en", theme: "dark" });
  await page.setViewportSize({ width: 820, height: 720 });
  await group.click();
  await wait(async () => !(await defaults()).group.automatic);
  fixture({ denyPostEvent: true, postEventRequested: false });
  await group.click();
  const englishAccess = page.getByRole("button", { name: "Open System Settings" });
  await englishAccess.last().waitFor();
  await wait(() => fixture({}).postEventRequested);
  await shot("accessibility-en");
  await page.locator(`[data-account="${bKey}"] button.account-name`).click();
  await englishAccess.waitFor({ state: "hidden" });
  fixture({ denyPostEvent: false });
  await focus();
  await settled();
  await page.locator(`[data-account="${key}"] button.account-name`).click();
  assert(!(await defaults()).group.automatic);
  assert(!(await rpc("State")).messageChannels[bKey].triggerDefaults.group.automatic);
  check("授权期间切换账号不会误启用任何账号的群聊 Agent");
  await advanced.click();
  await groupPattern.fill("^" + "a".repeat(255));
  await wait(() => form.evaluate(el => el.scrollWidth <= el.clientWidth));
  assert(!(await form.innerText()).includes("a".repeat(255)));
  await groupPattern.fill("^team\\.");
  await page.locator("#notice").waitFor({ state: "hidden" });
  await shot("narrow");
  await page.locator("#nav-messages").click();
  const target = await room("group");
  await page.locator(`[data-room-id="${target.id}"]`).click();
  await page.locator("#room-drawer-toggle[aria-expanded=false]").click();
  fixture({ denyPostEvent: true, postEventRequested: false });
  await page.locator("#room-automatic").click();
  await englishAccess.waitFor();
  assert(fixture({}).postEventRequested);
  assert(!(await room("group")).settings.automatic);
  await shot("accessibility-room");
  fixture({ denyPostEvent: false });
  await focus();
  await wait(async () => (await room("group")).settings.automatic);
  assert(!(await defaults()).group.automatic);
  check("单个会话启用 Agent 同样按需申请权限，不影响账号默认设置");
  check("英文深色窄窗口可编辑长备注规则，表单不横向溢出");
}
module.exports = { fn: channelSync, opts: {} };
