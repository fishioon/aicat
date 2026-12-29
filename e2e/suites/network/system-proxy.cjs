const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { originalProxyServices } = require("./_helpers.cjs");

async function systemProxy({ page, home, fixture, current, wait, stop, launch, send, shot }) {
  const checks = [];
  const record = path.join(home, "state/system-proxy.json");
  const settings = async () => { await page.locator("#nav-settings").click(); await page.locator("#settings-proxy").click(); };
  const state = async (enabled) => {
    await wait(async () => {
      const s = await current();
      return s.proxy.enabled === enabled && !s.proxy.recovery && !s.proxy.problem;
    });
    assert.equal((await current()).certificate.trusted, false);
    assert.equal(await page.locator("#dialog[open]").count(), 0);
    assert.equal(await page.locator("#system-proxy-restore").count(), 0);
  };

  await settings();
  await state(false);
  await page.locator("#system-proxy-toggle").click();
  await state(true);
  assert.equal(fixture({}).services[0].proxies.HTTPEnable, 1);
  assert.deepEqual(fixture({}).services[0].proxies.ExceptionsList, ["localhost"]);
  await shot("proxy-on");
  await page.locator("#nav-overview").click();
  assert.equal(await page.locator("#overview-todos").count(), 0);
  await shot("overview-no-false-warning-light");
  await settings();
  await page.locator("#system-proxy-toggle").click();
  await state(false);
  assert.deepEqual(fixture({}).services, originalProxyServices);
  assert(!fs.existsSync(record));
  checks.push("single toggle works without certificate trust or confirmation; normal takeover has no recovery warning or duplicate restore entry");

  await page.locator("#system-proxy-toggle").click();
  await state(true);
  await stop();
  assert.deepEqual(fixture({}).services, originalProxyServices);
  assert(!fs.existsSync(record));
  await launch();
  await state(true);
  checks.push("normal exit restores original settings; restart reapplies saved intent automatically");

  const abandoned = JSON.parse(fs.readFileSync(record, "utf8"));
  process.kill(abandoned.ownerPid, "SIGKILL");
  await wait(() => {
    try { process.kill(abandoned.ownerPid, 0); return false; }
    catch (err) { if (err.code === "ESRCH") return true; throw err; }
  });
  await launch();
  await state(true);
  const recovered = JSON.parse(fs.readFileSync(record, "utf8"));
  assert.notEqual(recovered.ownerPid, abandoned.ownerPid);
  assert.deepEqual(recovered.changes[0].before, originalProxyServices[0].proxies);
  checks.push("SIGKILL leaves recovery record; next startup restores original snapshot before re-enabling with a new owner");

  await settings();
  await page.locator("#settings-general").click();
  await page.locator("#preference-theme-dark").click();
  await page.locator("#nav-overview").click();
  assert.equal(await page.locator("#overview-todos").count(), 0);
  await shot("overview-no-false-warning-dark");
  await settings();
  fixture({ failApply: true });
  await page.locator("#system-proxy-toggle").click();
  await wait(async () => (await current()).proxy.recovery && !!(await current()).proxy.problem);
  await page.locator("#system-proxy-restore").waitFor();
  await send("/restore-failed-listener-still-live");
  const diagnostic = page.locator("details").filter({ hasText: "test apply failed" });
  await diagnostic.locator("summary").waitFor();
  assert.equal(await diagnostic.locator("p").isVisible(), false);
  assert.doesNotMatch(await page.locator("#notice").innerText(), /test apply failed|networksetup/);
  await shot("restore-failed");
  await diagnostic.locator("summary").click();
  await diagnostic.locator("p").waitFor();
  fixture({ failApply: false });
  await page.locator("#system-proxy-restore").click();
  await state(false);
  assert.deepEqual(fixture({}).services, originalProxyServices);
  checks.push("real restore failure exposes retry and keeps listener usable; retry restores OS state and clears recovery");

  await page.locator("#system-proxy-toggle").click();
  await state(true);
  const owned = fixture({}).services;
  const external = structuredClone(owned);
  external[0].proxies.HTTPProxy = "external-edit.invalid";
  fixture({ services: external });
  await page.evaluate(() => window.desktop.refresh());
  await wait(async () => (await current()).proxy.recovery);
  await page.locator("#system-proxy-restore").click();
  await wait(async () => (await current()).proxy.problem.includes("保留现状与恢复记录"));
  await page.locator(".busy").waitFor({ state: "hidden" });
  assert.deepEqual(fixture({}).services, external);
  assert(fs.existsSync(record));
  fixture({ services: owned });
  await page.locator("#system-proxy-restore").click();
  await state(false);
  assert.deepEqual(fixture({}).services, originalProxyServices);
  checks.push("external proxy edits are preserved; restoring an owned state succeeds without losing the backup");
  return { passed: true, checks };
}

module.exports = {
  fn: systemProxy,
  opts: { upstream: true, fixture: { services: originalProxyServices, trusted: false, recordProxyWrites: true } },
};
