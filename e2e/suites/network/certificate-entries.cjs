const assert = require("node:assert/strict");
const { X509Certificate } = require("node:crypto");
const fs = require("node:fs");
const https = require("node:https");
const path = require("node:path");
const { tlsConnectProbe } = require("../../lib/mocks.cjs");
const { writeCertificate, dialogBtn } = require("./_helpers.cjs");

async function certificateEntries({ page, root, home, current, wait, fixture, stop, launch, proxyPort, api, settled, setLocale, shot }) {
  const checks = [];
  const upstreamCert = writeCertificate(root, path.join(root, "upstream-ca"));
  const upstreamRaw = new X509Certificate(upstreamCert.cert).raw;
  const server = https.createServer(upstreamCert, (req, res) => {
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ path: req.url }));
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  const port = server.address().port;
  const savedEnv = {
    AICAT_E2E_ROOT: process.env.AICAT_E2E_ROOT,
    GODEBUG: process.env.GODEBUG,
    AICAT_E2E_MODELS_DEV: process.env.AICAT_E2E_MODELS_DEV,
  };
  process.env.AICAT_E2E_ROOT = upstreamCert.path;
  process.env.GODEBUG = "x509usefallbackroots=1";
  process.env.AICAT_E2E_MODELS_DEV = `https://localhost:${port}/catalog`;

  const probe = async (hostname, label, decrypted = false, inspect = false) => {
    const ca = inspect
      ? undefined
      : decrypted
        ? fs.readFileSync(path.join(home, "ca", "mitmproxy-ca-cert.pem"))
        : upstreamCert.cert;
    const { cert, response } = await tlsConnectProbe(proxyPort, hostname, port, { ca, requestPath: "/" + label });
    assert.match(response, /HTTP\/1\.1 200/);
    assert(response.includes("/" + label));
    assert.equal(
      cert.raw.equals(upstreamRaw),
      !decrypted,
      inspect ? "expired root must leave TLS untouched" : "TLS identity must match the configured policy",
    );
  };
  const capture = async () => {
    await page.locator("#nav-traffic").click();
    if (!(await current()).recording) { await page.locator("#recording").click(); await settled(); }
  };
  const settings = async () => { await page.locator("#nav-settings").click(); await page.locator("#settings-proxy").click(); };
  const enableCodex = async (title) => {
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-codex").click();
    await page.locator("#feature-codex").click();
    await page.locator("#dialog").getByRole("heading", { name: title, exact: true }).waitFor();
    assert.equal(await dialogBtn(page, "安装证书").count(), 0);
    assert(!(await current()).extensions.find((i) => i.id === "codex").enabled);
  };
  const backToTunnel = async (id) => {
    await page.locator("#nav-traffic").click();
    await page.locator(`.traffic-row[data-id="${id}"]`).click();
    await page.locator("#tunnel-detail").waitFor();
  };
  const confirm = async () => { await dialogBtn(page, "确定").click(); await settled(); };

  try {
    await setLocale("zh-Hans");
    await stop();
    writeCertificate(root, path.join(home, "ca"), true);
    await launch();
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-traffic").click();
    await page.locator("#decryption-domain-input").fill("localhost");
    await page.locator("#add-decryption-domain").click();
    await page.locator('[id="remove-decryption-localhost"]').waitFor();
    await capture();
    await probe("localhost", "expired-root", false, true);
    await probe("localhost", "expired-root-verified");
    await wait(async () => (await api()).some((r) => r.tunnel && r.url.includes(`localhost:${port}`)));
    const tunnel = (await api()).find((r) => r.tunnel && r.url.includes(`localhost:${port}`));

    await enableCodex("根证书已过期");
    await dialogBtn(page, "代理设置").click();
    await page.locator("#certificate-replace").waitFor();
    await page.locator("#history-back").click();
    await page.locator('#extension-codex[aria-current="true"]').waitFor();
    await backToTunnel(tunnel.id);
    await page.locator("#repair-certificate").click();
    await page.locator("#dialog").getByRole("heading", { name: "根证书已过期", exact: true }).waitFor();
    assert.equal(await dialogBtn(page, "客户端已单独信任").count(), 0);
    await shot("expired-tunnel-recovery");
    await dialogBtn(page, "代理设置").click();
    await page.locator("#certificate-replace").click();
    await confirm();
    assert((await current()).certificate.trusted);
    await page.locator("#history-back").click();
    await page.locator(`.traffic-row[data-id="${tunnel.id}"][aria-selected="true"]`).waitFor();
    await page.locator("#decryption-covered").waitFor();
    assert.equal(await page.locator("#repair-certificate").count(), 0);
    assert.deepEqual((await current()).domains, ["localhost"]);
    await probe("localhost", "after-replacement", true);
    assert((await api()).find((r) => r.id === tunnel.id).tunnel);
    checks.push("过期 CA 不再签发，新连接透传真实上游；扩展和历史 CONNECT 均引导到更换入口，返回后目标与历史保留，新的 TLS 请求可真实解密");

    await settings();
    await page.locator("#certificate-details > summary").click();
    fixture({ failRemove: true });
    await page.locator("#certificate-delete").click();
    await confirm();
    assert((await current()).certificate.pendingDeletion);
    await capture();
    await probe("localhost", "pending-root");
    await enableCodex("根证书删除未完成");
    await dialogBtn(page, "取消").click();
    await backToTunnel(tunnel.id);
    await page.locator("#repair-certificate").click();
    await page.locator("#dialog").getByRole("heading", { name: "根证书删除未完成", exact: true }).waitFor();
    await dialogBtn(page, "代理设置").click();
    fixture({ failRemove: false });
    await page.locator("#certificate-delete").click();
    await confirm();
    assert(!(await current()).certificate.exists);
    await page.locator("#history-back").click();
    await page.locator("#repair-certificate").click();
    await dialogBtn(page, "安装证书").waitFor();
    assert.equal(await dialogBtn(page, "客户端已单独信任").count(), 0);
    await dialogBtn(page, "安装证书").click();
    await settled();
    assert((await current()).certificate.trusted);
    assert.deepEqual((await current()).domains, ["localhost"]);
    await probe("localhost", "after-deletion-recovery", true);
    checks.push("删除未完成时两个入口均拒绝无效安装/单独信任操作，处理后缺失身份可从原域名直接重建安装并恢复解密");

    await settings();
    await page.locator("#certificate-details > summary").click();
    fixture({ trusted: false });
    await page.locator("#certificate-recheck").click();
    await settled();
    await capture();
    await probe("a.localhost", "target-before-install");
    await wait(async () => (await api()).some((r) => r.tunnel && r.url.includes(`a.localhost:${port}`)));
    const target = (await api()).find((r) => r.tunnel && r.url.includes(`a.localhost:${port}`));
    await backToTunnel(target.id);
    await page.locator("#enable-decryption").click();
    let releaseInstall;
    await page.route("**/rpc", async (route) => {
      if (route.request().postDataJSON().method !== "Desktop.InstallCertificate") return route.continue();
      const response = await route.fetch();
      await new Promise((r) => (releaseInstall = r));
      await route.fulfill({ response });
    });
    await dialogBtn(page, "安装证书").click();
    await wait(() => releaseInstall);
    const firstId = Math.min(...(await api()).map((r) => r.id));
    await page.locator("#rows-viewport").focus();
    await page.keyboard.press("Home");
    await page.locator(`.traffic-row[data-id="${firstId}"][aria-selected="true"]`).waitFor();
    releaseInstall();
    await wait(async () => (await current()).domains.includes("a.localhost"));
    await settled();
    assert((await current()).certificate.trusted);
    await probe("a.localhost", "target-after-install", true);
    checks.push("安装期间切换到另一历史请求，完成后仍只启用原目标域名");

    await page.locator("#nav-extensions").click();
    await page.locator("#extension-traffic").click();
    await page.locator('[id="remove-decryption-a.localhost"]').click();
    await settled();
    await page.locator('[id="remove-decryption-localhost"]').click();
    await settled();
    await page.locator("#decryption-domain-input").fill("*.localhost");
    await page.locator("#add-decryption-domain").click();
    await page.locator('[id="remove-decryption-*.localhost"]').waitFor();
    await probe("a.localhost", "wildcard-one", true);
    await probe("a.b.localhost", "wildcard-two", true);
    await probe("localhost", "wildcard-excludes-base");
    await page.locator('[id="remove-decryption-*.localhost"]').click();
    await settled();
    await probe("a.localhost", "wildcard-removed");
    assert.deepEqual((await current()).domains, []);
    checks.push("实际 TLS 验证通配条目覆盖一层和多层子域、不含根域，移除后新连接恢复直通");

    await page.locator("#nav-settings").click();
    await page.locator("#settings-general").click();
    await setLocale("en", "dark");
    await page.locator("#settings-proxy").click();
    await page.locator("#certificate-details > summary").click();
    fixture({ failRemove: true });
    await page.locator("#certificate-delete").click();
    await dialogBtn(page, "Confirm").click();
    await settled();
    assert((await current()).certificate.pendingDeletion);
    await backToTunnel(tunnel.id);
    await page.locator("#enable-decryption").click();
    await page.locator("#dialog").getByRole("heading", { name: "Root certificate deletion incomplete", exact: true }).waitFor();
    await dialogBtn(page, "Proxy settings").waitFor();
    await shot("pending-recovery-en-dark");
    checks.push("英文深色下异常证书提示和恢复入口可用");
    fs.writeFileSync(path.join(root, "checks.json"), JSON.stringify(checks, null, 2));
    return { passed: true, checks };
  } finally {
    await new Promise((r) => server.close(r));
    for (const [k, v] of Object.entries(savedEnv)) {
      if (v === undefined) delete process.env[k];
      else process.env[k] = v;
    }
  }
}

module.exports = { fn: certificateEntries, opts: {} };
