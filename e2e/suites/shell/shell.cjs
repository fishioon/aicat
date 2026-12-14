const assert = require("node:assert/strict");
const { runE2E, setLocale } = require("../../lib/harness.cjs");
const { rawSend, openTunnel } = require("./_helpers.cjs");

module.exports = () => runE2E({
    scenario: "redesign",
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
    for (const id of ["nav-overview", "nav-traffic", "nav-extensions", "nav-settings"]) assert(await page.locator("#" + id).isVisible(), id);
    check("shell");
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

    await page.locator(".traffic-row", { hasText: "/v1/messages" }).click();
    await page.locator('[data-side="response"] [data-view="events"]').click();
    await page.locator(".events li").nth(2).waitFor();
    assert.equal(await page.locator(".events li").count(), 3);
    await page.locator('[data-side="request"] [data-view="body"]').click();
    await page.locator('[data-side="request"] pre.body').waitFor();
    await page.locator('[data-group="domains"] [data-host]').first().click();
    assert.equal(await page.locator('#domains [aria-current="true"]').count(), 1);
    assert(await page.locator('[data-group="domains"] .sd.bad').count());
    await shot("sidebar-flat-light");
    await page.locator("#all-domains").click();
    await page.locator(".traffic-row", { hasText: "/v1/messages" }).click();
    await shot("traffic-sse-light");
    await page.locator(".traffic-row", { hasText: "/items" }).click();
    await page.locator('[data-side="request"] [data-view="query"]').click();
    assert.match(await page.locator('[data-side="request"] .kv').innerText(), /per_page\s+20/);
    await page.locator('[data-side="response"] [data-view="body"]').click();
    await page.locator('[data-side="response"] pre.body .k').first().waitFor();
    await page.locator('[data-side="response"] [data-view="raw"]').click();
    await page.locator('[data-side="response"] .raw-line').first().waitFor();
    check("inspector views");

    await page.locator("#rows-viewport").focus();
    const before = await page.evaluate(() => window.trafficView.state().selected);
    await page.keyboard.press("ArrowDown");
    assert.notEqual(await page.evaluate(() => window.trafficView.state().selected), before);
    await page.keyboard.press("Escape");
    assert.equal(await page.evaluate(() => window.trafficView.state().selected), 0);
    await page.keyboard.press("Meta+k");
    assert.equal(await page.evaluate(() => document.activeElement.id), "search");
    check("keyboard");

    await page.locator(".traffic-row", { hasText: "localhost:" }).click();
    await page.locator("#tunnel-detail #enable-decryption").waitFor();
    check("tunnel");

    await page.locator(".traffic-row", { hasText: "/items" }).click({ button: "right" });
    await page.locator("#popup").getByText("复制 URL").waitFor();
    await page.keyboard.press("Escape");
    check("context menu");

    await page.locator(".traffic-row", { hasText: "/denied" }).click();
    for (const [theme, shotName] of [["dark", "traffic-dark"], ["light", null]]) {
      await setLocale(page, null, theme);
      await page.locator("#history-back").click();
      if (shotName) await shot(shotName);
    }
    assert.equal(await page.locator("#nav-more, #more-pop").count(), 0);
    await page.locator("#nav-traffic").click();
    assert.equal(await page.locator("#nav-traffic").getAttribute("aria-current"), "page");
    check("default traffic navigation without More");

    await page.locator("#nav-extensions").click();
    await page.locator("#extension-traffic").click();
    await page.locator("#feature-traffic").click();
    await wait(async () => !(await page.locator("#nav-traffic").count()));
    await page.locator('#feature-traffic[aria-checked="false"]').waitFor();
    await shot("extensions-off-light");
    await page.locator("#feature-traffic").click();
    await page.locator("#nav-traffic").waitFor();
    await page.locator("#extension-menu").click();
    await page.locator("#popup").getByText("代理设置").click();
    check("extensions");

    await page.locator("#settings-proxy").waitFor();
    await page.locator("#listener-address").waitFor();
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-traffic").click();
    await page.locator("#decryption-domain-input").fill("*.example.com");
    await page.locator("#add-decryption-domain").click();
    await page.locator(".hosts", { hasText: "*.example.com" }).waitFor();
    await page.locator("#decryption-domain-input").fill("api.*.com");
    await page.locator("#add-decryption-domain").click();
    await page.locator("#decryption-domain-error").waitFor();
    await shot("traffic-settings-light");
    await setLocale(page, null, "dark");
    await shot("settings-general-dark");
    check("settings");

    await page.locator("#history-back").click();
    await page.locator("#decryption-domain-input").waitFor();
    check("history");

    await page.locator("#nav-overview").click();
    await page.locator("#connect-agent").click();
    await page.locator("#client-codex").click();
    assert.match(await page.locator("#snippet").innerText(), /mcp_servers/);
    await shot("connect-dark");
    check("connect");
  });
