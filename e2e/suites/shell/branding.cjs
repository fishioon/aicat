const assert = require("node:assert/strict");
const { runE2E, setLocale } = require("../../lib/harness.cjs");

module.exports = () => runE2E({ scenario: "branding", config: "", viewport: { width: 1180, height: 820 } }, async ({ page, shot, check }) => {
    page.setDefaultTimeout(15000);
    const forbidden = ["你的通用 AI 连接工具", "模块化设计，可扩展、可组合。", "灵感源自 netcat。", "Your General-Purpose AI Connector", "Modular by design. Extensible and composable.", "Inspired by netcat."];
    for (const [language, theme, width] of [["zh-Hans", "light", 1180], ["en", "dark", 860]]) {
      await page.setViewportSize({ width, height: 820 });
      await setLocale(page, language, theme);
      for (const route of ["overview", "settings"]) {
        await page.locator("#nav-" + route).click();
        await page.locator(route === "overview" ? "#gateway-state" : "#preference-language-" + language).waitFor();
        assert.equal(await page.locator(".app-brand, [data-brand]").count(), 0);
        const content = await page.locator("main").innerText();
        for (const txt of forbidden) assert(!content.includes(txt), `${route}: unexpected brand text ${txt}`);
        await shot(`${route}-${language}-${theme}-${width}`);
        check(`${route}-${language}-${theme}-${width}`);
      }
    }
  });
