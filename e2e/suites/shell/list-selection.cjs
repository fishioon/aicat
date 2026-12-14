const { runE2E, setLocale } = require("../../lib/harness.cjs");
const { verifyListSelection } = require("./_helpers.cjs");

module.exports = () => runE2E({ scenario: "list-selection", upstream: true }, async (ctx) => {
    await setLocale(ctx.page, "zh-Hans");
    await ctx.page.locator("#nav-traffic").click();
    await ctx.page.locator("#recording").click();
    await ctx.wait(async () => (await ctx.current()).recording);
    return verifyListSelection(ctx);
  });
