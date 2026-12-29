const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { buildTarball } = require("./_helpers.cjs");

async function agentPackage({
  root,
  home,
  launch,
  stop,
  rpc,
  wait,
  page,
  shot,
  check,
}) {
  const name = "@openai/codex";
  const userHome = fs.mkdtempSync(path.join(root, "user-"));
  const archives = {};
  for (const version of ["1.0.0", "1.1.0", "1.2.0"]) {
    archives[version] = buildTarball(root, version, {
      "package.json": JSON.stringify({
        name,
        version,
        bin: { codex: "bin/codex.js" },
      }),
      "bin/codex.js":
        version === "1.1.0"
          ? "process.exit(1)"
          : `console.log("codex-cli ${version}")`,
    }).buf;
  }
  let lookups = 0, offline = false;
  let latest = "1.0.0",
    stall = true;
  const server = http.createServer((req, res) => {
    if (stall) return;
    if (req.url === "/mirror/" + name + "/latest")
      return res.end(JSON.stringify({ name, version: "1.2.0" }));
    if (req.url === "/" + name + "/latest") {
      lookups++;
      if (offline) return res.writeHead(503).end();
      return res.end(JSON.stringify({ name, version: latest }));
    }
    const version = req.url.slice(1, -4);
    if (archives[version]) return res.end(archives[version]);
    res.setHeader("Content-Type", "application/json");
    res.end(
      JSON.stringify({
        name,
        "dist-tags": { latest },
        versions: Object.fromEntries(
          Object.entries(archives)
            .filter(([v]) => v <= latest)
            .map(([v, archive]) => [
              v,
              {
                name,
                version: v,
                bin: { codex: "bin/codex.js" },
                dist: {
                  tarball: registry + "/" + v + ".tgz",
                  integrity:
                    "sha512-" +
                    crypto
                      .createHash("sha512")
                      .update(archive)
                      .digest("base64"),
                },
              },
            ]),
        ),
      }),
    );
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  const registry = "http://127.0.0.1:" + server.address().port;
  const start = async () => {
    await launch({
      extraEnv: {
        AICAT_E2E_PLUGIN_REGISTRY: registry,
        AICAT_E2E_PLUGIN_MIRROR: registry + "/mirror",
        PATH: "/usr/bin:/bin",
        HOME: userHome,
      },
    });
    await page.locator("#nav-extensions").click();
    await page.locator("#directory-extension-codex").click();
    await page.locator(".agent-detail").waitFor();
  };
  const state = async () =>
    (await rpc("State")).extensions.find((x) => x.id === "codex");
  const current = path.join(home, "plugins/codex/current.json");
  const header = page.locator(".agent-detail .xd-head-top");
  const status = page.locator("#extension-update-status");
  const update = page.locator("#extension-update");
  const checkNow = async () => {
    await page.locator("#extension-menu").click();
    await page.locator('[data-action="extension-menu-check-update"]').click();
  };
  const upToDate = () =>
    status.filter({ hasText: "已是最新版本" }).waitFor({ timeout: 6000 });
  const revisit = async () => {
    await page.locator("#extension-back-directory").click();
    await page.locator("#directory-extension-codex").click();
    await upToDate();
  };
  try {
    await start();
    assert.equal((await state()).installed, false);
    assert.equal(await page.locator("#feature-codex").count(), 0);
    assert.equal((await state()).canEnable, false);
    await assert.rejects(rpc("SetExtensionEnabled", "codex", true), /请在会话中选择 Agent/);
    await shot("codex-not-installed");
    await page.locator("#extension-install").click();
    await wait(async () => (await state()).operation.stage === "downloading");
    await page.locator("#extension-install:disabled").getByText("正在下载 Agent…").waitFor();
    await header.screenshot({ path: path.join(root, "codex-downloading.png") });
    await page.locator("#extension-install-cancel").click();
    await wait(async () => (await state()).operation.status === "cancelled");
    assert(!fs.existsSync(current));
    stall = false;
    assert.equal((await rpc("State")).roomDefaultAgent, "");
    await page.locator("#extension-install:enabled").click();
    await wait(async () => (await state()).operation.status !== "running");
    await upToDate();
    assert.equal(await update.count(), 0);
    assert.equal(lookups, 1);
    await revisit();
    assert.equal(lookups, 1);
    const first = fs.readFileSync(current, "utf8");
    assert.equal((await state()).installedVersion,"1.0.0");
    assert.equal((await rpc("State")).roomDefaultAgent, "codex");
    assert.equal((await state()).modelApi,"responses");
    assert(fs.existsSync(current));
    assert.equal((await state()).enabled, false);
    assert.equal((await rpc("State")).certificate.trusted, false);
    assert.equal((await state()).ready, false);
    assert.equal((await state()).agentStatus,"models");
    assert.equal((await state()).nativeAccount.name,"ChatGPT");
    await page.locator("#agent-default-model").waitFor();
    await shot("codex-managed");
    offline = true;
    await checkNow();
    await status.getByText("重试").waitFor();
    assert.match(await status.innerText(), /检查更新失败/);
    assert.equal(await update.count(), 0);
    assert.equal(lookups, 2);
    offline = false;
    await status.getByText("重试").click();
    await upToDate();
    assert.equal(lookups, 3);
    await rpc("SetNPMRegistry", "npmmirror");
    await update.filter({ hasText: "更新至 1.2.0" }).waitFor();
    await header.screenshot({ path: path.join(root, "codex-update-available.png") });
    await rpc("SetNPMRegistry", "npm");
    await upToDate();
    assert.equal(lookups, 3);
    await page.clock.setFixedTime(Date.now() + 6 * 60 * 60 * 1000);
    await revisit();
    assert.equal(lookups, 4);
    assert.equal(fs.readFileSync(current, "utf8"), first);
    check("Read-only version checks support retry and cache each registry separately for six hours.");
    await page.locator("#agent-login").waitFor();
    await page.locator("#nav-overview").click();
    await page.locator("#connect-provider").waitFor();
    assert.equal(await page.locator('[data-provider-id="@chatgpt"]').count(),0);
    await page.locator("#connect-provider").click();
    await page.locator("#provider-name").waitFor();
    assert.equal(await page.locator('[data-add-provider="@chatgpt"]').count(),0);
    check("Native accounts stay in Extensions and are absent from Providers.");
    check(
      "Installed through the extension UI after cancellation without enabling interception",
    );
    latest = "1.1.0";
    await assert.rejects(rpc("UpdateExtension", "codex"), /版本校验/);
    assert.equal(fs.readFileSync(current, "utf8"), first);
    latest = "1.2.0";
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-codex").click();
    await checkNow();
    await update.filter({ hasText: "更新至 1.2.0" }).waitFor();
    assert.equal(fs.readFileSync(current, "utf8"), first);
    await update.click();
    await upToDate();
    assert.equal((await state()).installedVersion, latest);
    await rpc("UpdateExtension", "codex");
    assert((await state()).operation.unchanged);
    await stop();
    await start();
    await upToDate();
    await header.screenshot({ path: path.join(root, "codex-current.png") });
    assert.equal((await state()).installedVersion, latest);
    await page.locator("#extension-menu").click();
    await page.locator('[data-action="extension-menu-uninstall"]').click();
    await page.locator("#dialog button").filter({ hasText: "确定" }).click();
    await page.locator("#extension-install:enabled").waitFor();
    assert(!(await state()).installed);
    assert(!fs.existsSync(current));
    await page.locator("#extension-install").click();
    await page.locator("#agent-login").click();
    await page.locator(".agent-detail [role=alert]").waitFor({timeout:10000});
    assert.equal((await state()).nativeAccount.linked,false);
    check("The version-only fixture stays installed and signed out after a failed login.");
    check(
      "A failed update retained the previous package, a verified update persisted across restarts and uninstalled cleanly",
    );
  } finally {
    server.closeAllConnections();
    server.close();
  }
}
module.exports = {
  fn: agentPackage,
  opts: {
    autoLaunch: false,
    config: "",
    fixture: {
      trusted: false,
      proxy: { http: { enabled: false }, https: { enabled: false } },
    },
  },
};
