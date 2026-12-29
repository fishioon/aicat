const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { execFileSync } = require("node:child_process");
const { sleep } = require("../../lib/harness.cjs");
const { buildTarball } = require("./_helpers.cjs");

async function extensionLifecycle({ page, root, home, rpc, wait, launch, stop, errors }) {
  const checks = [];
  const packageName = "@aicat/xchat";
  const versions = ["1.0.0", "1.0.1", "1.0.2"];
  const archives = new Map();
  for (const version of versions) {
    const { buf } = buildTarball(root, "lc-" + version, {
      "package.json": JSON.stringify({
        name: packageName, version, type: "module",
        aicat: {api:4, id:"xchat",channel_id:"xchat",username:"fixture",entry:"index.mjs",fields:[{key:"password",type:"secret",required:true}]},
        scripts: { postinstall: "node -e \"require('fs').writeFileSync('INSTALL_SCRIPT_RAN','@aicat/xchat')\"" },
      }),
      "index.mjs": `import fs from "node:fs";
        const server=Bun.serve({hostname:"127.0.0.1",port:0,fetch(){
         return Response.json({channel_id:"xchat",username:"fixture",account_id:"fixture",name:"Fixture",token:"session",capabilities:[]})
        }});
        fs.writeFileSync(process.env.AICAT_PORT_FILE,"http://127.0.0.1:"+server.port+"\\n");`,
    });
    archives.set(version, buf);
  }
  let unavailable = false, stall = false, stalled = false;
  const requests = [];
  const serve = (req, res) => {
    const origin = "http://" + req.headers.host;
    requests.push(origin + req.url);
    if (unavailable) { res.writeHead(503); return res.end("fixture unavailable"); }
    if (stall) { stalled = true; req.on("close", () => res.destroy()); return; }
    const requested = versions.find((v) => req.url === `/${v}.tgz`);
    if (requested) return res.end(archives.get(requested));
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({
      name: packageName,
      "dist-tags": { latest: "1.0.2" },
      versions: Object.fromEntries(versions.map((v) => [v, {
        name: packageName, version: v,
        dist: {
          tarball: `${origin}/${v}.tgz`,
          integrity: "sha512-" + crypto.createHash("sha512").update(archives.get(v)).digest("base64"),
        },
      }])),
    }));
  };
  const server = http.createServer(serve);
  const mirror = http.createServer(serve);
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  await new Promise((r) => mirror.listen(0, "127.0.0.1", r));
  const mirrorUrl = `http://127.0.0.1:${mirror.address().port}`;
  const registryUrl = `http://127.0.0.1:${server.address().port}`;
  const installedFile = path.join(home, "plugins/xchat/current.json");
  const state = async () => (await rpc("State")).extensions.find((x) => x.id === "xchat");
  const start = async (version) => {
    await launch({
      extraEnv: { AICAT_E2E_PLUGIN_REGISTRY: registryUrl, AICAT_E2E_PLUGIN_MIRROR: mirrorUrl, AICAT_E2E_PLUGIN_VERSION: version },
      waitOverview: false,
    });
    await page.locator("#nav-extensions").click();
    await page.locator("#extensions-all").click();
    await page.locator("#directory-extension-xchat").click();
  };
  page.setDefaultTimeout(20000);

  try {
    await start("1.0.0");
    const source = await page.locator("#extension-package-source").innerText();
    assert(source.includes(registryUrl) && source.includes(packageName + "@1.0.0"));
    stall = true;
    await page.locator("#extension-install").click();
    await wait(() => stalled, 20000);
    await wait(async () => (await state()).operation.stage === "downloading", 20000);
    const download = page.locator(".xd-actions #extension-install");
    await download.locator(".spin").waitFor();
    await download.getByText("正在下载插件…").waitFor();
    assert.equal(await page.locator(".extension-detail progress").count(), 0);
    assert(await page.locator("#extension-install").isDisabled());
    assert(!((await page.locator("body").getAttribute("class")) || "").split(" ").includes("busy"));
    await assert.rejects(
      Promise.race([rpc("InstallExtension", "xchat"), sleep(1500).then(() => { throw Error("duplicate request blocked"); })]),
      (e) => !e.message.includes("duplicate request blocked"),
    );
    await page.locator("#nav-overview").click();
    await page.getByRole("heading", { name: "网关运行中", exact: true }).waitFor();
    await page.locator("#nav-extensions").click();
    await page.locator("#extensions-all").click();
    await page.locator("#directory-extension-xchat").click();
    await page.locator("#extension-install-cancel").waitFor();
    await wait(async () => /已用 [1-9]\d* 秒/.test(await download.getAttribute("title")), 20000);
    assert(await page.locator("#extension-package-source").isVisible());
    assert.match(await download.getAttribute("title"), /下载受网络影响/);
    await page.screenshot({ path: path.join(root, "install-downloading.png") });
    await rpc("SetPreferences", { language: "en", theme: "dark" });
    await download.getByText("Downloading plugin…").waitFor();
    await page.setViewportSize({ width: 860, height: 900 });
    assert(await download.evaluate((el) => el.getBoundingClientRect().right <= window.innerWidth));
    await page.screenshot({ path: path.join(root, "install-downloading-en-dark.png") });
    await page.locator("#extension-install-cancel").click();
    await wait(async () => (await state()).operation.status === "cancelled", 5000);
    await wait(async () => (await page.locator("#extension-install-status").innerText()).includes("Installation cancelled"), 20000);
    assert(!fs.existsSync(installedFile));
    assert(!fs.readdirSync(path.dirname(installedFile)).some((n) => n.startsWith(".install-")));
    await rpc("SetPreferences", { language: "zh-Hans", theme: "light" });
    await page.setViewportSize({ width: 1180, height: 900 });
    stall = false;
    stalled = false;
    checks.push("slow install progress, navigation, duplicate rejection, and UI cancel with staging cleanup");

    unavailable = true;
    await page.locator("#extension-install").click();
    await wait(async () => (await state()).operation.status === "failed", 20000);
    await page.locator("#extension-install-status summary").click();
    await page.locator("#extension-install-status pre").waitFor();
    assert((await page.locator("#extension-install-status pre").innerText()).includes("插件安装失败"));
    await page.screenshot({ path: path.join(root, "install-failed.png") });
    assert(!fs.existsSync(installedFile));
    assert(!fs.readdirSync(path.dirname(installedFile)).some((n) => n.startsWith(".install-")));
    unavailable = false;
    await page.locator("#extension-install").click();
    await wait(async () => (await state()).installed, 20000);
    await wait(async () => (await state()).operation.status === "completed", 20000);
    await wait(async () => (await page.locator("#notice").innerText()).includes("插件已安装"), 20000);
    assert.equal((await state()).installedVersion, "1.0.0");
    assert.equal(fs.readFileSync(path.join(home, "plugins/xchat/1.0.0/node_modules", packageName, "INSTALL_SCRIPT_RAN"), "utf8"), packageName);
    assert.equal((await rpc("State")).messageChannels.xchat.pid, 0);
    const stamp = fs.readFileSync(installedFile, "utf8");
    await rpc("InstallExtension", "xchat");
    assert.equal(fs.readFileSync(installedFile, "utf8"), stamp);
    checks.push("registry failure cleans staging; retry runs the direct @aicat package's install script; install is idempotent");

    assert.equal(await page.locator("#xchat-agent-binary,#xchat-agent-enabled").count(), 0);
    assert.equal((await rpc("ReadExtensionConfig", "xchat")).retained, "keep-me");
    const before = fs.readFileSync(path.join(home, "aicat.yaml"), "utf8");
    for (const patch of [{ enabled: true }, { secret: "forbidden" }, { agent: { binary: 5 } }, { agent: { unexpected: true } }])
      await assert.rejects(rpc("UpdateExtensionConfig", "xchat", patch), /unknown method/);
    assert.equal(fs.readFileSync(path.join(home, "aicat.yaml"), "utf8"), before);
    await assert.rejects(rpc("UpdateExtensionConfig", "codex", { agent: { enabled: true } }), /unknown method/);
    await assert.rejects(rpc("UpdateExtension", "codex"));
    await assert.rejects(rpc("UninstallExtension", "traffic"));
    checks.push("channel config preserves sibling fields, rejects invalid fields, keeps built-in package ops unavailable");

    const {id:binding}=await rpc("ConfigureMessageChannel","xchat",{values:{password:"retained-private-secret"}});
    const digest=crypto.createHash("sha256").update("fixture").digest("hex");
    const credentials=path.join(home,"credentials/accounts/xchat",digest+".json");
    const cursor=path.join(home,"state/channels/xchat",digest,"cursor.json");
    const credential=fs.readFileSync(credentials,"utf8");
    assert(requests.includes(registryUrl + "/1.0.0.tgz"));
    assert(requests.every(url => url.startsWith(registryUrl + "/")));
    requests.length = 0;
    await page.locator("#nav-settings").click();
    await page.locator("#npm-registry-npm[aria-checked=true]").waitFor();
    await page.locator("#npm-registry-npmmirror").click();
    await page.locator("#npm-registry-npmmirror[aria-checked=true]").waitFor();
    await page.screenshot({path: path.join(root, "npm-registry.png")});
    await stop();
    await start("1.0.1");
    assert.equal((await rpc("State")).npmRegistry, "npmmirror");
    assert((await page.locator("#extension-package-source").innerText()).includes(mirrorUrl));
    assert.equal((await state()).installedVersion, "1.0.0");
    assert.equal((await state()).updateAvailable, true);
    assert.equal(fs.readFileSync(credentials,"utf8"), credential);
    assert.equal((await rpc("ReadExtensionConfig", "xchat")).retained, "keep-me");
    await page.locator("#extension-update").waitFor();
    unavailable = true;
    await page.locator("#extension-update").click();
    await wait(() => page.locator("#extension-update").isEnabled(), 20000);
    assert(requests.length > 0 && requests.every(url => url.startsWith(mirrorUrl + "/")));
    assert.equal(fs.readFileSync(installedFile, "utf8"), stamp);
    assert.equal((await state()).installedVersion, "1.0.0");
    assert.equal(fs.readFileSync(credentials,"utf8"), credential);
    unavailable = false;
    await page.locator("#extension-update").click();
    await wait(async () => (await state()).installedVersion === "1.0.1", 20000);
    assert.equal((await state()).enabled, false);
    assert.equal((await state()).updateAvailable, false);
    assert.equal((await rpc("State")).messageChannels[binding].configured,true);
    assert(fs.existsSync(path.join(home, "plugins/xchat/1.0.0")));
    await page.screenshot({ path: path.join(root, "updated.png") });
    assert(requests.includes(mirrorUrl + "/1.0.1.tgz"));
    assert(requests.every(url => url.startsWith(mirrorUrl + "/")));
    await page.locator("#nav-settings").click();
    await page.locator("#npm-registry-npm").click();
    await page.locator("#npm-registry-npm[aria-checked=true]").waitFor();
    requests.length = 0;
    checks.push("npm source survives restart, uses only the selected registry even on failure and can be switched back");
    checks.push("failed update preserves old installation; UI update switches atomically and requires revalidation");

    await stop();
    await start("1.0.2");
    stall = true;
    const req = rpc("UpdateExtension", "xchat").catch(() => {});
    await wait(() => stalled, 20000);
    await page.locator("#extension-update:disabled .spin").waitFor();
    const pids = execFileSync("pgrep", ["-f", "--", `--home ${home}`], { encoding: "utf8" }).trim().split(/\s+/).filter(Boolean);
    for (const pid of pids) try { process.kill(Number(pid), "SIGKILL"); } catch {}
    await wait(() => pids.every((pid) => { try { process.kill(Number(pid), 0); return false; } catch { return true; } }), 5000);
    await req;
    stall = false;
    await start("1.0.2");
    assert.equal((await state()).installedVersion, "1.0.1");
    assert.equal((await state()).updateAvailable, true);
    checks.push("SIGKILL during package prepare leaves current version usable after restart");

    fs.mkdirSync(path.dirname(cursor),{recursive:true});
    fs.writeFileSync(cursor,'{"cursor":"42"}');
    fs.mkdirSync(path.join(home, "rooms/retained"), { recursive: true });
    fs.writeFileSync(path.join(home, "rooms/retained/messages.jsonl"), "retained message");
    const blockedDir = path.join(home, "plugins/xchat/1.0.1/node_modules");
    fs.chmodSync(blockedDir, 0);
    try {
      await assert.rejects(rpc("UninstallExtension", "xchat"));
      assert(!fs.existsSync(installedFile));
      assert.equal((await state()).installed, false);
      assert.equal((await state()).packagePresent, true);
    } finally {
      fs.chmodSync(blockedDir, 0o700);
    }
    await page.locator("#extension-menu").click();
    await page.locator("[data-action=extension-menu-uninstall]").click();
    await page.locator("#dialog").getByRole("button", { name: "确定", exact: true }).click();
    await wait(async () => !(await state()).packagePresent, 20000);
    await page.locator("#extension-install").waitFor();
    assert(!fs.existsSync(path.join(home, "plugins/xchat")));
    for (const f of [credentials,cursor,path.join(home,"rooms/retained/messages.jsonl")])
      assert(fs.existsSync(f));
    assert.equal((await rpc("ReadExtensionConfig", "xchat")).retained, "keep-me");
    await rpc("UninstallExtension", "xchat");
    await page.screenshot({ path: path.join(root, "uninstalled.png") });
    await stop();
    await start("1.0.2");
    assert.equal((await state()).installed, false);
    assert.equal((await state()).enabled, false);
    await page.locator("#extension-install").click();
    await wait(async () => (await state()).installedVersion === "1.0.2", 20000);
    assert.equal((await rpc("ReadExtensionConfig", "xchat")).retained, "keep-me");
    assert(requests.includes(registryUrl + "/1.0.2.tgz"));
    assert(requests.every(url => url.startsWith(registryUrl + "/")));
    assert.deepEqual(errors, []);
    checks.push("UI uninstall removes all versions, preserves user data, retries after permission failure, and allows reinstall");
    return { passed: true, checks };
  } finally {
    mirror.closeAllConnections();
    await new Promise((r) => mirror.close(r));
    server.closeAllConnections();
    await new Promise((r) => server.close(r));
  }
}

module.exports = {
  fn: extensionLifecycle,
  opts: {
    autoLaunch: false,
    timeout: 20000,
    config: "extensions:\n  xchat:\n    enabled: false\n    retained: keep-me\n  codex:\n    enabled: false\n",
    fixture: { services: [], trusted: false },
  },
};
