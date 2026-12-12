const { runPreview } = require("./preview.cjs");
const { setTheme } = require("./fixtures/appearance.cjs");
const path = require("node:path");
const assert = require("node:assert/strict");

runPreview(
  {
    files: [
      "README.md",
      "README_CN.md",
      "ui/src/components/OverviewPage.vue",
      "ui/src/components/SettingsPage.vue",
      "ui/src/translations.json",
      "ui/src/app.css",
    ],
  },
  async ({ browser, url, root, report }) => {
    const page = await browser.newPage({
      viewport: { width: 1180, height: 820 },
    });
    page.on("pageerror", (error) => report.errors.push(error.message));
    await page.goto(url);
    await page.locator("#overview").waitFor();
    page.setDefaultTimeout(15000);
    for (const [language, theme, width] of [
      ["zh-Hans", "light", 1180],
      ["en", "dark", 860],
    ]) {
      await page.setViewportSize({ width, height: 820 });
      await page.locator("#nav-settings").click();
      await page.locator("#preference-language-" + language).click();
      await page.waitForFunction(
        (value) => document.documentElement.lang === value,
        language,
      );
      if ((await page.locator("html").getAttribute("data-theme")) !== theme)
        await setTheme(page, theme);
      for (const route of ["overview", "settings"]) {
        await page.locator("#nav-" + route).click();
        await page.locator(route === "overview" ? "#gateway-state" : "#preference-language-" + language).waitFor();
        assert.equal(await page.locator(".app-brand, [data-brand]").count(), 0);
        const content = await page.locator("main").innerText();
        for (const text of ["你的通用 AI 连接工具", "模块化设计，可扩展、可组合。", "灵感源自 netcat。", "Your General-Purpose AI Connector", "Modular by design. Extensible and composable.", "Inspired by netcat."])
          assert(!content.includes(text), `${route}: unexpected brand text ${text}`);
        await page.screenshot({
          path: path.join(root, `${route}-${language}-${theme}-${width}.png`),
        });
        report.checks.push({ route, language, theme, width, brandIntroAbsent: true });
      }
    }
  },
).catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
