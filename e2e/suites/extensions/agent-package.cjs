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
    await page.locator("#codex-recheck:enabled").waitFor();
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
    await page.locator("#extension-install:enabled").click();
    await wait(async () => (await state()).operation.status !== "running");
    await page
      .locator("#extension-update:enabled")
      .waitFor({ timeout: 6000 })
      .catch(async () => {
        throw Error(JSON.stringify(await state()));
      });
    const first = fs.readFileSync(current, "utf8");
    const runtime = await rpc("CodexRuntime", true);
    assert.equal(runtime.source, "managed");
    assert.equal(runtime.version, "1.0.0");
    assert(runtime.path.includes("plugins/codex/"));
    assert.equal((await state()).enabled, false);
    assert.equal((await rpc("State")).certificate.trusted, false);
    await shot("codex-managed");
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
    assert.equal((await rpc("CodexRuntime", true)).version, latest);
    await page.locator("#extension-menu").click();
    await page.locator('[data-action="extension-menu-uninstall"]').click();
    await page.locator("#dialog button").filter({ hasText: "确定" }).click();
    await page.locator("#extension-install:enabled").waitFor();
    await page.locator("#codex-path").waitFor({ state: "detached" });
    assert(!(await rpc("CodexRuntime", false)).available);
    assert(!fs.existsSync(current));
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
    config: "extraPaths: [/usr/bin]\n",
    fixture: {
      trusted: false,
      proxy: { http: { enabled: false }, https: { enabled: false } },
    },
  },
};
