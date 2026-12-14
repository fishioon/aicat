const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { listenServer } = require("./_helpers.cjs");

async function httpOrigins({ page, root, proxyPort, wait }) {
  const seen = [];
  const ports = new Set();
  let release;
  const servers = await Promise.all(
    ["a", "b"].map((origin) =>
      listenServer((req, res) => {
        const chunks = [];
        req.on("data", (c) => chunks.push(c));
        req.on("end", () => {
          const body = Buffer.concat(chunks);
          seen.push({ origin, method: req.method, path: req.url, body: body.toString("base64"), auth: req.headers.authorization });
          if (req.url === "/events") {
            res.writeHead(200, { "Content-Type": "text/event-stream" });
            res.write("data: first\n\n");
            release = () => { if (!res.writableEnded && !res.destroyed) res.end("data: last\n\n"); };
            return;
          }
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify({ origin, method: req.method, path: req.url, body: body.toString("base64") }));
        });
      }),
    ),
  );
  const bases = servers.map((s) => `http://127.0.0.1:${s.port}`);
  const agent = new http.Agent({ keepAlive: true, maxSockets: 1 });
  const call = (target, body, auth, onData) =>
    new Promise((resolve, reject) => {
      const req = http.request(
        {
          host: "127.0.0.1", port: proxyPort, method: body ? "POST" : "GET", path: target, agent,
          headers: auth ? { Authorization: "Bearer " + auth } : {},
        },
        (res) => {
          const chunks = [];
          res.on("data", (c) => { chunks.push(c); onData?.(Buffer.concat(chunks)); });
          res.on("end", () => resolve({ status: res.statusCode, data: Buffer.concat(chunks) }));
          res.on("error", reject);
        },
      );
      req.on("socket", (s) => {
        if (s.localPort) ports.add(s.localPort);
        else s.once("connect", () => ports.add(s.localPort));
      });
      req.setTimeout(5000, () => req.destroy(new Error("origin fixture timed out")));
      req.on("error", reject);
      req.end(body);
    });
  const api = async (pathname = "/api/traffic?limit=2000") => {
    const res = await call(pathname);
    assert.equal(res.status, 200);
    return JSON.parse(res.data);
  };
  try {
    await page.locator("#nav-traffic").click();
    await page.locator("#recording").click();
    const first = await call(bases[0] + "/first", undefined, "fixture-origin-a");
    assert.equal(JSON.parse(first.data).origin, "a");
    await wait(async () => (await api()).items.length === 1);
    const second = await call(bases[1] + "/second", undefined, "fixture-origin-b");
    assert.equal(second.status, 200, "switching origins on the same proxy connection must return the requested response");
    assert.equal(JSON.parse(second.data).origin, "b", "a shared proxy connection must select the requested origin for every request");
    const payload = Buffer.from("中文\nquote' and binary\0end");
    for (const [i, origin] of ["a", "b"].entries()) {
      const res = await call(bases[i] + "/write", payload, "fixture-origin-" + origin);
      assert.deepEqual(JSON.parse(res.data), { origin, method: "POST", path: "/write", body: payload.toString("base64") });
    }
    let firstChunk;
    const arrived = new Promise((r) => (firstChunk = r));
    const streaming = call(bases[0] + "/events", undefined, "fixture-origin-a", (d) => {
      if (d.includes(Buffer.from("data: first\n\n"))) firstChunk();
    });
    streaming.catch(() => {});
    await arrived;
    assert(release);
    release();
    assert.equal((await streaming).data.toString(), "data: first\n\ndata: last\n\n");
    assert.equal(JSON.parse((await call(bases[1] + "/after-stream", undefined, "fixture-origin-b")).data).origin, "b");
    await wait(async () => (await api()).items.length === 6 && (await api()).items.every((r) => r.state === "completed"));
    assert.equal(ports.size, 1, "client-to-proxy TCP connection is reused throughout origins, controls and streaming");
    assert.equal(seen.filter((r) => r.origin === "a" && r.method === "POST").length, 1);
    assert.equal(seen.filter((r) => r.origin === "b" && r.method === "POST").length, 1);
    assert(seen.every((r) => r.auth === "Bearer fixture-origin-" + r.origin));
    for (const row of (await api()).items) {
      const detail = await api("/api/traffic/" + row.id);
      const response = await call("/api/bodies/" + detail.responseSent.body.id);
      if (row.url.endsWith("/events")) assert.equal(response.data.toString(), "data: first\n\ndata: last\n\n");
      else assert.equal(JSON.parse(response.data).origin, row.url.startsWith(bases[0]) ? "a" : "b");
    }
    await page.screenshot({ path: path.join(root, "http-origins.png") });
    return {
      passed: true,
      checks: [
        "同一代理 TCP 连接交替访问两个站点、控制 API 和 SSE，逐条到达正确站点",
        "二进制/Unicode/换行正文完整，凭据不串站点，POST 各提交一次",
        "抓包响应与实际站点一致，流式内容结束后可继续复用连接",
      ],
    };
  } finally {
    if (release) release();
    agent.destroy();
    for (const s of servers) await s.close();
    fs.writeFileSync(path.join(root, "upstream-seen.json"), JSON.stringify(seen, null, 2));
  }
}

module.exports = { opts: { upstream: false }, fn: httpOrigins };
