const assert = require("node:assert/strict");
const path = require("node:path");

async function trafficBrowse(ctx) {
  const { page, root, wait, current, send, setLocale } = ctx;
  await setLocale("zh-Hans", "light");
  await page.locator("#nav-traffic").click();
  if (!(await current()).recording) await page.locator("#recording").click();

  const title = (key) => page.locator(`[data-group="${key}"] > .group-title`);
  const pos = (loc) => loc.evaluate((el) => { const r = el.getBoundingClientRect(); return [r.x, r.y]; });
  const appHeading = title("apps");
  const appPos = await pos(appHeading);
  await title("domains").click();
  assert.deepEqual(await pos(appHeading), appPos, "empty group click keeps later rows in place");
  for (const key of ["pins", "domains", "apps"]) {
    const h = title(key);
    assert.equal(await h.locator(".count").innerText(), "0");
    assert.equal(await h.getAttribute("aria-expanded"), null);
    assert.equal(await h.locator(".icon").isVisible(), false);
  }
  const domainHeading = title("domains");
  const labelPos = await pos(domainHeading.locator(".label"));
  const countPos = await pos(domainHeading.locator(".count"));
  await page.screenshot({ path: path.join(root, "traffic-empty-groups.png") });
  await send("/first-domain");
  await wait(async () => (await domainHeading.locator(".count").innerText()) === "1");
  assert.equal(await domainHeading.getAttribute("aria-expanded"), "true");
  assert.equal(await domainHeading.locator(".icon").isVisible(), true);
  assert.deepEqual(await pos(domainHeading.locator(".label")), labelPos);
  assert.deepEqual(await pos(domainHeading.locator(".count")), countPos);
  await page.screenshot({ path: path.join(root, "traffic-populated-groups.png") });
  await domainHeading.click();
  assert.equal(await domainHeading.getAttribute("aria-expanded"), "false");
  await page.locator("#clear").click();
  await wait(async () => (await domainHeading.locator(".count").innerText()) === "0");
  assert.equal(await domainHeading.getAttribute("aria-expanded"), null);
  await send("/returning-domain");
  await wait(async () => (await domainHeading.locator(".count").innerText()) === "1");
  assert.equal(await domainHeading.getAttribute("aria-expanded"), "false");
  await domainHeading.click();
  await page.locator("#clear").click();
  await wait(async () => (await domainHeading.locator(".count").innerText()) === "0");

  await page.locator("#nav-overview").click();
  await page.locator("#overview").waitFor();
  // Let the resize observer finish reacting to the hidden viewport.
  const renders = await page.evaluate(async () => {
    await new Promise(requestAnimationFrame);
    await new Promise(requestAnimationFrame);
    return window.trafficView.metrics.rowsRendered;
  });
  await send("/while-away");
  await page.waitForFunction(() => window.trafficView.state().total === 1);
  assert.equal(await page.evaluate(() => window.trafficView.metrics.rowsRendered), renders);
  await page.locator("#nav-traffic").click();
  await page.locator(".traffic-row", { hasText: "/while-away" }).waitFor();
  assert.equal(await domainHeading.locator(".count").innerText(), "1");

  return {
    passed: true,
    checks: ["空分组保持位置并隐藏箭头，收到请求后对齐不变，清空再收到请求时恢复收起状态", "在主页收到请求时不重绘流量表，切回后列表和域名同步更新"],
  };
}

module.exports = { opts: { upstream: true }, fn: trafficBrowse };
