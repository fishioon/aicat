const assert = require("node:assert/strict");
const path = require("node:path");
const { run } = require("./traffic-default.cjs");

async function verify({ page, root }) {
  const checks = [];
  async function check(selector, role) {
    const button = page.locator(selector);
    await button.waitFor();
    const style = await button.evaluate((el) => {
      const css = getComputedStyle(el);
      return {
        fill: css.backgroundColor,
        ink: css.color,
        weight: css.fontWeight,
        border: css.borderTopColor,
        borderWidth: css.borderTopWidth,
        danger: el.classList.contains("danger"),
      };
    });
    assert.equal(style.danger, role === "danger", selector);
    assert.equal(style.fill === "rgb(0, 187, 167)", role === "primary", selector);
    if (role === "primary") {
      assert.equal(style.ink, "rgb(17, 24, 39)", selector);
      assert.equal(style.weight, "500", selector);
      assert.ok(style.borderWidth === "0px" || style.border === "rgba(0, 0, 0, 0)", selector);
    }
    checks.push([selector, role]);
  }
  for (const theme of ["light", "dark"]) {
    await page.locator("#nav-settings").click();
    await page.locator("#settings-general").click();
    await page.locator("#preference-theme-" + theme).click();
    await page.waitForFunction((t) => document.documentElement.dataset.theme === t, theme);
    await page.locator("#nav-traffic").click();
    await check("#recording", "neutral");
    await check("#list-empty button", "primary");
    await page.screenshot({ path: path.join(root, "traffic-" + theme + ".png") });
    await page.locator("#nav-messages").click();
    await check("#room-add-channel", "neutral");
    await check("#room-empty-add-channel", "primary");
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-codex").click();
    await check("#feature-codex", "neutral");
    await page.locator("#feature-codex").click();
    await check("#dialog footer button:first-child", "neutral");
    await check("#dialog footer button:last-child", "primary");
    await page.locator("#dialog footer button:first-child").click();
    await page.locator("#nav-settings").click();
    await page.locator("#settings-proxy").click();
    await check("#certificate-install", "neutral");
    await page.locator("#certificate-details summary").click();
    await page.locator("#certificate-delete").click();
    await check("#dialog footer button:first-child", "neutral");
    await check("#dialog footer button:last-child", "danger");
    await page.screenshot({ path: path.join(root, "delete-confirm-" + theme + ".png") });
    await page.locator("#dialog footer button:first-child").click();
  }
  return { checks };
}

run({ verify, scenario: "button-roles" }).catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
