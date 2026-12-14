const assert = require("node:assert/strict");
const net = require("node:net");

async function tunnel({ page, proxyPort, fixturePort, send, api, wait, setLocale, shot }) {
  const checks = [];
  await page.locator("#nav-traffic").click();
  await new Promise((resolve, reject) => {
    const socket = net.connect(proxyPort, "127.0.0.1", () =>
      socket.write(`CONNECT localhost:${fixturePort} HTTP/1.1\r\nHost: localhost:${fixturePort}\r\nProxy-Connection: keep-alive\r\n\r\n`),
    );
    socket.setTimeout(5000, () => socket.destroy(new Error("CONNECT timeout")));
    socket.once("data", (d) => { assert.match(d.toString(), /200/); socket.end(); resolve(); });
    socket.once("error", reject);
  });
  const record = await wait(async () => (await api()).find((r) => r.tunnel));
  const row = `.traffic-row[data-id="${record.id}"]`;
  await page.locator(row).click();
  const request = page.locator('[data-side="request"]');
  const response = page.locator('[data-side="response"]');
  await response.locator("#enable-decryption").waitFor();
  assert.match(await request.locator(".kv").innerText(), /Host\s+localhost:/);
  assert.match(await request.locator(".kv").innerText(), /Proxy-Connection\s+keep-alive/i);
  assert.equal(await response.locator(".ptabs").count(), 0);
  assert.equal(await request.locator("#enable-decryption").count(), 0);
  const left = await request.boundingBox(), right = await response.boundingBox();
  assert(left.x + left.width <= right.x && Math.abs(left.y - right.y) <= 1);
  await shot("tunnel-light");
  await request.locator('[data-view="raw"]').click();
  assert.match(await request.locator(".raw").innerText(), /CONNECT localhost:/);
  await page.locator("#enable-decryption").click();
  await page.locator("#dialog").getByText("取消", { exact: true }).click();
  await page.locator("#enable-decryption").waitFor();
  checks.push("CONNECT keeps request headers/Raw and side-by-side response prompt; cancel preserves entry");

  await setLocale(undefined, "dark");
  await page.locator("#nav-traffic").click();
  await shot("tunnel-dark");
  await setLocale("en");
  await page.locator("#nav-traffic").click();
  await page.locator("#enable-decryption").waitFor();
  assert.match(await response.innerText(), /HTTPS Response\s+This connection is encrypted; response content is unavailable\./);
  assert.equal(await page.locator("#enable-decryption").innerText(), "Enable only this domain");
  await shot("tunnel-en-dark");
  await page.locator("#enable-decryption").click();
  await page.locator("#dialog").getByText("Client trusts the CA separately", { exact: true }).click();
  await response.locator("#decryption-covered").waitFor();
  assert.equal(await page.locator("#enable-decryption").count(), 0);
  assert((await api()).find((r) => r.id === record.id).tunnel);
  checks.push("Concise English copy; enabling domain keeps old tunnel encrypted and replaces button with new-connection notice");

  await send("/tunnel-http-regression");
  await page.locator(".traffic-row", { hasText: "/tunnel-http-regression" }).click();
  await response.locator('[data-view="headers"]').waitFor();
  assert.equal(await page.locator("#tunnel-detail").count(), 0);
  await page.locator(row).click();
  await response.locator("#decryption-covered").waitFor();
  await request.locator('[data-view="raw"][aria-selected="true"]').waitFor();
  checks.push("HTTP response inspector restored; request Raw preference survives tunnel/HTTP switches");
  return { passed: true, checks };
}

module.exports = {
  fn: tunnel,
  opts: { upstream: true, config: "traffic:\n  recording: true\nextensions:\n  traffic:\n    enabled: true\n" },
};
