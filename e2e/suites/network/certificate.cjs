const assert = require("node:assert/strict");
const { X509Certificate } = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const { writeCertificate, dialogBtn } = require("./_helpers.cjs");

async function certificate({ page, root, home, current, fixture, stop, launch, settled, setLocale, shot }) {
  const checks = [];
  const settings = async () => {
    await page.locator("#nav-settings").click();
    await page.locator("#settings-proxy").click();
  };
  const details = async () => {
    const el = page.locator("#certificate-details");
    if ((await el.getAttribute("open")) === null) await el.locator("summary").click();
  };
  const click = async (id) => { await page.locator("#" + id).click(); await settled(); };
  const confirm = async () => { await dialogBtn(page, "确定").click(); await settled(); };

  await setLocale("zh-Hans");
  await page.locator("#settings-proxy").click();
  assert.equal(await page.locator("#certificate-details").getAttribute("open"), null);
  assert(!(await page.locator("#certificate-export").isVisible()));
  const initial = (await current()).certificate.fingerprint;
  for (const [patch, msg] of [
    [{ cancelInstall: true }],
    [{ cancelInstall: false, failInstall: true }],
    [{ failInstall: false, installWithoutTrust: true }, "successful OS call alone is not proof of trust"],
  ]) {
    fixture(patch);
    await click("certificate-install");
    assert(!(await current()).certificate.trusted, msg);
    assert.equal((await current()).certificate.fingerprint, initial);
  }
  fixture({ installWithoutTrust: false });
  await click("certificate-install");
  assert((await current()).certificate.trusted);
  assert.equal((await current()).certificate.fingerprint, initial);
  checks.push("授权取消、失败或未建立信任均不冒充已信任；重试沿用同一证书身份，成功后显示实际信任");

  await details();
  assert((await page.locator(".cert").innerText()).includes(initial));
  fixture({ cancelExport: true });
  await click("certificate-export");
  const exported = path.join(root, "aicat-root-ca.pem");
  assert(!fs.existsSync(exported));
  fixture({ cancelExport: false });
  await click("certificate-export");
  const pem = fs.readFileSync(exported, "utf8");
  assert(!pem.includes("PRIVATE KEY"));
  assert.equal(new X509Certificate(pem).fingerprint256.replace(/:/g, ""), initial);
  await click("certificate-keychain");
  assert(fixture({}).keychainOpened);
  fixture({ trusted: false });
  await click("certificate-recheck");
  assert(!(await current()).certificate.trusted);
  await click("certificate-install");
  assert((await current()).certificate.trusted);
  checks.push("详情默认收起且可展开，导出取消不落盘，实际公开证书指纹正确且不含私钥；钥匙串入口与重新检测有效");

  await details();
  await page.locator("#certificate-delete").click();
  await dialogBtn(page, "取消").click();
  assert.equal((await current()).certificate.fingerprint, initial);
  fixture({ failRemove: true });
  await page.locator("#certificate-delete").click();
  await confirm();
  assert((await current()).certificate.pendingDeletion);
  assert.equal(await page.locator("#certificate-details").count(), 0);
  await shot("deletion-pending");
  await stop();
  await launch();
  assert((await current()).certificate.pendingDeletion);
  await settings();
  fixture({ failRemove: false });
  await page.locator("#certificate-delete").click();
  await confirm();
  assert(!(await current()).certificate.exists);
  assert(!fs.existsSync(path.join(home, "credentials/ca", "mitmproxy-ca.pem")));
  await stop();
  await launch();
  assert(!(await current()).certificate.exists, "restart never silently recreates a deleted identity");
  await settings();
  await click("certificate-install");
  assert((await current()).certificate.trusted);
  assert.notEqual((await current()).certificate.fingerprint, initial);
  checks.push("删除确认可取消，删除失败保留可重试状态并跨重启恢复；完成后不自动重建，主动重装生成新身份");

  await stop();
  writeCertificate(root, path.join(home, "credentials/ca"), true);
  await launch();
  await settings();
  assert((await current()).certificate.expired);
  const expired = (await current()).certificate.fingerprint;
  assert.equal(await page.locator("#certificate-install").count(), 0);
  await page.locator("#certificate-replace").click();
  await dialogBtn(page, "取消").click();
  assert.equal((await current()).certificate.fingerprint, expired);
  fixture({ failInstall: true });
  await page.locator("#certificate-replace").click();
  await confirm();
  assert(!(await current()).certificate.expired);
  assert(!(await current()).certificate.trusted);
  assert(!(await current()).certificate.pendingDeletion);
  const replacement = (await current()).certificate.fingerprint;
  assert.notEqual(replacement, expired);
  fixture({ failInstall: false });
  await click("certificate-install");
  assert((await current()).certificate.trusted);
  assert.equal((await current()).certificate.fingerprint, replacement);
  await shot("expired-certificate-replaced");
  checks.push("真实过期证书有明确更换入口，取消不改变身份；确认后更换身份，安装失败可重试并沿用新身份");

  await page.locator("#settings-general").click();
  await setLocale("en", "dark");
  await page.locator("#settings-proxy").click();
  await details();
  assert.match(await page.locator("#certificate-details > summary").innerText(), /Certificate details/);
  await page.locator("#notice").waitFor({ state: "hidden" });
  await shot("certificate-details-en-dark");
  return { passed: true, checks };
}

module.exports = { fn: certificate, opts: {} };
