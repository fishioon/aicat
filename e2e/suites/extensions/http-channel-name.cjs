const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const png = fs.readFileSync(path.join(__dirname, "../../../assets/window-icon.png"));

let iconRequests = 0;
let iconAvailable = true;

function upstream(req, res) {
  if (req.url === "/favicon.ico" || req.url === "/") {
    iconRequests++;
    return res.writeHead(404).end();
  }
  const endpoint = req.url.replace(/^\/next\//, "/");
  if (endpoint === "/v1/connect" && req.method === "POST") {
    let raw = "";
    req.on("data", (chunk) => (raw += chunk));
    req.on("end", () => {
      const body = JSON.parse(raw || "{}");
      if (body.password !== "fixture-token" || body.username !== "fixture-user") return res.writeHead(401).end();
      res.end(JSON.stringify({
        channel_id: "fixture", username: body.username, name: "服务名称", token: "sess-fixture", account_id: "user", capabilities: [],
        icon: iconAvailable ? "data:image/png;base64," + png.toString("base64") : undefined,
      }));
    });
    return;
  }
  if (req.headers.authorization !== "Bearer sess-fixture") return res.writeHead(401).end();
  if (endpoint === "/v1/messages") return res.end(JSON.stringify({
    cursor: "1",
    messages: [{ roomid: "示例会话", msgid: "1", from: "peer", msgtime: Date.now(), msgtype: "image", image: { width: 1 } }],
  }));
  if (endpoint === "/v1/messages?cursor=1")
    return setTimeout(() => res.end(JSON.stringify({ cursor: "1", messages: [] })), 100);
  res.writeHead(404).end();
}

async function httpChannelName({ page, fixturePort, rpc, navigate, wait, check, shot, stop, launch }) {
  const expectIcon = async (selector) => {
    const img = page.locator(selector + " img");
    await wait(() => img.evaluate((el) => el.complete && el.naturalWidth > 0));
    assert.equal(await img.getAttribute("src"), "data:image/png;base64," + png.toString("base64"));
  };
  const address = "127.0.0.1:" + fixturePort;
  const url = "http://" + address;
  await navigate("extensions");
  await page.locator("#channel-package-add").click();
  await page.getByText("接入 HTTP 消息源", { exact: true }).click();
  await page.locator("#http-add-url").fill(url);
  await page.locator("#http-add-username").fill("fixture-user");
  await page.locator("#http-add-token").fill("fixture-token");
  await page.locator("#http-add-name").fill("  工作微信  ");
  await shot("http-add");
  await page.locator("#http-channel-add").click();
  const title = page.locator(".extension-detail h1");
  const name = page.locator("#http-channel-name");
  const save = page.locator("#http-channel-save");
  await name.waitFor();
  assert.equal(await name.inputValue(), "工作微信");
  assert.equal(await page.locator("#extension-information").count(), 0);
  const id = await page.locator(".extension-detail").getAttribute("data-extension");
  const channel = async () => (await rpc("State")).extensions.find(x => x.id === id);
  await name.fill("");
  await save.click();
  await wait(async () => (await title.innerText()) === "服务名称");
  assert.equal((await channel()).enabled, false);
  assert.equal(iconRequests, 0);
  await expectIcon(".extension-emblem");
  await page.locator(`[id="feature-${id}"]`).click();
  await wait(async () => (await title.innerText()) === "服务名称");
  await wait(async () => (await rpc("ListRooms")).length === 1);
  const [room] = await rpc("ListRooms");
  assert.equal((await channel()).channelId,"fixture");
  await expectIcon(".extension-emblem");
  await expectIcon(`[id="extension-${id}"]`);
  assert.equal(iconRequests, 0);
  check("直接展示握手中的渠道图标");
  check("添加时保存渠道名称，清空后使用握手返回的服务名称");

  assert.equal(await page.locator("#http-channel-url, #http-channel-token").count(), 0);
  await assert.rejects(rpc("RegisterHTTPChannel", id, "其他渠道", url + "/other", "fixture-user", ""), /请先停用/);
  await assert.rejects(rpc("RegisterHTTPChannel", id, "其他渠道", url, "fixture-user", "other-token"), /请先停用/);
  assert.equal((await channel()).name, "服务名称");
  await name.fill("团队消息");
  await save.click();
  await wait(async () => (await title.innerText()) === "团队消息");
  assert((await channel()).enabled);
  await shot("http-rename");
  await navigate("messages");
  const badge = page.locator(".room-item .channel-icon");
  await expectIcon(".room-item .channel-icon");
  assert.equal(await badge.getAttribute("title"), "团队消息");
  assert.equal(await page.locator(".room-item").getAttribute("data-room-id"), room.id);
  await shot("http-messages");
  await page.locator("#room-channel-filter").click();
  assert((await page.locator('[data-channel="' + id + '"]').innerText()).includes("团队消息"));
  await expectIcon('[data-channel="' + id + '"]');
  await shot("http-filter");
  check("启用中改名后，原会话、渠道图标和筛选器同步更新");

  await stop();
  await launch();
  await navigate("extensions");
  await page.locator(`[id="extension-${id}"]`).click();
  assert.equal(await name.inputValue(), "团队消息");
  await wait(async () => (await rpc("State")).messageChannels[id]?.phase === "connected");
  await name.fill("");
  await save.click();
  await wait(async () => (await title.innerText()) === "服务名称");
  assert.deepEqual((await rpc("ListRooms")).map(x => x.id), [room.id]);
  await expectIcon(".extension-emblem");
  assert.equal(iconRequests, 0);
  check("连接、改名和重启均不探测站点图标");
  check("重启后保留自定义名称和凭据，清空名称可恢复自动取名");

  await rpc("SetPreferences", { language: "en", theme: "light" });
  await page.getByLabel("Channel name", { exact: true }).waitFor();
  await name.fill("消息");
  await save.click();
  await wait(async () => (await title.innerText()) === "消息");
  assert.equal(await page.locator(`[id="extension-${id}"]`).getAttribute("title"), "消息");
  await page.locator("#extensions-all").click();
  await page.locator("#extension-search").fill("消息");
  assert.equal(await page.locator(`[id="directory-extension-${id}"]` + " .ext-dir-name").innerText(), "消息");
  await expectIcon(`[id="directory-extension-${id}"]`);
  check("英文界面保留与翻译词条同名的自定义渠道名称");

  iconAvailable = false;
  await rpc("SetExtensionEnabled", id, false);
  const duplicate = await rpc("RegisterHTTPChannel", "", "", url, "fixture-user", "fixture-token");
  assert.equal(duplicate.existing,true);
  assert.equal(duplicate.id,id);
  await page.locator(`[id="directory-extension-${id}"]`).click();
  await name.fill("团队消息");
  await page.locator("#http-channel-url").fill(url + "/next");
  await page.locator("#http-channel-token").fill("fixture-token");
  await save.click();
  await wait(async () => (await rpc("State")).messageChannels[id].endpoint === url + "/next");
  await rpc("SetExtensionEnabled", id, true);
  await wait(async () => (await rpc("State")).messageChannels[id].phase === "connected");
  assert.equal((await rpc("State")).messageChannels[id].endpoint,url+"/next");
  assert.deepEqual((await rpc("ListRooms")).map(x=>x.id),[room.id]);
  assert.equal(iconRequests,0);
  await page.locator(`[id="extension-${id}"]` + " svg").waitFor();
  assert.equal((await rpc("State")).messageChannels[id].phase, "connected");
  await navigate("messages");
  await wait(async () => (await badge.first().innerText()) === "团");
  check("确认换址后 Room 不变，握手省略图标则恢复默认图标");
}

module.exports = { fn: httpChannelName, opts: { upstream, config: "" } };
