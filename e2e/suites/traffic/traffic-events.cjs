const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { listenServer } = require("./_helpers.cjs");

async function trafficEvents({ page, root, proxyPort, api, wait, setLocale, expectClipboard }) {
  let release, copied = "", streaming;
  const initial = ": hello\n\nevent: only-name\n\nevent: update\ndata: one\n\n";
  const ending = "data:  two\r\ndata:three\r\n\r\nevent: empty\rdata:\r\revent: unfinished\ndata: tail";
  const upstream = await listenServer(async (req, res) => {
    if (req.url === "/consumer") {
      res.writeHead(200, { "Content-Type": "text/html" });
      return res.end("<!doctype html><title>EventSource verification</title>");
    }
    res.writeHead(200, { "Content-Type": "text/event-stream", "Access-Control-Allow-Origin": "*" });
    if (req.url === "/copied") return res.end(copied);
    res.write(initial);
    await new Promise((r) => (release = r));
    res.end(ending);
  });
  const origin = `http://127.0.0.1:${upstream.port}`;
  try {
    await setLocale("zh-Hans");
    await page.locator("#nav-traffic").click();
    await page.locator("#recording").click();
    streaming = new Promise((resolve, reject) => {
      const req = http.get({ host: "127.0.0.1", port: proxyPort, path: origin + "/events" }, (res) => {
        let data = "";
        res.on("data", (c) => (data += c));
        res.on("end", () => resolve(data));
        res.on("error", reject);
      });
      req.on("error", reject);
    });
    await wait(() => release);
    await wait(async () => (await api()).some((r) => r.url === origin + "/events" && r.responseBytes > 0));
    const record = (await api()).find((r) => r.url === origin + "/events");
    await page.locator(`.traffic-row[data-id="${record.id}"]`).click();
    const panel = page.locator('[data-side="response"]');
    await panel.locator('[data-view="events"]').click();
    await panel.locator(".events li").first().waitFor();
    assert.deepEqual(await panel.locator(".events .ev").allTextContents(), ["update"], "event-only blocks do not dispatch messages");
    await page.screenshot({ path: path.join(root, "events-streaming.png") });
    release();
    assert.equal(await streaming, initial + ending);
    await wait(async () => (await api()).find((r) => r.id === record.id)?.state === "completed");
    await wait(async () => (await panel.locator(".events li").count()) === 3);
    assert.deepEqual(await panel.locator(".events .ev").allTextContents(), ["update", "message", "empty"]);
    assert.deepEqual(await panel.locator(".events .d").allTextContents(), ["one", " two\nthree", ""]);
    copied = await expectClipboard(panel.locator('[data-side-copy="response"]'), /^event: update/);
    assert.equal(copied, "event: update\ndata: one\n\nevent: message\ndata:  two\ndata: three\n\nevent: empty\ndata: \n\n");

    const consumer = await page.context().browser().newPage();
    await consumer.goto(origin + "/consumer");
    const received = await consumer.evaluate(
      (url) =>
        new Promise((resolve, reject) => {
          const source = new EventSource(url);
          const result = [];
          const t = setTimeout(() => {
            source.close();
            reject(new Error("copied events did not dispatch"));
          }, 5000);
          for (const type of ["update", "message", "empty"])
            source.addEventListener(type, (e) => {
              result.push({ type: e.type, data: e.data });
              if (result.length === 3) {
                clearTimeout(t);
                source.close();
                resolve(result);
              }
            });
        }),
      origin + "/copied",
    );
    await consumer.close();
    assert.deepEqual(received, [
      { type: "update", data: "one" },
      { type: "message", data: " two\nthree" },
      { type: "empty", data: "" },
    ]);
    await panel.locator('[data-view="raw"]').click();
    await panel.locator("pre.raw").waitFor();
    assert((await panel.locator("pre.raw").getAttribute("data-text")).endsWith(initial + ending));
    await page.screenshot({ path: path.join(root, "events-raw.png") });
    fs.writeFileSync(path.join(root, "copied-events.txt"), copied);
    return {
      passed: true,
      checks: [
        "真实流式转发完整；事件名块与未终止事件不显示为已完成事件",
        "CR/LF/CRLF、空 data、额外空白与多行 data 正确",
        "复制结果经浏览器 EventSource 重新读取且内容一致；Raw 保留完整字节文本",
      ],
    };
  } finally {
    if (release) release();
    if (streaming) await streaming.catch(() => {});
    await upstream.close();
  }
}

module.exports = { opts: { upstream: false }, fn: trafficEvents };
