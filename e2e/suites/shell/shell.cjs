const assert = require("node:assert/strict");
const { runE2E } = require("../../lib/harness.cjs");
const { rawSend, openTunnel } = require("./_helpers.cjs");

module.exports = () => runE2E({
    scenario: "shell",
    config: "traffic:\n  recording: true\nextensions:\n  traffic:\n    enabled: true\n",
    upstream: (req, res) => {
      req.resume();
      req.on("end", () => {
        if (req.url.startsWith("/v1/messages")) {
          res.writeHead(200, { "Content-Type": "text/event-stream" });
          res.end('event: message_start\ndata: {"type":"message_start"}\n\nevent: content_block_delta\ndata: {"delta":{"text":"hi"}}\n\nevent: message_stop\ndata: {"type":"message_stop"}\n\n');
        } else if (req.url.startsWith("/denied")) {
          res.writeHead(401, { "Content-Type": "application/json" }); res.end('{"error":{"message":"bad key"}}');
        } else if (req.url.startsWith("/cached")) {
          res.writeHead(304); res.end();
        } else {
          res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify({ ok: true, n: 12, list: ["a", null] }));
        }
      });
    },
  }, async ({ page, proxyPort, fixturePort, shot, check, wait }) => {
    assert.equal(await page.locator("#nav-overview").getAttribute("aria-current"), "page");
    assert.match(await page.locator("#module-sidebar .home-address").innerText(), new RegExp(`127.0.0.1:${proxyPort}`));
    for (const id of ["nav-overview", "nav-messages", "nav-traffic", "nav-extensions"]) assert(await page.locator(`#${id} svg`).isVisible(), id);
    assert(await page.locator("#nav-settings svg.lucide").isVisible());
    check("navigation icons visible");

    const base = `http://127.0.0.1:${fixturePort}`;
    await rawSend(proxyPort, base + "/v1/messages", "POST", '{"model":"m"}', { "Content-Type": "application/json" });
    await rawSend(proxyPort, base + "/items?state=open&per_page=20");
    await rawSend(proxyPort, base + "/denied", "POST", "{}", { "Content-Type": "application/json" });
    await rawSend(proxyPort, base + "/cached");
    await rawSend(proxyPort, "http://127.0.0.1:1/unreachable");
    await openTunnel(proxyPort, `localhost:${fixturePort}`);
    await wait(async () => (await page.evaluate(() => window.trafficView.state().total)) >= 6);
    await page.locator(".ov-empty").getByText("还没有接入供应商").waitFor();
    await page.locator("#usage-period-today[aria-checked=true]").waitFor();
    await shot("overview-light"); check("overview");

    await page.locator("#nav-traffic").click();
    await page.locator(".traffic-row").first().waitFor();
    const rowText = (p) => page.locator(".traffic-row", { hasText: p }).first().locator("span").allInnerTexts();
    assert((await rowText("/v1/messages")).includes("SSE"));
    assert((await rowText("/items")).includes("JSON"));
    for (const [txt, cls] of [["/denied", ".sd.bad"], ["/cached", ".sd.mute"], ["localhost:", ".sd.ring"]]) {
      assert(await page.locator(".traffic-row", { hasText: txt }).locator(cls).count(), txt);
    }
    check("list status/type");

    await page.locator("#rows-viewport").focus();
    const before = await page.evaluate(() => window.trafficView.state().selected);
    await page.keyboard.press("ArrowDown");
    assert.notEqual(await page.evaluate(() => window.trafficView.state().selected), before);
    await page.keyboard.press("Escape");
    assert.equal(await page.evaluate(() => window.trafficView.state().selected), 0);
    await page.keyboard.press("Meta+k");
    assert.equal(await page.evaluate(() => document.activeElement.id), "search");
    check("keyboard");

    await page.locator(".traffic-row", { hasText: "/items" }).click({ button: "right" });
    await page.locator("#popup").getByText("复制 URL").waitFor();
    await page.keyboard.press("Escape");
    check("context menu");

  });
