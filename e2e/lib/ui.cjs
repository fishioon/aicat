const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");

const settled = (page) =>
  page.waitForFunction(() => !document.body.classList.contains("busy"));

async function setLocale(page, lang, theme) {
  await page.locator("#nav-settings").click();
  if (lang) {
    const id = lang === "en" ? "#preference-language-en" : "#preference-language-zh-Hans";
    await page.locator(id).click();
    await page.waitForFunction((l) => document.documentElement.lang === l, lang);
  }
  if (theme) {
    await page.locator(`#preference-theme-${theme}`).click();
    await page.waitForFunction(
      (t) => document.documentElement.dataset.theme === t || t === "system",
      theme,
    );
  }
}

const pbpaste = () => execFileSync("/usr/bin/pbpaste", { encoding: "utf8" });

async function expectClipboard(page, trigger, expected, wait) {
  if (typeof trigger === "string") await page.locator(trigger).click();
  else if (typeof trigger === "function") await trigger();
  else await trigger.click();
  const check = (val) =>
    expected instanceof RegExp ? expected.test(val) : val === expected;
  const matcher = () => {
    const val = pbpaste();
    return check(val) ? val : false;
  };
  if (wait) return wait(matcher);
  const val = pbpaste();
  assert(check(val), `clipboard mismatch: ${JSON.stringify(val)}`);
  return val;
}

async function openRoom(page, roomId) {
  await page.locator("#nav-messages").click();
  await page.locator(`[data-room-id="${roomId}"]`).click();
}

module.exports = { settled, setLocale, pbpaste, expectClipboard, openRoom };
