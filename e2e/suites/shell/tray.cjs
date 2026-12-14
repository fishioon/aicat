const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { runE2E, sleep, setLocale } = require("../../lib/harness.cjs");

module.exports = () => runE2E({
    scenario: "tray",
    upstream: true,
    fixture: { services: [{ id: "wifi", name: "Wi-Fi", proxies: { HTTPEnable: 0, HTTPSEnable: 0 } }], trusted: true, recordProxyWrites: true },
  }, async ({ page, root, preview, fixture, wait, api, send, current, stop, check }) => {
    const menu = async (action) => {
      const res = await preview("/tray", action ? { action } : undefined);
      assert.equal(res.status, 200, res.data);
      return JSON.parse(res.data);
    };
    const item = (snap, id) => {
      const find = (xs) => { for (const x of xs) { if (x.id === id) return x; const m = find(x.submenu ?? []); if (m) return m; } };
      return find(snap.items);
    };
    const save = (name, value) => fs.writeFileSync(path.join(root, name + ".json"), JSON.stringify(value, null, 2));
    const transition = async (name, before, taken) => {
      await wait(async () => { const s = await menu(); return s.taken === taken && !s.animating; });
      const res = await menu();
      assert.equal(res.generation, before.generation + 1);
      const events = res.trace.filter((e) => e.generation === res.generation);
      const target = taken ? res.frameCount - 1 : 0;
      assert.equal(res.frame, target); assert.equal(res.currentIcon, res.icon); assert.equal(events.at(-1).frame, target);
      if (res.reduceMotion) { assert.equal(events.length, 1); } else {
        assert.equal(events[0].frame, before.frame);
        for (let i = 1; i < events.length; i++) assert(taken ? events[i].frame - events[i - 1].frame >= 0 : events[i].frame - events[i - 1].frame <= 0, "motion must be one-way");
        assert(new Set(events.map((e) => e.frame)).size >= 8);
        assert(events.at(-1).atMs - events[0].atMs >= 550);
      }
      save(name, res);
      return res;
    };
    await setLocale(page, "zh-Hans");
    await wait(async () => (await menu()).items[0].label === "打开 aicat");
    const initial = await menu("refresh");
    assert.deepEqual(initial.items.filter((x) => x.id).map((x) => x.id), ["open", "capture", "proxy", "listener", "connect", "extensions", "settings", "help", "quit"]);
    assert.equal(item(initial, "capture").label, "采集流量");
    assert.equal(item(initial, "capture").type, "checkbox");
    assert.equal(item(initial, "capture").checked, false);
    assert.equal(initial.taken, false);
    assert.equal(initial.icon, fs.readFileSync("assets/tray.png").toString("base64"));
    assert.equal(item(initial, "proxy").label, "系统代理：未接管");
    assert.match(item(initial, "listener").label, /监听于 127\.0\.0\.1:/);
    fs.writeFileSync(path.join(root, "tray-inactive.png"), Buffer.from(initial.icon, "base64"));
    save("initial-menu", initial);
    assert.equal(initial.frameCount, 25); assert.equal(initial.durationMs, 600); assert.equal(initial.frame, 0);
    assert.equal(initial.animating, false); assert.equal(initial.trace.length, 1);
    assert.equal((await menu("refresh")).generation, initial.generation);

    await menu("capture"); await wait(async () => item(await menu(), "capture").checked);
    await send("/tray-capture-on"); await wait(async () => (await api()).some((r) => r.url.endsWith("/tray-capture-on")));
    assert.equal(item(await menu(), "capture").label, "采集流量");
    assert.equal((await menu()).taken, false);
    await menu("capture"); await wait(async () => !item(await menu(), "capture").checked);
    await send("/tray-capture-off");
    assert(!(await api()).some((r) => r.url.endsWith("/tray-capture-off")));
    check("native capture item controls capture independently of system proxy");

    await page.locator("#settings-proxy").click();
    await page.locator("#certificate-install").click();
    await wait(async () => (await current()).certificate.trusted);
    await page.locator("#system-proxy-toggle").click();
    assert.equal(await page.locator("#dialog[open]").count(), 0);
    await wait(async () => (await menu()).taken);
    const active = await transition("takeover", initial, true);
    assert.equal(item(active, "proxy").label, "系统代理：已接管");
    assert.notEqual(active.icon, initial.icon);
    assert.deepEqual(Buffer.from(active.icon, "base64").subarray(16, 24), Buffer.from(initial.icon, "base64").subarray(16, 24), "both tail states must share logo canvas");
    assert.equal(item(active, "capture").checked, false);
    fs.writeFileSync(path.join(root, "tray-active.png"), Buffer.from(active.icon, "base64"));
    save("active-menu", active);
    assert.equal(active.icon, fs.readFileSync("assets/tray-active.png").toString("base64"));
    assert.equal(active.frame, active.frameCount - 1);
    assert.equal((await menu("refresh")).generation, active.generation);
    await page.screenshot({ path: path.join(root, "proxy-active.png") });
    check("proxy takeover applies directly, changes icon and leaves capture off");

    const owned = fixture({});
    const changed = structuredClone(owned.services); changed[0].proxies.HTTPProxy = "127.0.0.2";
    const edited = fixture({ services: changed });
    assert.equal((await menu()).taken, true, "no continuous refresh before user action");
    await menu("refresh");
    const refreshed = await transition("lost-ownership", active, false);
    assert.equal(refreshed.icon, initial.icon);
    assert.equal(item(refreshed, "proxy").label, "系统代理：未接管");
    assert.equal(item(refreshed, "proxy-toggle").label, "处理代理设置…");
    assert.deepEqual(fixture({}), edited, "refresh must not reclaim settings");

    fixture({ services: owned.services });
    const started = await menu("refresh");
    assert.equal(started.taken, true);
    if (!started.reduceMotion) await wait(async () => (await menu()).frame > 0);
    fixture({ services: changed });
    const reversed = await menu("refresh");
    await sleep(700);
    const settled = await menu();
    assert.equal(settled.generation, reversed.generation); assert.equal(settled.animating, false); assert.equal(settled.currentIcon, initial.icon);
    const restart = settled.trace.findIndex((e) => e.generation === reversed.generation);
    assert(restart >= 0 && settled.trace.slice(restart).every((e) => e.generation === reversed.generation));
    save("reversal", settled);
    check("external changes reverse animation without stale frames or proxy writes");

    fixture({ services: owned.services }); await menu("refresh");
    const restored = await transition("regained-ownership", settled, true);
    await page.locator("#system-proxy-toggle").click();
    const released = await transition("release", restored, false);
    await setLocale(page, "en");
    await wait(async () => item(await menu(), "capture").label === "Record Traffic");
    const english = await menu();
    assert.equal(item(english, "proxy").label, "System Proxy: Not Overridden");
    assert.equal(item(english, "connect").label, "Connect Agent…");
    save("english-menu", english);
    assert.equal((await current()).recording, false);
    assert.equal(english.generation, released.generation);
    await stop();
    check("proxy restoration, English labels and ownership-only animation");
  });
