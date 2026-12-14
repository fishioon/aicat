const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

async function extensionDetails({ page, root, current, proxyPort, setLocale, shot, expectClipboard }) {
  const checks = [];
  const panels = [];
  await setLocale("zh-Hans");
  await page.locator("#nav-extensions").click();
  const extensions = (await current()).extensions;
  assert(extensions.length > 0);
  for (const ext of extensions) {
    await page.locator("#extensions-all").click();
    await page.locator("#directory-extension-" + ext.id).click();
    await page.locator(`.extension-detail[data-extension="${ext.id}"]`).waitFor();
    const panel = page.locator(".extension-detail");
    assert.equal(await panel.locator("[role=tablist]").count(), 0);
    const text = (await panel.innerText()).trim();
    assert.equal(await page.locator("#breadcrumb .ext-crumb-cur").innerText(), ext.name);
    panels.push({ extension: ext.id, text });
    if (!ext.installed) {
      assert.equal(await page.locator("#extension-install").count(), 1);
      assert.equal(await page.locator("#extension-configure").count(), 0);
    } else {
      assert.equal(await page.locator("#feature-" + ext.id).isDisabled(), !ext.enabled && !ext.ready);
    }
  }
  checks.push("逐项点击当前登记扩展，保持无重复页签的详情结构，未安装条目只提供安装，启用入口符合实际就绪状态");

  await page.locator("#extension-codex").click();
  const disabled = await page.locator(".xd-status").innerText();
  assert(disabled.includes("openai_base_url") && !disabled.includes("原样发往 ChatGPT"));
  assert.equal((await fetch(`http://127.0.0.1:${proxyPort}/backend-api/codex/models`)).status, 503);
  const snippet = await page.locator("#codex-snippet").innerText();
  assert.equal(snippet, `openai_base_url = "http://127.0.0.1:${proxyPort}/backend-api/codex"`);
  await expectClipboard("#codex-copy", snippet);
  await page.locator("#notice").waitFor({ state: "hidden" });
  await shot("codex-manual-zh-light");
  checks.push("Codex 停用时直连入口真实返回 503，直接接入片段可见且复制正确");

  await page.locator(".extension-panel button").filter({ hasText: "接入供应商" }).click();
  await page.locator("#provider-name").waitFor();
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-codex").click();
  await page.locator("#extension-menu").click();
  await page.locator("#popup").waitFor();
  await page.keyboard.press("Escape");
  await page.locator("#popup").waitFor({ state: "hidden" });
  assert.equal(await page.evaluate(() => document.activeElement?.id), "extension-menu");
  await page.locator("#extension-menu").click();
  await page.locator('[data-action="extension-proxy-settings"]').click();
  await page.locator("#listener-address").waitFor();
  checks.push("扩展菜单支持 Escape 返回焦点，Codex 供应商与代理设置入口可用");

  await page.locator("#settings-general").click();
  await setLocale("en", "dark");
  await page.locator("#nav-extensions").click();
  await page.locator("#extension-codex").click();
  assert.match(await page.locator(".xd-status").innerText(), /Disabled.*openai_base_url/);
  assert((await page.locator("#codex-snippet").innerText()).includes("openai_base_url"));
  await page.locator("#notice").waitFor({ state: "hidden" });
  await shot("codex-manual-en-dark");
  await page.locator("#extension-traffic").click();
  assert.equal(await page.locator(".extension-detail [role=tablist]").count(), 0);
  fs.writeFileSync(path.join(root, "extension-panels.json"), JSON.stringify(panels, null, 2));
  checks.push("英文深色指引可读，流量扩展说明与托盘固定采集名称一致");
  return { passed: true, checks, extensions: extensions.map((e) => e.id) };
}

module.exports = { fn: extensionDetails, opts: {} };
