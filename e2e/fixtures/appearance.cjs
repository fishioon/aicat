async function setTheme(page, theme, { returnToPage = false } = {}) {
  const settings = page.locator("#preference-theme-" + theme);
  const alreadyInGeneral = await settings.isVisible();
  if (!alreadyInGeneral) await page.locator("#nav-settings").click();
  await settings.click();
  await page.waitForFunction(
    (theme) => document.documentElement.dataset.theme === theme &&
      !document.body.classList.contains("busy"),
    theme,
  );
  if (!alreadyInGeneral && returnToPage)
    await page.locator("#history-back").click();
}

module.exports = { setTheme };
