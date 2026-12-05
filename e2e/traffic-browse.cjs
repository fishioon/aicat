const fs = require("node:fs");
const path = require("node:path");
const http = require("node:http");
const assert = require("node:assert/strict");

async function verifyEmptyGroups({ page, root, send, wait }) {
  const title = (key) => page.locator(`[data-group="${key}"] > .group-title`);
  const position = (locator) =>
    locator.evaluate((el) => {
      const rect = el.getBoundingClientRect();
      return [rect.x, rect.y];
    });
  const appHeading = title("apps");
  const appPosition = await position(appHeading);
  await title("domains").click();
  assert.deepEqual(
    await position(appHeading),
    appPosition,
    "empty group click keeps later rows in place",
  );

  for (const key of ["pins", "domains", "apps"]) {
    const heading = title(key);
    assert.equal(await heading.locator(".count").innerText(), "0");
    assert.equal(await heading.getAttribute("aria-expanded"), null);
    assert.equal(await heading.locator(".icon").isVisible(), false);
  }
  const domainHeading = title("domains");
  const labelPosition = await position(domainHeading.locator(".label"));
  const countPosition = await position(domainHeading.locator(".count"));
  await page.screenshot({ path: path.join(root, "traffic-empty-groups.png") });
  await send("/first-domain");
  await wait(
    async () => (await domainHeading.locator(".count").innerText()) === "1",
  );
  assert.equal(await domainHeading.getAttribute("aria-expanded"), "true");
  assert.equal(await domainHeading.locator(".icon").isVisible(), true);
  assert.deepEqual(
    await position(domainHeading.locator(".label")),
    labelPosition,
  );
  assert.deepEqual(
    await position(domainHeading.locator(".count")),
    countPosition,
  );
  await page.screenshot({
    path: path.join(root, "traffic-populated-groups.png"),
  });

  await domainHeading.click();
  assert.equal(await domainHeading.getAttribute("aria-expanded"), "false");
  await page.locator("#clear").click();
  await wait(
    async () => (await domainHeading.locator(".count").innerText()) === "0",
  );
  assert.equal(await domainHeading.getAttribute("aria-expanded"), null);
  await send("/returning-domain");
  await wait(
    async () => (await domainHeading.locator(".count").innerText()) === "1",
  );
  assert.equal(await domainHeading.getAttribute("aria-expanded"), "false");
  await domainHeading.click();
  await page.locator("#clear").click();
  await wait(
    async () => (await domainHeading.locator(".count").innerText()) === "0",
  );
}

async function verify(context) {
  const { page, root, wait, current, home, stop, launch } = context;
  await page.locator("#nav-settings").click();
  await page.locator("#preference-language-zh-Hans").click();
  await page.waitForFunction(() => document.documentElement.lang === "zh-Hans");
  await page.locator("#preference-theme-light").click();
  await page.waitForFunction(
    () => document.documentElement.dataset.theme === "light",
  );
  await page.locator("#nav-traffic").click();
  if (!(await current()).recording) await page.locator("#recording").click();
  await verifyEmptyGroups(context);
  const selection = await require("./list-selection.cjs")(context);
  const tree = await require("./app-tree.cjs")({
    ...context,
    navigate: async () => page.locator("#nav-traffic").click(),
    settled: () =>
      page.waitForFunction(() => !document.body.classList.contains("busy")),
    request: (port, url) =>
      new Promise((resolve, reject) => {
        const request = http.get(
          { host: "127.0.0.1", port, path: url },
          (response) => {
            response.resume();
            response.on("end", () => resolve({ status: response.statusCode }));
          },
        );
        request.on("error", reject);
      }),
  });
  const pins = (await current()).pinnedDomains;
  assert(pins.length > 0);
  const config = fs.readFileSync(path.join(home, "aicat.yaml"), "utf8");
  assert(pins.every((pin) => config.includes(pin)));
  await stop();
  await launch();
  assert.deepEqual((await current()).pinnedDomains, pins);
  await page.locator("#nav-traffic").click();
  await wait(
    async () =>
      (await page.locator('[data-group="pins"] .side-item').count()) ===
      pins.length,
  );
  for (const source of [
    "e2e/list-selection.cjs",
    "e2e/app-tree.cjs",
    "ui/src/state/traffic.ts",
    "ui/src/state/sidebar.ts",
    "ui/src/components/TrafficSidebar.vue",
  ]) {
    const target = path.join(root, "sources", source);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.copyFileSync(source, target);
  }
  return {
    passed: true,
    selection,
    tree,
    checks: [
      "空分组保持位置并隐藏箭头，收到请求后对齐不变，清空再收到请求时恢复收起状态",
      "滚动、首次单击、右键、键盘与历史选择通过复用场景验证",
      "真实两个进程的应用与域名平铺筛选、搜索叠加、历史与折叠通过",
      "固定域名在清空和重启后仍保留",
    ],
    nativeCoverage: "not run",
  };
}
require("./traffic-default.cjs")
  .run({ verify, scenario: "traffic-browse" })
  .catch((error) => {
    console.error(error);
    process.exitCode = 1;
  });
