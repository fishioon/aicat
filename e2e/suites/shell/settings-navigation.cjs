const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { runE2E, setLocale } = require("../../lib/harness.cjs");
const { createRegistry } = require("../../fixtures/channel-registry.cjs");

module.exports = () => runE2E({
    scenario: "settings-navigation",
    config: "",
    viewport: { width: 1180, height: 820 },
    timeout: 25000,
  }, async ({ page, root, home, rpc, shot, check, wait }) => {
    const registry = await createRegistry(root, {
      name: "@fixture/navigation", version: "1.0.0", type: "module",
      aicat: {
        api: 4,username:"local", id: "fixture-navigation", channel_id: "fixture-navigation", entry: "index.mjs",
        fields: [
          { key: "accountId", label: "账号", type: "string", required: true },
          { key: "dataDir", label: "目录", type: "directory", required: true },
          { key: "key", label: "密钥", type: "secret", required: true },
        ],
        room: { trigger: { chat: { enabled: true } } },
      },
    }, "import {fixtureChannel} from './channel-control.cjs';fixtureChannel()",{control:true});
    try {
      await rpc("InstallChannelPackage", {
        id: "fixture-navigation", name: "验收渠道", summary: "导航协议夹具",
        package: "@fixture/navigation", version: "1.0.0", format: "aicat", registry: registry.url, publisher: "fixture",
      });
      const {id:key}=await rpc("ConfigureMessageChannel", "fixture-navigation", {
        accountId: "", secret: "", values: { accountId: "navigation-fixture", dataDir: "/tmp/aicat-navigation-fixture", key: "fixture-key" },
      });
      page.setDefaultTimeout(15000);
      let expectedDataDir = "/tmp/aicat-navigation-fixture";
      const openNative = async () => {
        await page.locator("#native-channel-settings #channel-dataDir").waitFor();
        await page.waitForFunction((dir) => document.getElementById("channel-dataDir")?.value === dir, expectedDataDir);
      };
      await page.locator("#nav-settings").click();
      await page.locator("#settings-general[aria-current=true]").waitFor();
      await page.locator("#npm-registry-npm[aria-checked=true]").waitFor();
      await page.getByText("https://registry.npmjs.org", {exact: false}).waitFor();
      await page.locator("#npm-registry-npm").press("ArrowRight");
      await page.locator("#npm-registry-npmmirror[aria-checked=true]").waitFor();
      await page.getByText("https://registry.npmmirror.com", {exact: false}).waitFor();
      await shot("npm-mirror");
      await page.locator("#nav-extensions").click();
      await page.locator(".main-header #npm-mirror[aria-checked=true]").waitFor();
      await page.locator("#directory-extension-wecom-local").click();
      await page.locator("#npm-mirror[aria-checked=true]").click();
      await page.locator("#npm-mirror[aria-checked=false]").waitFor();
      await page.locator("#extension-back-directory").click();
      await page.locator("#directory-extension-codex").click();
      await page.locator("#npm-mirror[aria-checked=false]").waitFor();
      await page.locator("#nav-settings").click();
      await page.locator("#npm-registry-npm[aria-checked=true]").waitFor();
      await page.locator("#settings-proxy").click();
      await page.locator("#listener-port").waitFor();
      assert.equal(await page.locator("#module-sidebar .side-item").count(), 3);
      await page.locator("#settings-mcp").click();
      await page.locator("#mcp-services").waitFor();
      assert.equal(await page.locator("#nav-settings").getAttribute("aria-current"), "page");
      assert.equal(await page.locator("#settings-extensions").count(), 0);
      await page.locator("#nav-extensions").click();
      await page.locator("#directory-extension-wecom-local").click();
      await page.locator("#extension-install").waitFor();
      assert.equal(await page.locator("#extension-settings-page").count(), 0);
      await page.locator("#extension-fixture-navigation").click();
      await page.locator('#extension-settings-page[data-extension="'+key+'"]').waitFor();
      await page.locator("#native-channel-settings").waitFor();
      await openNative();
      assert.equal(await page.locator("#native-channel-settings details").count(), 0);
      assert.equal(await page.locator("#nav-extensions").getAttribute("aria-current"), "page");
      assert.equal(await page.locator("#nav-settings").getAttribute("aria-current"), null);
      assert.equal(await page.locator("#breadcrumb .ext-crumb-cur").innerText(), "验收渠道");
      assert.equal(await page.locator('#module-sidebar [aria-current="true"]').count(), 1);
      await page.locator("#channel-accountId").fill("navigation-fixture");
      await page.locator("#channel-dataDir").fill("/tmp/aicat-config-navigation");
      await page.locator("#channel-key").fill("fixture-key");
      await page.getByRole("button", { name: "保存账号设置", exact: true }).click();
      await wait(() => fs.readFileSync(path.join(home, "aicat.yaml"), "utf8").includes("/tmp/aicat-config-navigation"));
      expectedDataDir = "/tmp/aicat-config-navigation";
      check("Settings only contains General and Proxy; installed extension saves form in place");

      await page.locator("#extension-menu").click();
      assert(await page.locator('[data-action="extension-menu-uninstall"]').isEnabled());
      assert.equal(await page.locator("#popup").getByRole("menuitem", { name: "诊断" }).count(), 0);
      await page.keyboard.press("Escape");
      await page.locator("#extensions-all").click();
      await page.locator("#directory-extension-codex").click();
      assert.equal(await page.locator("#extension-settings-page").count(), 0);
      await page.locator("#history-back").click();
      await page.locator("#extension-search").waitFor();
      await page.locator("#history-back").click(); await openNative();
      assert.equal(await page.locator("#channel-accountId").inputValue(), "navigation-fixture");
      await page.locator("#nav-settings").click(); await page.locator("#settings-general[aria-current=true]").waitFor();
      await page.locator("#history-back").click(); await openNative();
      await page.locator("#history-forward").click(); await page.locator("#settings-general[aria-current=true]").waitFor();
      await page.locator("#history-back").click(); await openNative();
      check("Switching extensions and opening settings preserves navigation history");

      for (const theme of ["light", "dark"]) {
        if (theme === "dark") { await setLocale(page, null, "dark"); await page.locator("#history-back").click(); }
        for (const width of [1180, 860]) {
          await page.setViewportSize({ width, height: 820 });
          await openNative();
          const input = await page.locator("#channel-dataDir").boundingBox();
          const panel = await page.locator("#extension-settings-page").boundingBox();
          assert(input.width >= 200 && input.x + input.width <= panel.x + panel.width + 1);
          await shot(`settings-${theme}-${width}`);
          assert(await page.locator("#extension-fixture-navigation").isVisible());
        }
      }
      check("Light and dark screenshots at 1180 and 860 pixels");

      const expectSidebar = async (sel) => {
        const side = page.locator(sel);
        await side.waitFor({ state: "visible" });
        assert.equal(await page.locator("#sidebar-toggle").getAttribute("aria-controls"), sel.slice(1));
        assert.equal(await page.locator("#sidebar-toggle").getAttribute("aria-expanded"), "true");
      };
      for (const theme of ["light", "dark"]) {
        if ((await page.locator("html").getAttribute("data-theme")) !== theme) await setLocale(page, null, theme);
        for (const width of [1180, 860]) {
          await page.setViewportSize({ width, height: 820 });
          await page.locator("#nav-traffic").click(); await expectSidebar("#traffic-sidebar");
          const before = await page.locator("#traffic-page").boundingBox();
          await page.locator("#sidebar-toggle").click();
          assert(!(await page.locator("#traffic-sidebar").isVisible()));
          assert.equal(await page.locator("#sidebar-toggle").getAttribute("aria-expanded"), "false");
          const after = await page.locator("#traffic-page").boundingBox();
          assert.equal(after.x, 52); assert.equal(after.width - before.width, 238);
          await shot(`traffic-collapsed-${theme}-${width}`);
          await page.locator("#sidebar-toggle").press("Enter"); await expectSidebar("#traffic-sidebar");
          await page.locator("#nav-extensions").click();
          await page.locator("#extension-fixture-navigation").click();
          await expectSidebar("#module-sidebar"); await openNative();
          const draft = "/tmp/sidebar-draft-" + width;
          await page.locator("#channel-accountId").fill(draft);
          await page.locator("#sidebar-toggle").click();
          assert(!(await page.locator("#module-sidebar").isVisible()));
          assert.equal(await page.locator("#channel-accountId").inputValue(), draft);
          await page.locator("#sidebar-toggle").press("Space"); await expectSidebar("#module-sidebar");
          assert.equal(await page.locator("#channel-accountId").inputValue(), draft);
          await shot(`extensions-sidebar-${theme}-${width}`);
          await page.locator("#sidebar-toggle").click();
          await page.locator("#nav-settings").click();
          assert(!(await page.locator("#module-sidebar").isVisible()));
          assert.equal(await page.locator("#sidebar-toggle").getAttribute("aria-expanded"), "false");
          await page.locator("#history-back").click(); await page.locator("#native-channel-settings").waitFor();
          assert(!(await page.locator("#module-sidebar").isVisible()));
          await page.locator("#history-forward").click();
          await page.locator("#sidebar-toggle").click(); await expectSidebar("#module-sidebar");
          await page.locator("#settings-proxy").click(); await expectSidebar("#module-sidebar");
          await shot(`proxy-sidebar-${theme}-${width}`);
          assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
        }
      }
      await page.locator("#nav-overview").click(); await expectSidebar("#module-sidebar");
      await page.locator("#connect-provider").click(); await page.locator("#provider").waitFor(); await expectSidebar("#module-sidebar");
      await setLocale(page, "en");
      assert.equal(await page.locator("#sidebar-toggle").getAttribute("aria-label"), "Hide sidebar");
      await page.locator("#sidebar-toggle").click();
      assert.equal(await page.locator("#sidebar-toggle").getAttribute("aria-label"), "Show sidebar");
      await shot("sidebar-en-collapsed");
      await page.locator("#sidebar-toggle").click(); await expectSidebar("#module-sidebar");
      check("Sidebar state survives navigation and history, preserving drafts and English labels");
    } finally {
      await registry.close();
    }
  });
