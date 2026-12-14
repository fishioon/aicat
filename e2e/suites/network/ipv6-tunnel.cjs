const assert = require("node:assert/strict");
const http = require("node:http");
const net = require("node:net");
const { dialogBtn } = require("./_helpers.cjs");

async function ipv6Tunnel({ page, proxyPort, current, api, wait, settled, setLocale, shot }) {
  const connections = new Set();
  const upstream = net.createServer((s) => {
    connections.add(s);
    s.on("close", () => connections.delete(s));
    s.on("error", () => {});
  });
  await new Promise((r) => upstream.listen(0, "::1", r));
  const port = upstream.address().port;
  try {
    await setLocale("zh-Hans");
    await page.locator("#nav-traffic").click();
    await page.locator("#recording").click();
    await new Promise((resolve, reject) => {
      const req = http.request({ host: "127.0.0.1", port: proxyPort, method: "CONNECT", path: `[::1]:${port}` });
      req.on("connect", (res, socket) => {
        try { assert.equal(res.statusCode, 200); socket.destroy(); resolve(); }
        catch (err) { socket.destroy(); reject(err); }
      });
      req.on("error", reject);
      req.end();
    });
    await wait(async () => (await api()).some((r) => r.tunnel && r.url.includes(`[::1]:${port}`)));
    const record = (await api()).find((r) => r.url.includes(`[::1]:${port}`));
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-traffic").click();
    await page.locator("#decryption-domain-input").fill("[::1]");
    await page.locator("#add-decryption-domain").click();
    await page.locator('[id="remove-decryption-::1"]').waitFor();
    assert.deepEqual((await current()).domains, ["::1"]);
    await page.locator("#nav-traffic").click();
    await page.locator(`.traffic-row[data-id="${record.id}"]`).click();
    await page.locator("#tunnel-detail").waitFor();
    assert.equal(await page.locator("#decryption-covered").count(), 1, "configured IPv6 domain must be recognized on its historical tunnel");
    assert.equal(await page.locator("#enable-decryption").count(), 0, "already configured IP must not offer a redundant action");
    assert((await page.locator("#decryption-covered").innerText()).includes("::1"));
    assert(!(await current()).certificate.trusted, "viewing an existing rule does not install trust");
    await shot("ipv6-covered");
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-traffic").click();
    await page.locator('[id="remove-decryption-::1"]').click();
    await settled();
    await page.locator("#nav-traffic").click();
    await page.locator("#enable-decryption").waitFor();
    await page.locator("#enable-decryption").click();
    await dialogBtn(page, "客户端已单独信任").click();
    await page.locator("#decryption-covered").waitFor();
    assert.deepEqual((await current()).domains, ["::1"]);
    await setLocale("en");
    await page.locator("#nav-traffic").click();
    const status = page.locator(`.traffic-row[data-id="${record.id}"] .status`);
    assert.equal(await status.innerText(), "Tunnel");
    assert(await status.evaluate((el) => el.scrollWidth <= el.clientWidth));
    await shot("ipv6-covered-en");
    return {
      passed: true,
      checks: [
        "真实 IPv6 CONNECT 与规范化规则对应，已配置时不重复提供启用入口",
        "移除后恢复入口，从详情重新启用仍保存规范化 IP，查看规则不触发系统信任",
      ],
    };
  } finally {
    for (const s of connections) s.destroy();
    await new Promise((r) => upstream.close(r));
  }
}

module.exports = { fn: ipv6Tunnel, opts: {} };
