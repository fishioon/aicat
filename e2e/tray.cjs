const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

async function verify({
  page,
  root,
  preview,
  fixture,
  wait,
  api,
  send,
  current,
  stop,
}) {
  const checks = [];
  const menu = async (action) => {
    const response = await preview("/tray", action ? { action } : undefined);
    assert.equal(response.status, 200, response.data);
    return JSON.parse(response.data);
  };
  const item = (snapshot, id) => {
    const find = (entries) => {
      for (const entry of entries) {
        if (entry.id === id) return entry;
        const match = find(entry.submenu ?? []);
        if (match) return match;
      }
    };
    return find(snapshot.items);
  };
  const save = (name, value) =>
    fs.writeFileSync(
      path.join(root, name + ".json"),
      JSON.stringify(value, null, 2),
    );
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  const transition = async (name, before, taken) => {
    await wait(async () => {
      const state = await menu();
      return state.taken === taken && !state.animating;
    });
    const result = await menu();
    assert.equal(result.generation, before.generation + 1);
    const events = result.trace.filter(
      (entry) => entry.generation === result.generation,
    );
    const target = taken ? result.frameCount - 1 : 0;
    assert.equal(result.frame, target);
    assert.equal(result.currentIcon, result.icon);
    assert.equal(events.at(-1).frame, target);
    if (result.reduceMotion) {
      assert.equal(events.length, 1);
    } else {
      assert.equal(events[0].frame, before.frame);
      for (let i = 1; i < events.length; i++) {
        const delta = events[i].frame - events[i - 1].frame;
        assert(taken ? delta >= 0 : delta <= 0, "motion must be one-way");
      }
      assert(new Set(events.map((entry) => entry.frame)).size >= 8);
      assert(events.at(-1).atMs - events[0].atMs >= 550);
    }
    save(name, result);
    return result;
  };
  await page.locator("#nav-settings").click();
  await page.locator("#settings-general").click();
  await page.locator("#preference-language-zh-Hans").click();
  await wait(async () => (await menu()).items[0].label === "打开 aicat");
  let initial = await menu("refresh");
  assert.deepEqual(
    initial.items.filter((x) => x.id).map((x) => x.id),
    [
      "open",
      "capture",
      "proxy",
      "listener",
      "connect",
      "extensions",
      "settings",
      "help",
      "quit",
    ],
  );
  assert.equal(item(initial, "capture").label, "采集流量");
  assert.equal(item(initial, "capture").type, "checkbox");
  assert.equal(item(initial, "capture").checked, false);
  assert.equal(initial.taken, false);
  assert.equal(
    initial.icon,
    fs.readFileSync("assets/tray.png").toString("base64"),
  );
  assert.equal(item(initial, "proxy").label, "系统代理：未接管");
  assert.match(item(initial, "listener").label, /监听于 127\.0\.0\.1:/);
  fs.writeFileSync(
    path.join(root, "tray-inactive.png"),
    Buffer.from(initial.icon, "base64"),
  );
  save("initial-menu", initial);
  assert.equal(initial.frameCount, 25);
  assert.equal(initial.durationMs, 600);
  assert.equal(initial.frame, 0);
  assert.equal(initial.animating, false);
  assert.equal(initial.trace.length, 1);
  assert.equal((await menu("refresh")).generation, initial.generation);

  await menu("capture");
  await wait(async () => item(await menu(), "capture").checked);
  await send("/tray-capture-on");
  await wait(async () =>
    (await api()).some((row) => row.url.endsWith("/tray-capture-on")),
  );
  assert.equal(item(await menu(), "capture").label, "采集流量");
  assert.equal((await menu()).taken, false);
  await menu("capture");
  await wait(async () => !item(await menu(), "capture").checked);
  await send("/tray-capture-off");
  assert(!(await api()).some((row) => row.url.endsWith("/tray-capture-off")));
  checks.push(
    "native capture item keeps its label; checkmark controls real capture independently of system proxy",
  );

  await page.locator("#settings-proxy").click();
  await page.locator("#certificate-install").click();
  await wait(async () => (await current()).certificate.trusted);
  await page.locator("#system-proxy-toggle").click();
  assert.equal(await page.locator("#dialog[open]").count(), 0);
  await wait(async () => (await menu()).taken);
  const active = await transition("takeover", initial, true);
  assert.equal(item(active, "proxy").label, "系统代理：已接管");
  assert.notEqual(active.icon, initial.icon);
  assert.deepEqual(
    Buffer.from(active.icon, "base64").subarray(16, 24),
    Buffer.from(initial.icon, "base64").subarray(16, 24),
    "both tail states must share the original logo canvas",
  );
  assert.equal(item(active, "capture").checked, false);
  fs.writeFileSync(
    path.join(root, "tray-active.png"),
    Buffer.from(active.icon, "base64"),
  );
  save("active-menu", active);
  assert.equal(
    active.icon,
    fs.readFileSync("assets/tray-active.png").toString("base64"),
  );
  assert.equal(active.frame, active.frameCount - 1);
  assert.equal((await menu("refresh")).generation, active.generation);
  await page.screenshot({ path: path.join(root, "proxy-active.png") });
  checks.push(
    "proxy takeover applies directly, changes icon and leaves capture off",
  );

  const owned = fixture({});
  const changed = structuredClone(owned.services);
  changed[0].proxies.HTTPProxy = "127.0.0.2";
  const edited = fixture({ services: changed });
  assert.equal(
    (await menu()).taken,
    true,
    "no continuous refresh before user action",
  );
  await menu("refresh");
  const refreshed = await transition("lost-ownership", active, false);
  assert.equal(refreshed.icon, initial.icon);
  assert.equal(item(refreshed, "proxy").label, "系统代理：未接管");
  assert.equal(item(refreshed, "proxy-toggle").label, "处理代理设置…");
  assert.deepEqual(fixture({}), edited, "refresh must not reclaim settings");

  fixture({ services: owned.services });
  const started = await menu("refresh");
  assert.equal(started.taken, true);
  if (!started.reduceMotion) {
    await wait(async () => (await menu()).frame > 0);
  }
  fixture({ services: changed });
  const reversed = await menu("refresh");
  await sleep(700);
  const settled = await menu();
  assert.equal(settled.generation, reversed.generation);
  assert.equal(settled.animating, false);
  assert.equal(settled.currentIcon, initial.icon);
  const restart = settled.trace.findIndex(
    (entry) => entry.generation === reversed.generation,
  );
  assert(restart >= 0);
  assert(settled.trace.slice(restart).every(
    (entry) => entry.generation === reversed.generation,
  ));
  save("reversal", settled);
  checks.push("external changes reverse the animation without stale frames or proxy writes");

  fixture({ services: owned.services });
  await menu("refresh");
  const restored = await transition("regained-ownership", settled, true);
  await page.locator("#system-proxy-toggle").click();
  const released = await transition("release", restored, false);
  await page.locator("#settings-general").click();
  await page.locator("#preference-language-en").click();
  await wait(
    async () => item(await menu(), "capture").label === "Record Traffic",
  );
  const english = await menu();
  assert.equal(item(english, "proxy").label, "System Proxy: Not Overridden");
  assert.equal(item(english, "connect").label, "Connect Agent…");
  save("english-menu", english);
  checks.push(
    "proxy restoration and English labels update existing native menu items",
  );
  assert.equal((await current()).recording, false);
  assert.equal(english.generation, released.generation);
  await stop();
  checks.push("only changes in proxy ownership animate the status icon");
  return {
    passed: true,
    checks,
    coverage:
      "actual native menu model and native SetIcon updates on proxy changes in a hidden app; browser inputs; no native popup/status-bar pixel rendering",
  };
}

require("./traffic-default.cjs")
  .run({
    verify,
    scenario: "tray",
    fixture: {
      services: [
        {
          id: "wifi",
          name: "Wi-Fi",
          proxies: { HTTPEnable: 0, HTTPSEnable: 0 },
        },
      ],
      trusted: true,
      recordProxyWrites: true,
    },
  })
  .catch((error) => {
    console.error(error);
    process.exitCode = 1;
  });
