const assert = require("node:assert/strict");

let loggedIn = false;
let connectCalls = 0;
let poll;
let tickets = 0;

function upstream(req, res) {
  if (req.url === "/v1/connect") {
    assert.equal(req.method,"POST");
    let raw = "";
    req.on("data", (chunk) => (raw += chunk));
    req.on("end", () => {
      const body = JSON.parse(raw || "{}");
      connectCalls++;
      if (!loggedIn) {
        return res.writeHead(503).end(JSON.stringify({
          error: "请先登录。帮助 https://example.org/help",
          url: "/login#fixture",
        }));
      }
      return res.end(JSON.stringify({ channel_id: "http-login", username: body.username, token: "sess-login", account_id: "alice", name: "模拟服务", url: "/desktop", capabilities: [] }));
    });
    return;
  }
  if (req.url === "/desktop") {
    assert.equal(req.method, "POST");
    assert.equal(req.headers.authorization, "Bearer sess-login");
    return res.end(JSON.stringify({ url: "/view#ticket-" + ++tickets }));
  }
  if (req.url === "/v1/messages") {
    poll = res;
    return;
  }
  res.writeHead(404).end();
}

async function httpLogin({ page, fixturePort, rpc, navigate, wait, check, shot }) {
  const address = "http://127.0.0.1:" + fixturePort;
  const id = "channel@http-login:alice";
  const loginURL = address + "/login#fixture";
  const opens = [], resumes = [];
  await page.route("**/rpc", route => {
    const { method, args } = route.request().postDataJSON();
    if (method === "Desktop.OpenLink") {
      opens.push(args[0]);
      return route.fulfill({ json: null });
    }
    if (method === "Desktop.ResumeHTTPLogin") resumes.push(args[0]);
    return route.continue();
  });
  await navigate("extensions");
  await page.locator("#channel-package-add").click();
  await page.getByText("接入 HTTP 消息源", { exact: true }).click();
  await page.locator("#http-add-url").fill(address);
  await page.locator("#http-add-username").fill("alice");
  await page.locator("#http-channel-add").click();
  const toggle = page.locator(`[id="feature-${id}"]`);
  const login = page.locator("#channel-initialization a").filter({ hasText: "打开登录页面" });
  const web = page.getByRole("button", {name:"打开网页", exact:true});
  const state = async () => (await rpc("State")).messageChannels[id];
  await login.waitFor({timeout:5000});
  assert.equal(await login.getAttribute("href"), loginURL);
  assert.equal(await state(), undefined);
  assert.equal(await web.count(), 0);
  loggedIn = true;
  await toggle.waitFor({timeout:5000});
  check("首次接入等待登录，确认账号之后才创建渠道");
  loggedIn = false;
  await toggle.click();
  await login.waitFor({timeout:5000});
  assert.equal(await login.getAttribute("href"), loginURL);
  await page.getByText("https://example.org/help", { exact: true }).click();
  await wait(() => opens.length === 1);
  assert.deepEqual(resumes, []);
  assert.equal(opens[0], "https://example.org/help");
  const connect = async () => {
    const previous = connectCalls;
    loggedIn = true;
    await login.click();
    await wait(() => connectCalls > previous && poll, 1500);
    await wait(async () => (await state()).phase === "connected");
    await login.waitFor({state:"detached",timeout:3000});
    assert.equal(opens.at(-1), loginURL);
    assert.equal(resumes.at(-1), id);
  };
  await connect();
  check("仅点击登录链接会唤醒当前 HTTP 渠道，普通帮助链接不改变轮询");

  await web.waitFor();
  await shot("connected-web");
  assert.equal(tickets, 0);
  for (const n of [1, 2]) {
    await web.click();
    await wait(() => opens.at(-1) === address + "/view#ticket-" + n);
  }
  assert.equal(tickets, 2);
  assert(!JSON.stringify(await state()).includes("ticket-"));
  assert(!JSON.stringify(await state()).includes("sess-login"));
  assert.deepEqual(resumes,[id]);
  check("连接后由当前会话按需换取网页地址，再次打开使用新票据，页面状态不含凭据");
  loggedIn = false;
  poll.writeHead(503).end(JSON.stringify({error:"请重新登录", url:"/login#fixture"}));
  poll = undefined;
  await login.waitFor({timeout:5000});
  assert.equal(await page.locator(`[id="${id}-status"]`).count(), 0);
  assert.equal(await web.count(), 0);
  await assert.rejects(rpc("ChannelWebURL", id), /当前渠道无法打开网页/);
  await connect();
  assert.deepEqual(resumes,[id,id]);
  await web.waitFor();
  check("已启用渠道登录失效时可从详情页重新打开登录链接并恢复收取消息");

  await toggle.click();
  await wait(async () => (await state()).phase === "stopped");
  loggedIn = false;
  await toggle.click();
  await login.waitFor({timeout:5000});
  await toggle.click();
  await wait(async () => (await state()).phase === "stopped");
  assert.equal((await state()).progress, undefined);
  assert.equal(await web.count(), 0);
  check("取消启用可结束等待并清除登录提示");
}

module.exports = { fn: httpLogin, opts: { upstream, config: "" } };
