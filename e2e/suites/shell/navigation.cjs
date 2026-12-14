const assert = require("node:assert/strict");
const { runE2E, setLocale } = require("../../lib/harness.cjs");

module.exports = () => runE2E({ scenario: "navigation" }, async ({ page, wait, current, stop, launch, shot, check }) => {
    const expectNav = async (enabled = true) => {
      assert.deepEqual(
        await page.locator("#navigation button").evaluateAll((bs) => bs.map((b) => b.id)),
        ["nav-overview", "nav-messages", ...(enabled ? ["nav-traffic"] : []), "nav-extensions", "nav-settings"],
      );
      assert.equal(await page.locator("#nav-more, #more-pop, [data-action=pin-navigation]").count(), 0);
    };
    const toggleTraffic = async (enabled) => {
      await page.locator("#nav-extensions").click();
      await page.locator("#extension-traffic").click();
      await page.locator("#feature-traffic").click();
      await wait(async () => (await current()).trafficEnabled === enabled);
      await wait(async () => (await page.locator("#nav-traffic").count()) === (enabled ? 1 : 0));
      await expectNav(enabled);
    };
    await expectNav();
    for (const [id, target] of [["overview", "#overview"], ["messages", "#module-sidebar"], ["traffic", "#rows-viewport"], ["extensions", "#extension-traffic"], ["settings", "#settings-general"]]) {
      await page.locator("#nav-" + id).click(); await page.locator(target).waitFor();
      assert.equal(await page.locator("#nav-" + id).getAttribute("aria-current"), "page");
      assert.equal(await page.locator('#navigation [aria-current="page"]').count(), 1);
      await expectNav();
    }
    check("Default navigation opens each page with single current entry");

    await page.locator("#nav-messages").click();
    await page.locator("#nav-traffic").click();
    await toggleTraffic(false);
    for (let step = 0; step < 4; step++) {
      await page.locator("#history-back").click(); await expectNav(false);
      if (await page.locator('#nav-messages[aria-current="page"]').count()) break;
    }
    await page.locator('#nav-messages[aria-current="page"]').waitFor();
    await stop(); await launch();
    assert.equal((await current()).trafficEnabled, false);
    await expectNav(false); await shot("traffic-disabled");
    await toggleTraffic(true);
    await stop(); await launch();
    await expectNav();
    check("Disabling/enabling traffic updates history and persists across restart");

    for (const theme of ["light", "dark"]) {
      await setLocale(page, null, theme);
      for (const width of [1180, 860]) {
        await page.setViewportSize({ width, height: 820 });
        await page.locator("#nav-traffic").click(); await expectNav();
        await shot(`navigation-${theme}-${width}`);
      }
    }
    await setLocale(page, "en");
    await page.locator("#nav-traffic").click();
    assert.equal(await page.locator("#nav-traffic").getAttribute("aria-label"), "Traffic");
    await expectNav(); await shot("navigation-en");
    check("Navigation entries remain available in light/dark, 1180/860 and English");
  });
