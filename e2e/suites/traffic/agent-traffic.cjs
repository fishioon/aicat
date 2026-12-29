const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { request: rawRequest } = require("../../fixtures/http.cjs");
const { freePort } = require("../../lib/harness.cjs");
const { listenServer, clearTrafficUI } = require("./_helpers.cjs");

async function agentTraffic({ page, root, home, proxyPort, current, wait, stop, launch }) {
  await stop();
  fs.writeFileSync(
    path.join(home, "aicat.yaml"),
    "extensions:\n  traffic:\n    enabled: true\nui:\n  language: zh-Hans\n  theme: light\ntraffic:\n  recording: true\n  maxRecords: 12\n  maxBodyBytes: 2097152\n  maxTotalBodyBytes: 8388608\n",
  );
  await launch();
  const token = fs.readFileSync(path.join(home, "credentials/mcp-token"), "utf8").trim();
  assert.equal(fs.statSync(path.join(home, "credentials/mcp-token")).mode & 0o777, 0o600);
  let rpcID = 0;
  const transcript = [];
  const releases = new Map();
  const upstream = await listenServer((req, res) => {
    if (req.url === "/waiting") {
      releases.set(req.url, () => { if (!res.writableEnded && !res.destroyed) res.end("headers arrived"); });
      return;
    }
    if (req.url.startsWith("/stream")) {
      res.writeHead(200, { "Content-Type": "text/event-stream" });
      res.write("data: first\n\n");
      releases.set(req.url, () => { if (!res.writableEnded && !res.destroyed) res.end("data: last\n\n"); });
      return;
    }
    if (req.url === "/reset-upstream") return req.socket.destroy();
    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      res.writeHead(200, { "Content-Type": "application/octet-stream", "X-Repeat": ["first", "second"] });
      res.end(req.method === "GET" ? Buffer.from(req.url) : Buffer.concat(chunks));
    });
  });
  const authority = `127.0.0.1:${upstream.port}`;
  const ipv6 = await listenServer((req, res) => res.end("ipv6 response"), "::1");
  const ipv6Authority = `[::1]:${ipv6.port}`;
  const closedPort = await freePort();
  const req = (method, target, body, headers = {}) => rawRequest(proxyPort, target, { method, headers, body, timeout: 10000 });
  const api = async (pathname = "/api/traffic?limit=2000") => {
    const res = await req("GET", pathname);
    assert.equal(res.status, 200);
    return JSON.parse(res.data);
  };
  let mcpSessionID = "";
  const rpc = async (method, params = {}, target = "/mcp") => {
    const res = await req("POST", target, JSON.stringify({ jsonrpc: "2.0", id: ++rpcID, method, params }), {
      Authorization: "Bearer " + token,
      "Content-Type": "application/json",
      Accept: "application/json, text/event-stream",
      ...(mcpSessionID && method !== "initialize" ? { "Mcp-Session-Id": mcpSessionID } : {}),
    });
    assert.equal(res.status, 200);
    if (res.headers?.["mcp-session-id"]) mcpSessionID = res.headers["mcp-session-id"];
    const result = JSON.parse(res.data);
    transcript.push({
      method,
      params,
      result: result.error || (result.result?.isError ? result.result : {
        ids: result.result?.structuredContent?.items?.map((i) => i.id),
        info: result.result?.structuredContent?.info,
        nextPage: result.result?.structuredContent?.nextPage,
      }),
    });
    return result;
  };
  const tool = async (name, args) => {
    const res = await rpc("tools/call", { name, arguments: args });
    if (res.error || res.result?.isError) assert.fail(`${name}: ${JSON.stringify(res)}`);
    return res.result.structuredContent;
  };
  const rejected = async (name, args) => {
    const res = await rpc("tools/call", { name, arguments: args });
    assert(res.error || res.result?.isError, `${name} must reject ${JSON.stringify(args)}`);
  };
  const send = (pathname, body) =>
    req(body ? "POST" : "GET", `http://${authority}${pathname}`, body, {
      "Content-Type": "application/octet-stream",
      "X-Repeat": ["one", "two"],
    });
  const recordFor = async (pathname) => {
    await wait(async () => (await api()).items.some((i) => i.url.endsWith(pathname) && !["request", "response"].includes(i.state)));
    return (await api()).items.find((i) => i.url.endsWith(pathname));
  };
  const info = (body) => ({
    state: body.info.state,
    observed: body.info.observed,
    captured: body.info.captured,
    returnedTruncated: body.returnedTruncated,
    returnedBytes: Buffer.from(body.data, "base64").length,
  });
  const summary = { pages: [], bodies: [] };
  try {
    const initialized = await rpc("initialize", {
      protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "aicat-product-review", version: "1" },
    });
    assert(initialized.result.instructions.includes("untrusted"));
    const advertised = (await rpc("tools/list")).result.tools;
    for (const name of ["traffic_list", "traffic_get", "traffic_body"])
      assert(advertised.find((t) => t.name === name).annotations.readOnlyHint);
    fs.writeFileSync(path.join(root, "tools.json"), JSON.stringify(advertised, null, 2));

    await rpc("tools/list", {}, `http://127.0.0.1:${proxyPort}/mcp`);
    const ownControl = (await api()).items;
    assert.equal(ownControl.length, 0, "absolute-form requests to aicat's own control authority must not enter captured traffic");

    const payload = Buffer.from([0, 1, 255, 39, 10, 65]);
    assert.deepEqual((await send("/echo-needle", payload)).data, payload);
    for (let i = 0; i < 4; i++) await send(`/page-${i}`);
    await req("GET", `http://127.0.0.1:${closedPort}/disconnect`);
    const failed = await recordFor("/disconnect");
    assert.equal(failed.state, "failed");

    const first = await tool("traffic_list", { limit: 2 });
    const baselineIDs = (await api()).items.map((i) => i.id);
    assert.equal(typeof first.nextPage, "string");
    await send("/arrived-after-first-page");
    const ids = first.items.map((i) => i.id);
    let cursor = first.nextPage;
    while (cursor) {
      const next = await tool("traffic_list", { limit: 2, before: cursor });
      summary.pages.push(next.items.map((i) => i.id));
      assert(next.items.every((i) => i.id < Number(cursor)));
      ids.push(...next.items.map((i) => i.id));
      cursor = next.nextPage;
    }
    assert.deepEqual(ids, baselineIDs);
    assert.equal(new Set(ids).size, ids.length);

    summary.httpPages = [];
    let httpPage = await api("/api/traffic?limit=2");
    const httpIDs = [];
    while (true) {
      summary.httpPages.push(httpPage.items.map((i) => i.id));
      httpIDs.push(...httpPage.items.map((i) => i.id));
      if (!httpPage.nextPage) break;
      httpPage = await api("/api/traffic?limit=2&before=" + encodeURIComponent(httpPage.nextPage));
    }
    assert.deepEqual(httpIDs, (await api()).items.map((i) => i.id));
    assert.equal((await tool("traffic_list", { limit: 1 })).items.length, 1);
    assert.equal((await tool("traffic_list", { before: "0", state: "" })).items.length, baselineIDs.length + 1);

    const byAuthority = await api("/api/traffic?host=" + encodeURIComponent(authority));
    assert.equal(byAuthority.items.length, (await api()).items.filter((i) => new URL(i.url).host === authority).length);
    const filtered = await tool("traffic_list", { host: authority, method: "post", query: "needle", state: "completed" });
    assert.equal(filtered.items.length, 1);
    assert.deepEqual((await tool("traffic_list", { state: "failed" })).items.map((i) => i.id), [failed.id]);
    assert.deepEqual((await api("/api/traffic?state=failed")).items.map((i) => i.id), [failed.id]);
    assert.equal((await tool("traffic_list", { query: "no-such-fixture" })).items.length, 0);

    for (const limit of [-1, 0, 201, "2"]) await rejected("traffic_list", { limit });
    for (const before of [0, 1, -1, "bad", "1.5", "18446744073709551616", {}, null, false]) await rejected("traffic_list", { before });
    await rejected("traffic_list", { state: "not-a-state" });
    assert.equal((await tool("traffic_list", { before: "18446744073709551615" })).items.length, baselineIDs.length + 1);
    for (const suffix of ["limit=0", "limit=2001", "limit=bad", "before=bad", "before=-1"])
      assert.equal((await req("GET", "/api/traffic?" + suffix)).status, 400);
    for (const args of [{}, { id: 0 }, { id: -1 }, { id: "2" }, { id: 1.5 }]) await rejected("traffic_get", args);
    for (const args of [{}, { id: "" }, { id: 2 }, { id: "not-retained" }]) await rejected("traffic_body", args);

    const failure = await tool("traffic_get", { id: failed.id });
    assert(failure.error && !failure.responseSent);
    await req("GET", `http://${ipv6Authority}/ipv6`);
    const ipv6Record = await recordFor("/ipv6");
    for (const host of ["::1", "[::1]", ipv6Authority])
      assert.deepEqual((await tool("traffic_list", { host })).items.map((i) => i.id), [ipv6Record.id]);
    assert.equal((await tool("traffic_list", { host: "[::1]:1" })).items.length, 0);
    await req("GET", `http://localhost:${upstream.port}/case-host`);
    const caseHost = await recordFor("/case-host");
    assert.deepEqual((await tool("traffic_list", { host: "LOCALHOST" })).items.map((i) => i.id), [caseHost.id]);
    assert((await tool("traffic_list", { host: "127.0.0.1" })).items.some((i) => i.id === failed.id));

    const echo = await tool("traffic_get", { id: filtered.items[0].id });
    assert.deepEqual(echo, await api("/api/traffic/" + echo.id));
    for (const point of ["requestReceived", "requestSent", "responseReceived", "responseSent"]) {
      const body = await tool("traffic_body", { id: echo[point].body.id });
      assert.deepEqual(Buffer.from(body.data, "base64"), payload);
      assert.equal(body.info.state, "complete");
      assert.equal(body.returnedTruncated, false);
      const raw = await req("GET", "/api/bodies/" + echo[point].body.id);
      assert.deepEqual(raw.data, payload);
      assert.equal(raw.headers["x-aicat-body-state"], "complete");
    }
    assert.deepEqual(echo.requestReceived.headers["X-Repeat"], ["one", "two"]);
    assert.deepEqual(echo.responseSent.headers["X-Repeat"], ["first", "second"]);

    await page.locator("#nav-traffic").click();
    await page.locator(`.traffic-row[data-id="${echo.id}"]`).click();
    const responsePane = page.locator('[data-side="response"]');
    await responsePane.locator('[data-view="body"]').click();
    await responsePane.locator("pre.body").waitFor();
    assert.equal(await responsePane.locator("pre.body").textContent(), "00 01 ff 27 0a 41");

    for (const [pathname, length] of [["/large-complete", (1 << 20) + 333], ["/large-truncated", (2 << 20) + 333]]) {
      const bytes = Buffer.alloc(length, 120);
      const forwarded = await send(pathname, bytes);
      assert.equal(forwarded.status, 200);
      assert.equal(forwarded.data.length, bytes.length);
      assert(crypto.timingSafeEqual(forwarded.data, bytes), "large transfer bytes must remain unchanged");
      const record = await tool("traffic_get", { id: (await recordFor(pathname)).id });
      const captured = await tool("traffic_body", { id: record.responseSent.body.id });
      assert.equal(captured.info.observed, length);
      assert.equal(captured.returnedTruncated, true);
      assert.deepEqual(Buffer.from(captured.data, "base64"), bytes.subarray(0, 1 << 20));
      assert.equal(captured.info.state, length > 2 << 20 ? "truncated" : "complete");
      assert.equal((await req("GET", "/api/bodies/" + captured.info.id)).data.length, Math.min(length, 2 << 20));
      summary.bodies.push(info(captured));
    }

    const streaming = send("/stream");
    streaming.catch(() => {});
    await wait(() => releases.has("/stream"));
    await wait(async () => (await api()).items.some((i) => i.url.endsWith("/stream") && i.responseBytes > 0));
    const streamID = (await api()).items.find((i) => i.url.endsWith("/stream")).id;
    const pending = await tool("traffic_get", { id: streamID });
    assert.equal(pending.state, "response");
    assert((await tool("traffic_list", { state: "response" })).items.some((i) => i.id === streamID));
    const pendingBody = await tool("traffic_body", { id: pending.responseSent.body.id });
    assert.equal(pendingBody.info.state, "pending");
    assert.equal(Buffer.from(pendingBody.data, "base64").toString(), "data: first\n\n");
    releases.get("/stream")();
    assert.equal((await streaming).data.toString(), "data: first\n\ndata: last\n\n");
    const completed = await tool("traffic_get", { id: (await recordFor("/stream")).id });
    assert(completed.revision > pending.revision);
    assert.equal((await tool("traffic_body", { id: completed.responseSent.body.id })).info.state, "complete");

    assert.equal((await send("/reset-upstream")).status, 502);
    assert.equal((await recordFor("/reset-upstream")).state, "failed", "an upstream reset must not be reported as a client cancellation");

    const waiting = send("/waiting");
    waiting.catch(() => {});
    await wait(() => releases.has("/waiting"));
    await wait(async () => (await tool("traffic_list", { state: "request" })).items.some((i) => i.url.endsWith("/waiting")));
    releases.get("/waiting")();
    assert.equal((await waiting).data.toString(), "headers arrived");
    await recordFor("/waiting");

    const aborted = await new Promise((resolve, reject) => {
      const abort = http.get({ host: "127.0.0.1", port: proxyPort, path: `http://${authority}/stream-abort` }, (res) => {
        res.once("data", () => resolve(abort));
        res.on("error", () => {});
      });
      abort.on("error", () => {});
      abort.setTimeout(5000, () => { abort.destroy(); reject(new Error("abort fixture timed out")); });
    });
    aborted.destroy();
    const canceled = await recordFor("/stream-abort");
    releases.get("/stream-abort")();
    assert.equal(canceled.state, "canceled");
    const canceledRecord = await tool("traffic_get", { id: canceled.id });
    const canceledBody = await tool("traffic_body", { id: canceledRecord.responseSent.body.id });
    assert.equal(canceledBody.info.state, canceledRecord.responseSent.body.state);
    assert(Buffer.from(canceledBody.data, "base64").toString().startsWith("data: first\n\n"));
    summary.canceledBody = info(canceledBody);
    assert((await tool("traffic_list", { state: "canceled" })).items.some((i) => i.id === canceled.id));

    for (let i = 0; i < 14; i++) await send(`/eviction-${i}`);
    await rejected("traffic_get", { id: echo.id });
    await rejected("traffic_body", { id: echo.requestReceived.body.id });
    assert.equal((await req("GET", "/api/traffic/" + echo.id)).status, 404);
    assert.equal((await req("GET", "/api/bodies/" + echo.requestReceived.body.id)).status, 404);

    const clearing = send("/stream-clear");
    clearing.catch(() => {});
    await wait(() => releases.has("/stream-clear"));
    await wait(async () => (await api()).items.some((i) => i.url.endsWith("/stream-clear") && i.responseBytes > 0));
    const clearID = (await api()).items.find((i) => i.url.endsWith("/stream-clear")).id;
    await page.locator("#nav-traffic").click();
    await clearTrafficUI(page);
    await rejected("traffic_get", { id: clearID });
    releases.get("/stream-clear")();
    assert.equal((await clearing).data.toString(), "data: first\n\ndata: last\n\n");
    assert.equal((await tool("traffic_list", {})).items.length, 0);

    await send("/retained-after-clear", payload);
    const retained = await recordFor("/retained-after-clear");
    assert(retained.id > clearID);
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-traffic").click();
    await page.locator("#feature-traffic").click();
    await wait(async () => !(await current()).trafficEnabled);
    assert.deepEqual((await send("/unrecorded", payload)).data, payload);
    assert.deepEqual((await tool("traffic_list", {})).items.map((i) => i.id), [retained.id]);
    await tool("traffic_get", { id: retained.id });
    await page.locator("#feature-traffic").click();
    await wait(async () => (await current()).trafficEnabled);

    await stop();
    await launch();
    await rpc("initialize", {
      protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "aicat-product-review-restarted", version: "1" },
    });
    assert.equal(fs.readFileSync(path.join(home, "credentials/mcp-token"), "utf8").trim(), token);
    assert.equal((await tool("traffic_list", {})).items.length, 0);
    await rejected("traffic_get", { id: retained.id });
    assert(!fs.readFileSync(path.join(root, "app.log"), "utf8").includes(token));
    fs.writeFileSync(path.join(root, "query-proof.json"), JSON.stringify(summary, null, 2));
    return {
      passed: true,
      checks: [
        "HTTP/MCP 分页无重漏，返回的字符串边界可直接续页；主机端口、方法、状态、文本筛选一致",
        "非法参数明确拒绝，四个观测位置与 HTTP 原始字节及桌面二进制视图一致",
        "MCP 返回上限与采集截断分别标明；流式 pending/complete 随真实转发更新",
        "淘汰/清空使记录与正文失效而转发继续，停用采集保留只读查询，重启清记录但令牌保留",
      ],
    };
  } finally {
    for (const r of releases.values()) r();
    await ipv6.close();
    await upstream.close();
    fs.writeFileSync(path.join(root, "mcp-queries.ndjson"), transcript.map((e) => JSON.stringify(e)).join("\n") + "\n");
  }
}

module.exports = { opts: { upstream: false }, fn: agentTraffic };
