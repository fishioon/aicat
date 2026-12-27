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
  let latest = "1.0.0",
    stall = true;
  const server = http.createServer((req, res) => {
    if (stall) return;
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
        PATH: "/usr/bin:/bin",
        HOME: home,
      },
    });
    await page.locator("#nav-extensions").click();
    await page.locator("#directory-extension-codex").click();
    await page.locator(".agent-detail").waitFor();
  };
  const state = async () =>
    (await rpc("State")).extensions.find((x) => x.id === "codex");
  const current = path.join(home, "plugins/codex/current.json");
  try {
    await start();
    assert.equal((await state()).installed, false);
    assert.equal(await page.locator("#feature-codex").count(), 0);
    assert.equal((await state()).canEnable, false);
    await assert.rejects(rpc("SetExtensionEnabled", "codex", true), /请在会话中选择 Agent/);
    await shot("codex-not-installed");
    await page.locator("#extension-install").click();
    await wait(async () => (await state()).operation.stage === "downloading");
    await page.locator("#extension-install-cancel").click();
    await wait(async () => (await state()).operation.status === "cancelled");
    assert(!fs.existsSync(current));
    stall = false;
    assert.equal((await rpc("State")).roomDefaultAgent, "");
    await rpc("InstallProviderExtension","codex");
    assert.equal((await rpc("State")).roomDefaultAgent, "");
    await stop();
    await start();
    assert.equal((await rpc("State")).roomDefaultAgent, "");
    await page.locator("#agent-set-default").click();
    await wait(async () => (await rpc("State")).roomDefaultAgent==="codex");
    await rpc("UninstallExtension","codex");
    check("Provider-only installation and restart leave the global Agent unset until selected in the Agent extension.");
    await page.locator("#extension-install:enabled").click();
    await wait(async () => (await state()).operation.status !== "running");
    await page
      .locator("#extension-update:enabled")
      .waitFor({ timeout: 6000 })
      .catch(async () => {
        throw Error(JSON.stringify(await state()));
      });
    const first = fs.readFileSync(current, "utf8");
    assert.equal((await state()).installedVersion,"1.0.0");
    assert.equal((await state()).modelApi,"responses");
    assert(fs.existsSync(current));
    assert.equal((await state()).enabled, false);
    assert.equal((await rpc("State")).certificate.trusted, false);
    assert.equal((await state()).ready, false);
    assert.equal((await state()).agentStatus,"models");
    assert.equal((await state()).accountProvider.name,"ChatGPT");
    await page.locator("#agent-default-model").waitFor();
    await shot("codex-managed");
    await page.locator("#agent-login").waitFor();
    await page.locator("#nav-overview").click();
    await page.locator("#connect-provider").waitFor();
    assert.equal(await page.locator('[data-provider-id="@chatgpt"]').count(),0);
    await page.locator("#connect-provider").click();
    await page.locator('[data-add-provider="@chatgpt"]').click();
    await page.locator("#provider-login").waitFor();
    await shot("codex-needs-provider");
    check("Installed Codex offers ChatGPT in Providers without starting the login flow.");
    check(
      "Installed through the extension UI after cancellation without enabling interception",
    );
    latest = "1.1.0";
    await assert.rejects(rpc("UpdateExtension", "codex"), /版本校验/);
    assert.equal(fs.readFileSync(current, "utf8"), first);
    latest = "1.2.0";
    await rpc("UpdateExtension", "codex");
    assert.equal((await state()).installedVersion, latest);
    await rpc("UpdateExtension", "codex");
    assert((await state()).operation.unchanged);
    await stop();
    await start();
    assert.equal((await state()).installedVersion, latest);
    await page.locator("#extension-menu").click();
    await page.locator('[data-action="extension-menu-uninstall"]').click();
    await page.locator("#dialog button").filter({ hasText: "确定" }).click();
    await page.locator("#extension-install:enabled").waitFor();
    assert(!(await state()).installed);
    assert(!fs.existsSync(current));
    await page.locator("#nav-overview").click();
    await page.locator("#connect-provider").click();
    await page.locator('[data-add-provider="@chatgpt"]').click();
    await page.locator("#provider-login").click();
    await wait(async()=> (await state()).installed);
    // This version-only executable cannot authenticate. Installation must
    // survive the failure without connecting a fictitious account.
    await page.locator("#provider [role=alert]").waitFor({timeout:10000});
    assert.equal((await state()).accountProvider.linked,false);
    assert.equal((await state()).accountProvider.listed,false);
    assert.equal(await page.locator('[data-provider-id="@chatgpt"]').count(),0);
    check("Adding ChatGPT installs Codex and a failed sign-in leaves it unlinked.");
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
