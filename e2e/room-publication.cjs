const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { createRegistry } = require("./fixtures/channel-registry.cjs");

async function wait(read, seconds = 30) {
  const deadline = Date.now() + seconds * 1000;
  while (Date.now() < deadline) {
    const value = await read();
    if (value) return value;
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
  throw new Error("Timed out waiting for " + read);
}

async function run() {
  const [binary, codex, output] = process.argv
    .slice(2)
    .map((x) => path.resolve(x));
  assert(
    binary && codex && output,
    "Usage: node e2e/room-publication.cjs AICAT_E2E CODEX NEW_OUTPUT",
  );
  fs.mkdirSync(output, { mode: 0o700 });
  const home = path.join(output, "home");
  const publicDir = path.join(output, "public");
  fs.mkdirSync(home);
  fs.mkdirSync(publicDir);
  const id = "fixture.publication",
    account = "publication-fixture",
    name = "@fixture/publication";
  const sent = path.join(output, "sent.jsonl");
  const registry = await createRegistry(
    output,
    {
      name,
      version: "1.0.0",
      type: "module",
      aicat: {
        api: 3,
        id,
        entry: "index.mjs",
        fields: [
          { key: "account", type: "string", required: true, label: "Account" },
        ],
        identityFields: ["account"],
        capabilities: { send: true },
      },
    },
    `import fs from 'node:fs';
export function createChannel(api) { return {
open() { return {opened:true} }, close() {},
async observe({query}) { if (query?.message) await api.publish([query.message]); return {} },
send(event) { fs.appendFileSync(${JSON.stringify(sent)}, JSON.stringify(event.data)+'\\n'); return {chatId:event.data.roomid, confirmation:'fixture'} }
} }`,
  );
  const listener = http.createServer();
  listener.listen(0, "127.0.0.1");
  await once(listener, "listening");
  const gateway = "127.0.0.1:" + listener.address().port;
  listener.close();
  await once(listener, "close");
  const fileListener = http.createServer();
  fileListener.listen(0, "127.0.0.1");
  await once(fileListener, "listening");
  const loopbackPort = fileListener.address().port;
  fileListener.close();
  await once(fileListener, "close");
  const baseURL = "http://127.0.0.1:" + loopbackPort + "/public/";
  fs.writeFileSync(
    path.join(home, "aicat.yaml"),
    JSON.stringify({
      gateway: {
        addr: gateway,
        publicFiles: { directory: publicDir, baseURL, loopbackPort },
      },
      roomDefaults: {
        model: "gpt-6.2-sol",
        automatic: true,
        trigger: { regex: { enabled: true, pattern: ".+" } },
      },
      systemProxy: { enabled: false },
      extensions: { traffic: { enabled: false } },
      messageExecution: {
        codexBinary: codex,
      },
    }),
  );
  const preview = path.join(output, "preview");
  const osState = path.join(output, "os-state.json");
  fs.writeFileSync(osState, '{"services":[],"trusted":true}');
  const log = fs.openSync(path.join(output, "app.log"), "w");
  const child = spawn(binary, ["--home", home], {
    env: {
      ...process.env,
      AICAT_E2E_BACKGROUND: "1",
      AICAT_E2E_OS_STATE: osState,
      AICAT_E2E_PREVIEW: preview,
    },
    stdio: ["ignore", log, log],
  });
  const report = {
    passed: false,
    checks: [],
    coverage:
      "Real Room runner, Codex model, messages_send and HTTP service. Synthetic channel and loopback public origin.",
  };
  try {
    const address = new URL(
      await wait(
        () => fs.existsSync(preview) && fs.readFileSync(preview, "utf8").trim(),
      ),
    );
    async function rpc(method, ...args) {
      const res = await fetch(new URL("/rpc", address), {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Aicat-Preview": address.searchParams.get("token"),
        },
        body: JSON.stringify({ method: "Desktop." + method, args }),
      });
      if (!res.ok)
        throw new Error(method + " " + res.status + " " + (await res.text()));
      return res.json();
    }
    await wait(
      async () =>
        (await rpc("State").catch(() => ({}))).gateway?.state === "ready",
    );
    await rpc("InstallChannelPackage", {
      id,
      name: "Publication",
      package: name,
      version: "1.0.0",
      format: "aicat",
      registry: registry.url,
      publisher: "fixture",
      summary: "Room publication E2E",
    });
    await rpc("ConfigureMessageChannel", id, {
      accountId: "",
      secret: "",
      values: { account },
    });
    await rpc("SetExtensionEnabled", id, true);
    await wait(
      async () =>
        (await rpc("State")).messageChannels[id].phase === "connected",
    );
    for (const [room, label] of [
      ["room-a", "蓝色小船"],
      ["room-b", "金色小鱼"],
      ["room-a", "绿色小树"],
    ]) {
      const known = new Set(report.checks.map((c) => c.url));
      await rpc("ReadExtensionData", id, {
        message: {
          msgid: crypto.randomUUID(),
          roomid: room,
          room_type: room === "room-a" ? "direct" : "group",
          from: "tester",
          msgtype: "text",
          msgtime: Date.now(),
          text: {
            content:
              "请把「" +
              label +
              "」做成一页可直接打开的网页，仅使用本句合成内容，只要标题，不需要插画、样式或脚本。回一句摘要和链接。",
          },
        },
      });
      const url = await wait(() => {
        const appLog = path.join(home, "logs", "aicat.log");
        if (
          fs.existsSync(appLog) &&
          fs.readFileSync(appLog, "utf8").includes('msg="message task failed"')
        )
          throw new Error("Room task failed; see " + appLog);
        if (!fs.existsSync(sent)) return;
        for (const line of fs
          .readFileSync(sent, "utf8")
          .trim()
          .split("\n")
          .filter(Boolean)) {
          const msg = JSON.parse(line);
          if (msg.roomid !== room) continue;
          const links =
            msg.text.content.match(/https?:\/\/[a-zA-Z0-9.:/_%-]+/g) || [];
          const found = links.find(
            (s) => s.startsWith(baseURL) && !known.has(s),
          );
          if (found) return found;
        }
      }, 420);
      const record = (await rpc("ListRooms")).find(
        (r) => r.conversation === room,
      );
      assert(url.startsWith(baseURL + record.id + "/"));
      const response = await fetch(url);
      assert.equal(response.status, 200);
      assert((await response.text()).includes(label));
      report.checks.push({ room, label, url, status: response.status });
      console.log("PASS", room, label);
    }
    report.passed = true;
  } finally {
    child.kill("SIGTERM");
    await registry.close();

    fs.closeSync(log);
    fs.writeFileSync(
      path.join(output, "report.json"),
      JSON.stringify(report, null, 2) + "\n",
    );
  }
}
run().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
