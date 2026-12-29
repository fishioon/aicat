const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const net = require("node:net");
const { execFileSync, spawn } = require("node:child_process");
const { buildTarball } = require("./_helpers.cjs");

async function extensionSource({ page, root, home, rpc, wait, launch, stop, errors }) {
  const checks = [];
  const archives = new Map();
  const makeArchive = (key, { id = "fixture.source", name = "@fixture/source-channel", version = "1.0.0", api = 4, prefix = "package", entry = "index.mjs", marker = key } = {}) => {
    const { buf } = buildTarball(root, key, {
      "package.json": JSON.stringify({
        name, version, description: "通用来源安装夹具", type: "module",
        scripts: { postinstall: "echo ran > INSTALL_SCRIPT_RAN", prepare: "echo ran > PREPARE_SCRIPT_RAN" },
        aicat: { api, id, channel_id: id, entry, username:"fixture", fields: [], room: { trigger: { chat: { enabled: true } } } },
      }),
      "index.mjs": 'throw Error("INSTALL_MUST_NOT_EXECUTE_EXTENSION");\n',
      "content.txt": marker,
    }, prefix);
    archives.set(key, buf);
  };
  makeArchive("npm-v1");
  makeArchive("npm-v2", { version: "1.1.0" });
  makeArchive("directory", { id: "fixture.directory", name: "@fixture/local-channel" });
  makeArchive("git", { id: "fixture.git", name: "@fixture/git-channel", marker: "first commit" });
  makeArchive("archive", { id: "fixture.archive", name: "@fixture/archive-channel" });
  makeArchive("slow", { id: "fixture.slow", name: "@fixture/slow-channel" });
  makeArchive("invalid", { id: "fixture.invalid", name: "@fixture/invalid-channel", api: 99 });
  makeArchive("collision", { id: "codex", name: "@fixture/collision" });
  makeArchive("identity", { id: "fixture.archive", name: "@fixture/different-package" });
  makeArchive("wecom-local", { id: "wecom-local", name: "@aicat/wecom-local", version: "0.1.0" });

  makeArchive("recommended", { id: "wecom-local", name: "@aicat/wecom-local", version: "0.2.0" });
  let recommendedAvailable = false;
  const malicious = path.join(root, "unsafe.tgz");
  execFileSync("python3", [
    "-c",
    "import tarfile,sys; t=tarfile.open(sys.argv[1],'w:gz'); h=tarfile.TarInfo('package/escape'); h.type=tarfile.SYMTYPE; h.linkname='../../outside'; t.addfile(h); t.close()",
    malicious,
  ]);
  archives.set("unsafe", fs.readFileSync(malicious));

  const repository = path.join(root, "fixtures", "git", "package");
  const gitEnv = require("../../lib/cli-env.cjs").fixtureEnv(home);
  const git = (...args) => execFileSync("git", ["-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", ...args], { cwd: repository, env: gitEnv });
  git("init", "-b", "stable");
  git("add", ".");
  git("commit", "-m", "first");
  git("branch", "main");
  const gitServer = net.createServer((socket) => {
    const proc = spawn("git", ["daemon", "--inetd", "--export-all", "--base-path=" + path.dirname(repository), repository], { env: gitEnv, stdio: ["pipe", "pipe", "ignore"] });
    socket.on("error", () => socket.destroy());
    proc.stdin.on("error", () => socket.destroy());
    socket.pipe(proc.stdin);
    proc.stdout.pipe(socket);
    socket.on("close", () => proc.kill());
  });
  await new Promise((r) => gitServer.listen(0, "127.0.0.1", r));
  const gitSource = "git://127.0.0.1:" + gitServer.address().port + "/package";
  let registry, slow = true;
  const requests = [];
  const server = http.createServer((req, res) => {
    const url = new URL(req.url, registry || "http://127.0.0.1");
    requests.push({ pathname: url.pathname, authorization: req.headers.authorization, cookie: req.headers.cookie, referer: req.headers.referer });
    const reject = (status) => { res.writeHead(status); res.end("fixture error must not expose a source query"); };
    const json = (v) => { res.setHeader("Content-Type", "application/json"); res.end(JSON.stringify(v)); };
    if (url.pathname === "/unauthorized") return reject(401);
    if (url.pathname === "/forbidden") return reject(403);
    if (url.pathname === "/not-found") return reject(404);
    if (url.pathname === "/redirect-auth") { res.writeHead(302, { Location: registry + "/unauthorized" }); return res.end(); }
    if (url.pathname === "/signed-redirect") { res.writeHead(302, { Location: registry + "/archive.tgz" }); return res.end(); }
    if (url.pathname === "/signed") {
      if (url.searchParams.get("signature") !== "fixture-signed-secret") return reject(403);
      return res.end(archives.get("archive"));
    }
    const key = url.pathname.replace(/^\//, "").replace(/\.tgz$/, "");
    if (archives.has(key)) {
      if (key === "slow" && slow) { req.on("close", () => res.destroy()); return; }
      return res.end(archives.get(key));
    }
    if (decodeURIComponent(url.pathname) === "/@aicat/wecom-local" && recommendedAvailable) {
      const name = "@aicat/wecom-local", version = "0.2.0";
      const dist = { tarball: registry + "/recommended.tgz", integrity: "sha512-" + crypto.createHash("sha512").update(archives.get("recommended")).digest("base64") };
      return json({ name, "dist-tags": { latest: version }, versions: { [version]: { name, version, dist } } });
    }
    if (url.pathname.includes("source-channel")) {
      const bad = url.pathname.includes("bad-source-channel");
      const name = bad ? "@fixture/bad-source-channel" : "@fixture/source-channel";
      return json({
        name,
        "dist-tags": { latest: "1.1.0" },
        versions: Object.fromEntries(["1.0.0", "1.1.0"].map((version, i) => {
          const key = "npm-v" + (i + 1);
          return [version, {
            name, version,
            dist: {
              tarball: registry + "/" + key + ".tgz",
              integrity: "sha512-" + crypto.createHash("sha512").update(bad ? "incorrect" : archives.get(key)).digest("base64"),
            },
          }];
        })),
      });
    }
    reject(404);
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  registry = "http://127.0.0.1:" + server.address().port;

  const state = () => rpc("State");
  const extension = async (id) => (await state()).extensions.find((i) => i.id === id);
  const currentFile = (id) => path.join(home, "plugins", id, "current.json");
  const installedPath = (id) => {
    const rec = JSON.parse(fs.readFileSync(currentFile(id), "utf8"));
    return path.join(home, "plugins", id, rec.directory || rec.version);
  };
  const start = async () => {
    await launch({
      extraEnv: { AICAT_E2E_PLUGIN_REGISTRY: registry },
      waitOverview: false,
    });
    await wait(async () => !!(await state()).extensions.length, 25000);
    await page.locator("#nav-extensions").waitFor();
    await rpc("SetPreferences", { language: "zh-Hans", theme: "light" });
  };
  const openSource = async (source) => {
    await page.locator("#nav-extensions").click();
    await page.locator("#extensions-all").click();
    await page.locator("#channel-package-add").click();
    await page.getByRole("menuitem",{name:/自定义安装插件|Custom install plugin/}).click();
    await page.locator("#custom-source").fill(source);
    await wait(() => page.locator("#custom-install").isEnabled(), 25000);
  };
  const install = async (source, id) => {
    await openSource(source);
    await page.locator("#custom-install").click();
    await page.locator(`.extension-detail[data-extension="${id}"]`).waitFor({ timeout: 30000 });
    assert.equal((await extension(id)).installed, true);
    assert.equal((await extension(id)).enabled, false);
  };
  const rejection = (source, expected) => assert.rejects(rpc("InstallExtensionSource", { source }), expected);
  const assertClean = () => assert(!fs.readdirSync(path.join(home, "plugins")).some((n) => n.startsWith(".source-")));

  try {
    await start();
    await page.locator("#nav-extensions").click();
    await page.locator("#extensions-all").click();
    const installEntry = page.locator("#channel-package-add");
    const searchBox = await page.locator("#extension-search").boundingBox();
    const entryBox = await installEntry.boundingBox();
    assert(Math.abs(entryBox.y + entryBox.height / 2 - searchBox.y - searchBox.height / 2) < 2);
    assert(entryBox.x >= searchBox.x + searchBox.width);
    assert.equal(await installEntry.innerText(), "添加");
    assert(await page.locator(".main-header #channel-package-add").isVisible());
    assert(await page.locator(".ext-filters #extension-source-filter").isVisible());
    await page.locator("#extension-search").focus();
    await page.keyboard.press("Tab");
    assert(await installEntry.evaluate((el) => el === document.activeElement));
    await page.keyboard.press("Enter");
    await page.getByRole("menuitem",{name:/自定义安装插件|Custom install plugin/}).click();
    assert.equal(await page.locator("#breadcrumb .ext-crumb-cur").innerText(), "自定义安装");
    assert.equal(await page.locator("#custom-source").count(), 1);
    assert.equal(await page.locator("#channel-package-form input").count(), 1);
    assert.equal(await page.locator('input[type="password"]').count(), 0);
    assert.equal(await page.locator("#custom-install").isDisabled(), true);
    for (const source of ["https://github.com/example/repo", "./plugin.tgz", "owner/repo", "/tmp/plugin"]) {
      await page.locator("#custom-source").fill(source);
      assert(await page.locator("#npm-mirror").isVisible());
    }
    await page.locator("#custom-source").fill("@fixture/source-channel@^1.0.0");
    await page.locator("#npm-mirror").waitFor();
    await page.locator("#custom-source").fill("");
    await page.screenshot({ path: path.join(root, "source-form.png") });
    checks.push("扩展目录添加入口、键盘打开表单、唯一来源框、无凭据输入及空值禁用");

    await install("@fixture/source-channel@1.0.0", "fixture.source");
    const pinned = fs.readFileSync(currentFile("fixture.source"), "utf8");
    await rpc("UpdateExtension", "fixture.source");
    assert.equal(fs.readFileSync(currentFile("fixture.source"), "utf8"), pinned);
    assert.equal((await extension("fixture.source")).installedVersion, "1.0.0");
    await install("@fixture/source-channel@^1.0.0", "fixture.source");
    assert.equal((await extension("fixture.source")).installedVersion, "1.1.0");
    checks.push("单框输入 npm 固定版本及范围，Bun 解析版本，固定版本检查不重装");

    await install(gitSource, "fixture.git");
    const firstGit = fs.readFileSync(currentFile("fixture.git"), "utf8");
    const deps = JSON.parse(fs.readFileSync(path.join(installedPath("fixture.git"), "package.json"))).dependencies;
    assert.equal(deps["@fixture/git-channel"], gitSource);
    const firstDir = installedPath("fixture.git");
    assert.equal(await page.locator("#extension-update").innerText(), "检查并更新");
    await page.locator("#extension-update").click();
    await wait(async () => (await page.locator("#notice").innerText()).includes("已是最新版本"));
    assert.equal(fs.readFileSync(currentFile("fixture.git"), "utf8"), firstGit);
    fs.writeFileSync(path.join(repository, "content.txt"), "second commit");
    git("commit", "-am", "second");
    await rpc("UpdateExtension", "fixture.git");
    const secondDir = installedPath("fixture.git");
    assert.notEqual(secondDir, firstDir);
    assert(fs.existsSync(firstDir));
    assert.equal(fs.readFileSync(path.join(secondDir, "node_modules/@fixture/git-channel/content.txt"), "utf8"), "second commit");
    assert(fs.readFileSync(path.join(secondDir, "bun.lock"), "utf8").includes(git("rev-parse", "HEAD").toString().trim()));
    const manifest = path.join(repository, "package.json");
    const pkg = JSON.parse(fs.readFileSync(manifest));
    pkg.aicat.id = "changed-id";
    fs.writeFileSync(manifest, JSON.stringify(pkg));
    git("commit", "-am", "invalid identity");
    await assert.rejects(rpc("UpdateExtension", "fixture.git"), /身份/);
    assert.equal(installedPath("fixture.git"), secondDir);
    checks.push("未指定分支时由 Bun 跟踪默认分支 stable，main 保持不变，检查无变化不重装，同版本新提交切换目录，身份不符保留原安装");

    const folder = path.join(root, "fixtures", "directory", "package");
    await install(folder, "fixture.directory");
    fs.writeFileSync(path.join(folder, "content.txt"), "local edit");
    await rpc("UpdateExtension", "fixture.directory");
    assert.equal(fs.readFileSync(path.join(installedPath("fixture.directory"), "node_modules/@fixture/local-channel/content.txt"), "utf8"), "local edit");
    checks.push("本地目录内容变更后重新安装，即使版本和依赖不变也能读到新内容");

    const signed = registry + "/signed?signature=fixture-signed-secret";
    await install(signed, "fixture.archive");
    await page.locator("#extension-menu").click();
    await page.locator('[data-action="extension-info"]').click();
    await page.locator("#extension-information[open]").waitFor();
    assert(!(await page.locator("#extension-package-source").innerText()).includes("fixture-signed-secret"));
    assert.equal((await extension("fixture.archive")).packageSource, "custom");
    await page.screenshot({ path: path.join(root, "archive-installed.png") });
    await page.keyboard.press("Escape");
    await page.locator("#extension-information").waitFor({state:"hidden"});
    await openSource(signed);
    assert.equal(await page.locator("#custom-more-options").count(), 0);
    await page.screenshot({ path: path.join(root, "archive-recognized.png") });
    checks.push("不要求 .tgz 后缀的安装包地址与临时授权链接可用；安装包不显示独立版本字段，界面来源不暴露查询参数");

    await rpc("InstallExtensionSource", { source: registry + "/signed-redirect?signature=fixture-signed-secret" });
    const before = fs.readFileSync(path.join(home, "state/channel-catalog.json"), "utf8");
    const stable = fs.readFileSync(currentFile("fixture.archive"), "utf8");
    for (const [src, pat] of [
      [registry + "/unauthorized", /插件安装失败/],
      [registry + "/forbidden", /插件安装失败/],
      [registry + "/redirect-auth", /插件安装失败/],
      [registry + "/not-found", /插件安装失败/],
      [registry + "/invalid.tgz", /渠道 API/],
      [registry + "/collision.tgz", /此 Agent 仅支持官方安装包/],
      [registry + "/identity.tgz", /扩展标识/],
      [registry + "/unsafe.tgz", /声明|安装失败/],
      ["--global", /有效的安装来源/],
      ["https://user:password@github.com/fixture/channel", /账号密码/],
    ]) await rejection(src, pat);
    await rejection("@fixture/bad-source-channel", /integrity/i);
    assert.equal(fs.readFileSync(path.join(home, "state/channel-catalog.json"), "utf8"), before);
    assert.equal(fs.readFileSync(currentFile("fixture.archive"), "utf8"), stable);
    assertClean();
    checks.push("401/403、重定向后认证、404、无效 API、内置 ID 与包身份冲突、无效归档、命令行参数及完整性错误拒绝；不污染目录或覆盖原安装");

    await openSource(registry + "/unauthorized");
    await page.locator("#custom-install").click();
    await wait(async () => /插件安装失败/.test(await page.locator("#custom-install-error").innerText()), 25000);
    await page.screenshot({ path: path.join(root, "authentication-failed.png") });
    await openSource(registry + "/slow.tgz");
    await page.locator("#custom-install").click();
    await page.locator("#custom-install-cancel").waitFor();
    await assert.rejects(rpc("InstallExtensionSource", { source: "@fixture/source-channel" }), /登记其他渠道包|安装操作/);
    await page.locator("#nav-settings").click();
    await page.locator("#nav-extensions").click();
    await page.locator("#extensions-all").click();
    await page.locator("#channel-package-add").click();
    await page.getByRole("menuitem",{name:/自定义安装插件|Custom install plugin/}).click();
    await page.locator("#custom-install-cancel").waitFor();
    await page.locator("#custom-install:disabled .spin").waitFor();
    await page.locator("#custom-install").getByText("正在下载插件…").waitFor();
    await page.screenshot({ path: path.join(root, "source-downloading.png") });
    await page.locator("#custom-install-cancel").click();
    await wait(async () => (await state()).extensionInstallation.status === "cancelled", 25000);
    await wait(() => page.locator("#custom-install").isEnabled(), 25000);
    assertClean();
    slow = false;
    await page.locator("#custom-install").click();
    await page.locator('.extension-detail[data-extension="fixture.slow"]').waitFor({ timeout: 30000 });
    checks.push("认证失败在表单内明确提示；慢下载期间可导航，返回后显示真实进度和取消；重复提交拒绝，取消后可重试且暂存清理");

    await page.locator("#extensions-all").click();
    await page.locator("#directory-install-wecom-local").click();
    await page.getByRole("button", { name: "从其他来源安装" }).click();
    await page.locator("#custom-source").fill(registry + "/wecom-local.tgz");
    await page.locator("#custom-install").click();
    await page.locator('.extension-detail[data-extension="wecom-local"]').waitFor();
    assert.equal((await extension("wecom-local")).installed, true);
    assert.equal(await page.locator("#extension-install-status").count(), 0);
    assert.equal((await state()).extensions.filter((x) => x.id === "wecom-local").length, 1);
    assert.equal((await extension("wecom-local")).name, "企业微信");
    for (const selector of ["#extension-wecom-local", "#breadcrumb .ext-crumb-cur", ".xd-page-title"]) {
      assert.equal((await page.locator(selector).innerText()).trim(), "企业微信");
    }
    const scriptMarkers = (id) => execFileSync("find", [installedPath(id), "-name", "INSTALL_SCRIPT_RAN", "-o", "-name", "PREPARE_SCRIPT_RAN"], { encoding: "utf8" })
      .split("\n").filter(Boolean).map(file => path.basename(file)).sort();
    assert.deepEqual(scriptMarkers("wecom-local"), []);
    const catalogFile = path.join(home, "state/channel-catalog.json");
    const readCatalog = () => JSON.parse(fs.readFileSync(catalogFile));
    const local = path.join(root, "企业微信 客户端.tgz");
    fs.copyFileSync(path.join(root, "wecom-local.tgz"), local);
    await rejection(malicious, /声明|安装失败/);
    await install(local, "wecom-local");
    assert.deepEqual(scriptMarkers("wecom-local"), []);
    assert.equal((await extension("wecom-local")).packageOrigin, local);
    assert.equal((await extension("wecom-local")).packageSource, "custom");
    assert.equal(readCatalog().find(x => x.id === "wecom-local").source, local);
    await rpc("UninstallExtension", "wecom-local");
    assert(!fs.existsSync(path.join(home, "plugins/wecom-local")));
    assert(!readCatalog().some(x => x.id === "wecom-local"));
    assert.equal((await extension("wecom-local")).packageOrigin, "@aicat/wecom-local");
    await stop();
    // Recreate an installation from the old downloader with a now-missing temporary tarball.
    const oldDir = installedPath("fixture.source");
    const catalog = readCatalog();
    const legacy = catalog.find(x => x.id === "fixture.source");
    legacy.source = legacy.package;
    legacy.reference = "1.0.0";
    fs.writeFileSync(catalogFile, JSON.stringify(catalog));
    const oldStamp = JSON.parse(fs.readFileSync(currentFile("fixture.source")));
    oldStamp.sourceSHA256 = "a".repeat(64);
    for (const file of [currentFile("fixture.source"), path.join(oldDir, "installation.json")])
      fs.writeFileSync(file, JSON.stringify(oldStamp));
    fs.writeFileSync(path.join(oldDir, "package.json"), JSON.stringify({ dependencies: { [legacy.package]: "file:/removed/package.tgz" } }));
    await start();
    await rpc("UpdateExtension", "fixture.source");
    assert.equal((await extension("fixture.source")).installedVersion, "1.0.0");
    const migrated = JSON.parse(fs.readFileSync(catalogFile)).find(x => x.id === "fixture.source");
    assert.equal(migrated.source, "@fixture/source-channel@1.0.0");
    assert(!migrated.reference);
    const migratedDir = installedPath("fixture.source");
    await rpc("UpdateExtension", "fixture.source");
    assert.equal(installedPath("fixture.source"), migratedDir);
    checks.push("旧版的独立版本字段与临时安装包记录迁移为 Bun 依赖，后续检查不重装");
    assert.equal((await extension("wecom-local")).packageOrigin, "@aicat/wecom-local");
    fs.renameSync(local, local + ".bak");
    recommendedAvailable = true;
    await rpc("InstallExtension", "wecom-local");
    assert.equal((await extension("wecom-local")).installedVersion, "0.2.0");
    assert(!readCatalog().some(x => x.id === "wecom-local"));
    assert.equal((await state()).extensions.filter((x) => x.id === "wecom-local").length, 1);
    assert.equal(fs.statSync(catalogFile).mode & 0o777, 0o600);
    await rpc("UninstallExtension", "fixture.archive");
    assert.equal(await extension("fixture.archive"), undefined);
    assert(!readCatalog().some(x => x.id === "fixture.archive"));
    await rpc("InstallExtensionSource", { source: signed });
    checks.push("卸载清除安装包和来源，重启后从推荐源重装，纯自定义扩展可重新添加");

    for (const id of ["fixture.source", "fixture.directory", "fixture.git", "fixture.archive", "fixture.slow"])
      assert.deepEqual(scriptMarkers(id), []);
    assert.deepEqual(scriptMarkers("wecom-local"), ["INSTALL_SCRIPT_RAN"]);
    assert(requests.every((r) => !r.authorization && !r.cookie && !r.referer?.includes("fixture-signed-secret")));
    const appLog = fs.readFileSync(path.join(root, "app.log"), "utf8");
    assert(!appLog.includes("fixture-signed-secret"));
    assert(!appLog.includes("DATA RACE"));
    checks.push("只有直接从 npm 安装的 @aicat 包执行 postinstall，同名下载包和本地包跳过脚本，日志不泄露签名参数");

    await rpc("SetPreferences", { language: "en", theme: "dark" });
    await page.setViewportSize({ width: 860, height: 800 });
    await openSource("--global");
    await page.locator("#custom-install").click();
    await wait(async () => /valid install source/.test(await page.locator("#custom-install-error").innerText()), 25000);
    await openSource("https://github.com/fixture/channel");
    assert.equal(await page.locator("#breadcrumb .ext-crumb-cur").innerText(), "Custom install");
    assert.equal(await page.locator("#channel-package-form input").count(), 1);
    await page.screenshot({ path: path.join(root, "source-en-dark-860.png") });
    const width = await page.locator("#custom-source").boundingBox();
    const installButton = await page.locator("#custom-install").boundingBox();
    assert(installButton.x + installButton.width <= 860 && width.width > 150);
    assert.deepEqual(errors, []);
    checks.push("英文深色及 860px 窗口可用，输入与操作不溢出；无浏览器脚本错误");
    return { passed: true, checks };
  } finally {
    gitServer.close();
    server.closeAllConnections();
    await new Promise((r) => server.close(r));
    fs.writeFileSync(path.join(root, "requests.json"), JSON.stringify(requests, null, 2));
  }
}

module.exports = {
  fn: extensionSource,
  opts: { autoLaunch: false, viewport: { width: 1180, height: 800 }, timeout: 25000 },
};
