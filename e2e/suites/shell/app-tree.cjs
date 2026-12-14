const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { runE2E, setLocale } = require("../../lib/harness.cjs");
const { verifyAppTree } = require("./_helpers.cjs");

module.exports = () => runE2E({ scenario: "app-tree", upstream: true }, async (ctx) => {
    await setLocale(ctx.page, "zh-Hans");
    await ctx.page.locator("#nav-traffic").click();
    await ctx.page.locator("#recording").click();
    await ctx.wait(async () => (await ctx.current()).recording);
    const result = await verifyAppTree(ctx);
    const { current, home, stop, launch, page, wait } = ctx;
    const pins = (await current()).pinnedDomains;
    assert(pins.length > 0);
    const config = fs.readFileSync(path.join(home, "aicat.yaml"), "utf8");
    assert(pins.every((p) => config.includes(p)));
    await stop();
    await launch();
    assert.deepEqual((await current()).pinnedDomains, pins);
    await page.locator("#nav-traffic").click();
    await wait(async () => (await page.locator('[data-group="pins"] .side-item').count()) === pins.length);
    ctx.check("Pinned domains survive clearing traffic and restarting");
    return result;
  });
