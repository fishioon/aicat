const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { runE2E, setLocale } = require("../../lib/harness.cjs");

async function checkFirstUse(page) {
  let reference;
  for (const route of ["overview", "messages", "schedules", "traffic", "mcp"]) {
    if (route === "mcp") {
      await page.locator("#nav-settings").click();
      await page.locator("#settings-mcp").click();
    } else if (route === "schedules") {
      await page.locator("#room-schedules-entry").click();
    } else {
      await page.locator("#nav-" + route).click();
    }
    const main = page.locator("#module-page > .split > .main:visible");
    const panel = main.locator(".page-empty");
    await panel.getByRole("heading").waitFor();
    const bounds = await main.boundingBox();
    const layout = {};
    for (const selector of [".brand-mark", "h2", "p", "button"]) {
      const part = panel.locator(selector === "button" && route === "overview" ? "button.primary" : selector);
      if ((route === "schedules" && selector === "button") || (route === "messages" && selector === "p")) {
        assert.equal(await part.count(), 0);
        continue;
      }
      const box = await part.boundingBox();
      assert(box && Math.abs(box.x + box.width / 2 - bounds.x - bounds.width / 2) < 1, route + " " + selector);
      layout[selector] = { y: Math.round(box.y), height: box.height };
    }
    reference ??= layout;
    for (const [selector, box] of Object.entries(layout)) {
      const expected = route === "messages" && selector === "button"
        ? { ...reference.button, y: reference.p.y }
        : reference[selector];
      assert.deepEqual(box, expected, route + " " + selector);
    }
  }
  await page.locator("#nav-overview").click();
}

module.exports = () => runE2E({ scenario: "overview" }, async ({ page, root, home, stop, launch, wait, shot, check }) => {
    await setLocale(page, "zh-Hans");
    await checkFirstUse(page);
    await shot("first-use");
    await page.getByRole("button", { name: "使用 ChatGPT 登录 Codex" }).click();
    await page.locator('[data-extension="codex"] #extension-install').waitFor();
    await page.locator("#history-back").click();
    await page.getByRole("button", { name: "使用 ChatGPT 登录 Codex" }).waitFor();
    check("ChatGPT first use opens Codex without starting an install or login");
    check("First use aligns the mark, title, description and available actions across five pages");
    let mode = "fail", held;
    const calls = [];
    await page.route("**/rpc", async (route) => {
      const body = route.request().postDataJSON();
      if (body.method !== "Desktop.Usage") return route.continue();
      const call = { period: body.args[0], mode, finished: false };
      calls.push(call);
      if (mode === "hold") {
        const response = await route.fetch();
        await new Promise((resolve) => { held = { release: resolve, call }; });
        await route.fulfill({ response });
      } else if (mode === "fail") {
        await route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ error: "Usage connection interrupted" }) });
      } else {
        await route.continue();
      }
      call.finished = true;
    });
    await page.reload();
    await page.locator("#usage-error").waitFor();
    assert.equal(await page.locator(".ov-empty").count(), 0);
    await page.locator("#usage-error summary").click();
    assert.match(await page.locator("#usage-error").innerText(), /Usage connection interrupted/);
    await page.locator("#usage-error summary").click();
    await shot("initial-error"); check("initial error with retry");

    mode = "hold"; await page.locator("#usage-retry").click();
    await wait(() => held); await page.locator("#usage-loading").waitFor();
    assert.equal(await page.locator(".ov-empty h2").count(), 0);
    await shot("initial-loading");
    mode = "pass"; held.release();
    await page.locator(".ov-empty h2").waitFor();
    assert.equal(await page.locator("#usage-error").count(), 0);
    await page.locator(".ov-empty").getByRole("button", {name: "接入供应商"}).click();
    await page.locator("#provider-name").waitFor();
    await page.locator("#home-overview").click();
    check("retry loading then real empty state with provider setup");

    await stop();
    const ledger = [0, 1, 15].map((days, i) => {
      const t = new Date(); t.setDate(t.getDate() - days);
      return JSON.stringify({ t: t.toISOString(), provider: "review-provider", agent: "codex", model: i === 0 ? "gpt-6.3-astra" : "review-model", api: "responses", status: 200, in: 100 * (i + 1), ms: 100 });
    }).join("\n") + "\n";
    fs.writeFileSync(path.join(home, "state/usage.jsonl"), ledger, { mode: 0o600 });
    await launch();
    await wait(async () => (await page.locator("#usage-requests").innerText()) === "1");
    assert.equal(await page.locator(".ov-empty").count(), 0);
    assert.equal(await page.locator("#usage-tokens").innerText(), "100");
    const summary = page.getByRole("region", { name: "用量摘要" });
    const headings = summary.getByRole("heading");
    assert.deepEqual(await headings.allTextContents(), ["Token", "请求", "预估费用", "缓存命中率", "平均响应时间"]);
    const summaryRows = () => headings.evaluateAll(items => new Set(items.map(item => item.getBoundingClientRect().top)).size);
    assert.equal(await summaryRows(), 1);
    const viewport = page.viewportSize();
    await page.setViewportSize({ ...viewport, width: 900 });
    assert.equal(await summaryRows(), 3);
    await page.setViewportSize(viewport);
    assert.equal(await page.locator("#usage-cost").innerText(), "<$0.01");
    check("Five usage metrics share one row and reflow in a narrow window");
    assert.equal(await page.locator("#service-access").isVisible(), false);
    assert(!/https?:\/\//.test(await page.locator("#overview").innerText()));
    mode = "hold"; held = undefined;
    await page.locator("#usage-period-7d").click();
    await wait(() => held); await page.locator("#usage-loading").waitFor();
    assert.equal(await page.locator("#usage-requests").count(), 0);
    assert.equal(await page.locator(".ov-empty h2").count(), 0);
    await shot("period-loading");
    mode = "pass"; await page.locator("#usage-period-30d").click();
    await wait(async () => (await page.locator("#usage-requests").innerText()) === "3");
    assert.match(await summary.innerText(), /2 次未计价/);
    assert.equal(await page.locator("#usage-cost").innerText(), "<$0.01");
    held.release(); await wait(() => held.call.finished); await page.waitForTimeout(200);
    assert.equal(await page.locator("#usage-requests").innerText(), "3");
    check("period switch hides stale data and ignores late responses");

    mode = "fail"; await page.locator("#usage-error").waitFor();
    assert.equal(await page.locator("#usage-requests").innerText(), "3");
    assert.match(await page.locator("#usage-error").innerText(), /上次成功读取/);
    await shot("refresh-error-retains-data");
    mode = "pass"; await page.locator("#usage-retry").click();
    await page.locator("#usage-error").waitFor({ state: "detached" });
    assert.equal(await page.locator("#usage-requests").innerText(), "3");
    check("refresh error retains data and retry clears it");

    await page.locator("#nav-settings").click();
    for (const txt of ["私云未接入", "选择后立即生效，重启后保留。"]) assert.equal(await page.getByText(txt, { exact: true }).count(), 0);
    await setLocale(page, null, "dark"); await shot("settings-dark");
    await setLocale(page, "en");
    await page.locator("#nav-overview").click();
    mode = "fail"; await page.locator("#usage-error").waitFor();
    assert.match(await page.locator("#usage-error").innerText(), /Unable to load usage/);
    await shot("refresh-error-en-dark");
    mode = "pass"; await page.locator("#usage-retry").click();
    await page.locator("#usage-error").waitFor({ state: "detached" });
    await stop(); await launch();
    await page.waitForFunction(() => document.documentElement.lang === "en" && document.documentElement.dataset.theme === "dark");
    fs.writeFileSync(path.join(root, "usage-rpc-calls.json"), JSON.stringify(calls, null, 2));
    check("settings persist across restart and error supports en/dark");
  });
