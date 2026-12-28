const assert = require("node:assert/strict");
const { execFile, execFileSync } = require("node:child_process");
const { pbpaste } = require("../../lib/harness.cjs");

async function inspectorCopy({ page, wait, send, api, setLocale, shot, expectClipboard }) {
  const checks = [];
  await setLocale("zh-Hans");
  await page.locator("#nav-traffic").click();
  await page.locator("#recording").click();
  await send("/copy-first?text=one");
  await send("/copy-second?text=two");
  await wait(async () => (await api()).filter((r) => r.state === "completed").length >= 2);
  const row = (name) => page.locator(".traffic-row", { hasText: name });
  const panel = page.locator('[data-side="response"]');
  const copy = panel.locator('[data-side-copy="response"]');

  let mode = "hold", pending;
  await page.route("**/rpc", async (route) => {
    const req = route.request().postDataJSON();
    if (req.method !== "Desktop.Body") return route.continue();
    if (mode === "hold") {
      const response = await route.fetch();
      await new Promise((r) => (pending = r));
      await route.fulfill({ response });
    } else if (mode === "fail") {
      await route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ error: "Body connection interrupted" }) });
    } else await route.continue();
  });

  await row("/copy-first").click();
  await panel.locator('[data-view="body"]').click();
  await wait(() => pending);
  if (await copy.isEnabled()) {
    execFileSync("/usr/bin/pbcopy", { input: "copy-race-sentinel" });
    await copy.click();
    mode = "pass";
    await row("/copy-second").click();
    await panel.locator("pre.body").waitFor();
    pending();
    await wait(() => pbpaste() !== "copy-race-sentinel");
    assert.equal(pbpaste(), JSON.stringify({ path: "/copy-first?text=one", ok: true }), "a queued copy must never use another record's content");
    assert.fail("copy must be unavailable while the visible body is loading");
  }
  assert(await copy.isDisabled(), "copy must be unavailable until the displayed body is ready");
  await shot("body-loading");
  mode = "pass";
  await row("/copy-second").click();
  await panel.locator("pre.body").waitFor();
  const second = JSON.stringify({ path: "/copy-second?text=two", ok: true });
  await expectClipboard(copy, second);
  pending();
  await page.waitForTimeout(200);
  assert.equal(JSON.parse(await panel.locator("pre.body").innerText()).path, "/copy-second?text=two");
  assert.equal(pbpaste(), second);
  checks.push("读取期间复制禁用，切换记录后迟到的正文不会替换当前视图或剪贴板");

  await row("/copy-first").click();
  await panel.locator("pre.body").waitFor();
  await panel.locator('[data-view="raw"]').click();
  await panel.locator(".raw").waitFor();
  const raw = await panel.locator(".raw").getAttribute("data-text");
  await expectClipboard(copy, raw);
  assert(raw.startsWith("HTTP/1.1 200"));
  assert(raw.includes('"path":"/copy-first?text=one"'));
  await panel.locator('[data-view="headers"]').click();
  assert.equal(await panel.locator(".copied").count(), 0, "copy feedback belongs only to the copied view");
  const headers = raw.slice(raw.indexOf("\n") + 1, raw.indexOf("\n\n"));
  assert.match(headers, /Content-Type: application\/json/);
  assert(!headers.includes('"path"'));
  await expectClipboard(copy, headers);
  checks.push("Raw 复制包含当前响应而无行号，Header 只复制 headers，成功反馈不串到其他视图");

  mode = "fail";
  await row("/copy-second").click();
  await panel.locator('[data-view="body"]').click();
  await panel.locator(".body-notice", { hasText: "Body connection interrupted" }).waitFor();
  const previous = pbpaste();
  assert(await copy.isDisabled(), "failed body read cannot overwrite clipboard with empty content");
  await shot("body-read-error");
  mode = "pass";
  await panel.getByRole("button", { name: "重试", exact: true }).click();
  await panel.locator("pre.body").waitFor();
  assert.equal(await panel.locator(".body-notice").count(), 0);
  assert.equal(pbpaste(), previous, "retry does not copy without a user click");
  await expectClipboard(copy, second);
  await shot("body-read-recovered");
  checks.push("正文读取失败明确报错且禁止空复制，重试真实服务成功后恢复正文与复制");

  await setLocale("en", "dark");
  await page.locator("#nav-traffic").click();
  mode = "fail";
  await row("/copy-first").click();
  await panel.locator(".body-notice", { hasText: "Body connection interrupted" }).waitFor();
  await panel.getByRole("button", { name: "Retry", exact: true }).waitFor();
  await shot("body-error-en-dark");
  mode = "pass";
  await panel.getByRole("button", { name: "Retry", exact: true }).click();
  await panel.locator("pre.body").waitFor();
  const requestPanel = page.locator('[data-side="request"]');
  await requestPanel.locator('[data-view="query"]').click();
  await expectClipboard(requestPanel.locator('[data-side-copy="request"]'), "text=one");
  checks.push("英文深色下错误与重试可用，请求 Query 复制保持正确");
  return { passed: true, checks };
}

module.exports = { opts: { upstream: true }, fn: inspectorCopy };
