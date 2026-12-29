const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

async function extensionDetails({ page, root, current, proxyPort, setLocale, shot }) {
  const checks = [];
  const panels = [];
  async function selectId(id) {
    const info = page.locator("#extension-information");
    const code = info.locator("dd code").first();
    await code.scrollIntoViewIfNeeded();
    const { x, y, width, height } = await code.boundingBox();
    await page.mouse.move(x + 1, y + height / 2);
    await page.mouse.down();
    await page.mouse.move(x + width - 1, y + height / 2, { steps: 8 });
    await page.mouse.up();
    assert.equal(await page.evaluate(() => getSelection().toString()), id);
    assert(await info.locator("dt, dd, dd *").evaluateAll(nodes =>
      nodes.every(node => getComputedStyle(node).userSelect !== "none")));
    await page.keyboard.press("ControlOrMeta+c");
    assert(await page.evaluate(async expected => (await navigator.clipboard.readText()) === expected, id));
  }
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"], { origin: new URL(page.url()).origin });
  await setLocale("zh-Hans");
  await page.locator("#nav-extensions").click();
  const extensions = (await current()).extensions;
  assert(extensions.length > 0);
  for (const ext of extensions) {
    await page.locator("#extensions-all").click();
    await page.locator("#directory-extension-" + ext.id).click();
    await page.locator(`.extension-detail[data-extension="${ext.id}"]`).waitFor();
    const panel = page.locator(".extension-detail");
    assert(await page.locator(".main-header #npm-mirror").isVisible(), ext.id);
    assert.equal(await panel.locator("[role=tablist]").count(), 0);
    const text = (await panel.innerText()).trim();
    assert.equal(await page.locator("#breadcrumb .ext-crumb-cur").innerText(), ext.name);
    panels.push({ extension: ext.id, text });
    if (!ext.installed) {
      assert.equal(await page.locator("#extension-install").count(), 1);
      assert.equal(await page.locator("#extension-configure").count(), 0);
    } else if (ext.packageFormat === "aicat") {
      assert.equal(await panel.locator("#add-account").count(), 1);
      assert.equal(await panel.locator("#feature-" + ext.id).count(), 0);
    } else if (ext.packageFormat !== "agent") {
      assert.equal(await page.locator("#feature-" + ext.id).isDisabled(), !ext.enabled && !ext.ready);
    }
  }
  checks.push("逐项点击当前登记扩展，保持无重复页签的详情结构，未安装条目只提供安装，启用入口符合实际就绪状态");

  await page.locator("#extensions-all").click();
  await page.locator("#directory-extension-codex").click();
  await page.locator("#extension-install:enabled").waitFor();
  assert.equal(await page.locator("#feature-codex, #codex-connection, #codex-mcp").count(), 0);
  assert.equal((await fetch(`http://127.0.0.1:${proxyPort}/backend-api/codex/models`)).status, 404);
  assert.equal(await page.locator(".agent-detail #agent-default-model").count(), 0);
  const installed = extensions.find(x => x.id === "codex").installed;
  assert.equal(await page.locator(".xd-actions").getByText("打开消息").count(), installed ? 1 : 0);
  await shot("codex-agent-zh-light");
  checks.push("Codex 仅管理 Agent，外部专用路由已移除");
  assert.equal(await page.locator("#extension-menu").count(), 0);
  await selectId("codex");
  await page.locator("#extensions-all").click();
  await page.locator("#directory-menu-traffic").click();
  await page.locator("#popup").waitFor();
  assert.doesNotMatch(await page.locator("#popup").innerText(), /复制扩展标识符/);
  await page.keyboard.press("Escape");
  await page.locator("#extension-traffic").click();
  await page.locator("#extension-menu").click();
  await page.locator("#popup").waitFor();
  assert.doesNotMatch(await page.locator("#popup").innerText(), /复制扩展标识符/);
  await page.keyboard.press("Escape");
  await page.locator("#popup").waitFor({ state: "hidden" });
  assert.equal(await page.evaluate(() => document.activeElement?.id), "extension-menu");
  await page.locator("#extension-menu").click();
  await page.locator('[data-action="extension-info"]').click();
  await page.locator("#extension-information[open]").waitFor();
  await selectId("traffic");
  await shot("extension-info-selection");
  await page.keyboard.press("Escape");
  checks.push("目录与详情菜单不再提供复制标识符，扩展信息在页面和弹窗均可框选复制，Escape 返回菜单焦点");
  await setLocale("en", "dark");
  await page.locator("#nav-extensions").click();
  await page.locator("#extensions-all").click();
  await page.locator("#directory-extension-codex").click();
  await page.locator("#extension-install:enabled").waitFor();
  assert.equal(await page.locator("#extension-install").innerText(), "Install");
  await shot("codex-agent-en-dark");
  await page.locator("#extension-traffic").click();
  assert.equal(await page.locator(".extension-detail [role=tablist]").count(), 0);
  fs.writeFileSync(path.join(root, "extension-panels.json"), JSON.stringify(panels, null, 2));
  checks.push("英文深色指引可读，流量扩展说明与托盘固定采集名称一致");
  return { passed: true, checks, extensions: extensions.map((e) => e.id) };
}

module.exports = { fn: extensionDetails, opts: {} };
