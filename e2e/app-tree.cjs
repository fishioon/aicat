const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { spawn } = require("node:child_process");

module.exports = async function verifyAppTree({
  page,
  root,
  send,
  request,
  api,
  fixturePort,
  proxyPort,
  navigate,
  settled,
  evaluate,
  wait,
  auto,
}) {
  await navigate("traffic");
  if (await page.locator("#clear").isEnabled())
    await page.locator("#clear").click();
  await page.waitForFunction(() => window.trafficView.state().total === 0);
  const domain = `127.0.0.1:${fixturePort}`;
  for (const target of [
    "/app-tree/v1/a",
    "/app-tree/v1/ab",
    "/app-tree/v1/a/child",
    "/app-tree/v10/sibling",
  ])
    await send(target);
  await request(proxyPort, `http://localhost:${fixturePort}/other-host`);

  const python = spawn(
    "python3",
    [
      "-u",
      "-c",
      `
import http.client, sys
c = http.client.HTTPConnection('127.0.0.1', ${proxyPort})
for p in ['/app-tree/v1/a', '/python-only']:
    c.request('GET', 'http://${domain}' + p)
    r = c.getresponse()
    assert r.status == 200
    r.read()
print('ready', flush=True)
sys.stdin.read()
c.close()
`,
    ],
    { stdio: ["pipe", "pipe", "pipe"] },
  );
  let output = "",
    stderr = "";
  python.stdout.on("data", (data) => (output += data));
  python.stderr.on("data", (data) => (stderr += data));
  try {
    await wait(() => {
      assert(python.exitCode === null, stderr || "Python fixture exited early");
      return output.includes("ready");
    });
    let rows;
    const appKey = (row) =>
      row.clientApp?.bundleId
        ? "bundle:" + row.clientApp.bundleId.toLowerCase()
        : row.clientApp?.name
          ? "process:" + row.clientApp.name.toLowerCase()
          : "";
    try {
      await wait(async () => {
        rows = await api();
        return (
          rows.length === 7 &&
          new Set(rows.map(appKey)).size === 2 &&
          rows.some((row) => row.url.endsWith("/python-only") && appKey(row))
        );
      });
    } finally {
      fs.writeFileSync(
        path.join(root, "app-tree-requests.json"),
        JSON.stringify(rows, null, 2),
      );
    }
    const first = rows.find((row) => row.url.endsWith("/other-host"));
    const key = appKey(first);
    const appRows = rows.filter((row) => appKey(row) === key);
    assert.equal(appRows.length, 5);
    await page.waitForFunction(() => window.trafficView.state().total === 7);

    const apps = page.locator('[data-group="apps"]');
    for (const key of ["apps", "domains"]) {
      const title = page.locator(`[data-group="${key}"] > .group-title`);
      if ((await title.getAttribute("aria-expanded")) === "false")
        await title.click();
    }
    const app = apps.locator(`[data-app=${JSON.stringify(key)}]`);
    const domainItem = page.locator(`[data-group="domains"] [data-host=${JSON.stringify(domain)}]`);
    const visibleIDs = () =>
      page.evaluate(() => window.trafficView.state().ids);
    const expectRows = async (expected) => {
      const ids = expected.map((row) => row.id).sort((a, b) => a - b);
      await wait(
        async () => JSON.stringify(await visibleIDs()) === JSON.stringify(ids),
      );
    };
    await app.click();
    await expectRows(appRows);
    assert.equal(await app.locator(".count").innerText(), "5");
    assert.equal(await app.getAttribute("aria-expanded"), null);
    await apps.locator(".group-title").click();
    await expectRows(appRows);
    await apps.locator(".group-title").click();
    assert.equal(await app.getAttribute("aria-current"), "true");
    const hostRows = rows.filter(row => new URL(row.url).host === domain);
    await domainItem.click();
    await expectRows(hostRows);
    await page.locator("#history-back").click();
    await expectRows(appRows);
    await page.locator("#history-forward").click();
    await expectRows(hostRows);
    await page.locator("#search").fill("python-only");
    await expectRows(hostRows.filter(row => row.url.endsWith("/python-only")));
    await app.click();
    await expectRows([]);
    await page.locator("#all-domains").click();
    await expectRows(rows.filter(row => row.url.endsWith("/python-only")));
    await page.locator("#search").fill("");
    await expectRows(rows);
    await domainItem.click({button:"right"});
    await page.locator("#popup").getByRole("menuitem",{name:"固定",exact:true}).click();
    const pinned = page.locator(`[data-group="pins"] [data-host=${JSON.stringify(domain)}]`);
    await pinned.click();
    await expectRows(hostRows);
    assert.equal(await page.locator('#domains [aria-current="true"]').count(),1);
    assert.equal(await page.locator("#domains .side-group-list [aria-expanded]").count(),0);
    await page.screenshot({path:path.join(root,"traffic-flat-domains.png")});
    await app.click();
    await page.screenshot({path:path.join(root,"traffic-flat-apps.png")});
    await page.locator("#clear").click();
    await page.waitForFunction(() => window.trafficView.state().total === 0);
    assert.equal(await pinned.locator(".count").innerText(),"0");
    return {passed:true,requestCount:rows.length,appCount:2};
  } finally {
    python.stdin.end();
    if (python.exitCode === null) python.kill();
  }
};
