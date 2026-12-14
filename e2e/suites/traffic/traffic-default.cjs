const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

async function trafficDefault({ page, root, home, proxyPort, send, api, current, wait, launch, stop }) {
  const configFile = path.join(home, "aicat.yaml");
  const checks = [];
  const state = async (enabled, recording) => {
    await wait(async () => {
      const v = await current();
      return v.trafficEnabled === enabled && v.recording === recording;
    });
    assert.equal(await page.locator("#nav-traffic").count(), enabled ? 1 : 0);
  };
  const unrecorded = async (url) => {
    await send(url);
    assert(!(await api()).some((r) => r.url.endsWith(url)));
  };
  const recorded = async (url) => {
    await send(url);
    await wait(async () => (await api()).some((r) => r.url.endsWith(url) && r.state === "completed"));
  };
  const toggleExtension = async () => {
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-traffic").click();
    await page.locator("#feature-traffic").click();
  };
  const action = async (zh, en, started) => {
    const english = await page.evaluate(() => document.documentElement.lang === "en");
    await wait(async () => (await page.locator("#recording-label").innerText()) === (english ? en : zh));
    assert.equal((await current()).captureStarted, started);
  };

  await state(true, false);
  assert.match(fs.readFileSync(configFile, "utf8"), /traffic:\s+enabled: true/);
  assert.match(fs.readFileSync(configFile, "utf8"), /recording: false/);
  await unrecorded("/fresh-paused");
  assert.equal((await api()).length, 0);
  await page.locator("#nav-traffic").click();
  await page.locator("#rows-viewport").waitFor();
  await action("开始采集", "Start capture", false);
  assert.match(await page.locator("#list-empty .btn.primary").innerText(), /开始采集|Start capture/);
  await page.screenshot({ path: path.join(root, "default-visible-paused.png") });
  checks.push("fresh Home: traffic enabled and visible; capture paused; proxy forwards without recording");

  await page.locator("#list-empty .btn.primary").click();
  await state(true, true);
  await action("暂停采集", "Pause capture", true);
  await page.locator("#recording").click();
  await state(true, false);
  await action("继续采集", "Resume capture", true);
  assert.match(await page.locator("#list-empty .btn.primary").innerText(), /继续采集|Resume capture/);
  await page.screenshot({ path: path.join(root, "paused-before-first-request.png") });
  await page.locator("#list-empty .btn.primary").click();
  await state(true, true);
  await recorded("/manually-recorded");
  await page.locator(".traffic-row", { hasText: "/manually-recorded" }).waitFor();
  await page.screenshot({ path: path.join(root, "manual-recording.png") });
  await toggleExtension();
  await state(false, true);
  await unrecorded("/disabled-while-recording");
  await toggleExtension();
  await state(true, true);
  await recorded("/resumed-after-toggle");
  await page.locator("#nav-traffic").click();
  await page.locator("#recording").click();
  await state(true, false);
  await page.locator("#clear").click();
  await action("继续采集", "Resume capture", true);
  await page.locator("#recording").click();
  await state(true, true);
  await stop();
  await launch();
  await state(true, false);
  await unrecorded("/restart-paused");
  checks.push("manual recording works; extension toggles preserve recording; restart returns to paused capture with traffic visible");

  await page.locator("#nav-traffic").click();
  await action("开始采集", "Start capture", false);
  await toggleExtension();
  await state(false, false);
  await toggleExtension();
  await state(true, false);
  await unrecorded("/still-paused");
  await page.locator("#nav-traffic").click();
  await action("开始采集", "Start capture", false);
  await toggleExtension();
  await state(false, false);
  await stop();
  await launch();
  await state(false, false);
  await unrecorded("/disabled-after-restart");
  checks.push("paused capture survives extension toggles; explicit extension disable persists across restart");

  const base = `gateway:\n  addr: 127.0.0.1:${proxyPort}\nui:\n  language: zh-Hans\n  theme: light\n`;
  for (const [name, section, enabled, rec] of [
    ["omitted", "", true, false],
    ["empty", "extensions: {}\n", true, false],
    ["null", "extensions: null\n", true, false],
    ["explicit-on", "extensions:\n  traffic:\n    enabled: true\n", true, false],
    ["explicit-off", "extensions:\n  traffic:\n    enabled: false\n", false, false],
    ["explicit-recording", "traffic:\n  recording: true\n", true, true],
  ]) {
    await stop();
    fs.writeFileSync(configFile, base + section, { mode: 0o600 });
    await launch();
    await state(enabled, rec);
    if (enabled) {
      await page.locator("#nav-traffic").click();
      await action(rec ? "暂停采集" : "开始采集", rec ? "Pause capture" : "Start capture", rec);
    }
    if (rec) await recorded("/config-" + name);
    else await unrecorded("/config-" + name);
    checks.push(`${name}: traffic=${enabled}, recording=${rec}`);
  }
  return { passed: true, checks };
}

module.exports = { opts: { upstream: true }, fn: trafficDefault };
