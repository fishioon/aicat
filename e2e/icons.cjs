const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
// Native Eval probes expressions before statement bodies. Keep automation
// actions as expressions so WebKit does not report that syntax probe as an error.

function measureIcons() {
  return (
    [
      ...document.querySelectorAll(
        "#titlebar svg, #navigation svg, #domains svg, [data-side-copy] svg, .xicon svg, #extension-menu svg",
      ),
    ]
      .map((svg) => ({ svg, container: svg.closest(".xicon, button") }))
      .filter(
        ({ svg, container }) =>
          container &&
          !container.textContent.trim() &&
          svg.getBoundingClientRect().width > 0 &&
          svg.getBoundingClientRect().height > 0,
      )
      .map(({ svg, container }) => {
        const icon = svg.getBoundingClientRect(),
          box = container.getBoundingClientRect();
        const label =
          container.id ||
          container.dataset.sideCopy ||
          container.dataset.action ||
          container.getAttribute("aria-label") ||
          container.className;
        return {
          label,
          icon: {
            x: icon.x,
            y: icon.y,
            width: icon.width,
            height: icon.height,
          },
          container: {
            x: box.x,
            y: box.y,
            width: box.width,
            height: box.height,
          },
          dx: icon.x + icon.width / 2 - box.x - box.width / 2,
          dy: icon.y + icon.height / 2 - box.y - box.height / 2,
          clipped:
            icon.x < box.x - 0.75 ||
            icon.y < box.y - 0.75 ||
            icon.right > box.right + 0.75 ||
            icon.bottom > box.bottom + 0.75 ||
            icon.x < -0.75 ||
            icon.y < -0.75 ||
            icon.right > innerWidth + 0.75 ||
            icon.bottom > innerHeight + 0.75,
        };
      })
  );
}

module.exports = async function verifyIcons({
  page,
  root,
  send,
  navigate,
  settled,
  evaluate,
  wait,
  auto,
  click,
}) {
  const report = {
    passed: false,
    toleranceCSSPixels: 0.75,
    scenes: [],
    failures: [],
  };
  const sample = async (name, native = false) => {
    const icons = native
      ? await evaluate(`(${measureIcons.toString()})()`)
      : await page.evaluate(measureIcons);
    assert(icons.length > 0, name + " has no visible icons");
    report.scenes.push({
      name,
      renderer: native ? "WKWebView" : "Chromium",
      nativeErrorCount: await evaluate(
        "window.trafficView.metrics.errors.length",
      ),
      icons,
    });
    for (const icon of icons) {
      if (Math.abs(icon.dx) > 0.75 || Math.abs(icon.dy) > 0.75 || icon.clipped)
        report.failures.push({ scene: name, ...icon });
    }
  };
  try {
    await send("/icons/tree/leaf");
    await page.waitForFunction(() => document.querySelector(".traffic-row"));
    await page.locator(".traffic-row").first().click();
    await page.waitForFunction(
      () => window.trafficView.state().detailRevision > 0,
    );
    const domains = page.locator('[data-group="domains"] .group-title');
    if ((await domains.getAttribute("aria-expanded")) === "false")
      await domains.click();
    await sample("expanded-domains");
    for (const theme of ["light", "dark"]) {
      if ((await page.locator("html").getAttribute("data-theme")) !== theme) {
        await click("theme");
        await settled();
      }
      await sample("traffic-" + theme);
      await navigate("extensions");
      await sample("extensions-" + theme);
      await navigate("proxy");
      await sample("settings-" + theme);
      await navigate("traffic");
      await page.locator(".traffic-row").first().click();
      await page.waitForFunction(
        () => window.trafficView.state().detailRevision > 0,
      );
      await page.screenshot({
        path: path.join(root, "icons-traffic-" + theme + ".png"),
      });
    }
    assert.equal(await page.locator("#nav-more, #more-pop").count(), 0);
    for (const width of [900, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await sample("traffic-width-" + width);
    }
    await page.setViewportSize({ width: 1180, height: 900 });
    await navigate("general");
    await page.locator("#preference-language-en").click();
    await settled();
    await navigate("traffic");
    await sample("traffic-english");
    await evaluate("(window.desktop.navigate('traffic'),true)");
    await wait(
      async () => await evaluate("!!document.querySelector('.traffic-row')"),
    );
    await evaluate("(document.querySelector('.traffic-row').click(),true)");
    await wait(
      async () => await evaluate("window.trafficView.state().detailRevision>0"),
    );
    await evaluate(
      `(document.querySelector('[data-group="domains"] [data-host]').click(),true)`,
    );
    report.nativeTitlebar = await evaluate(`(() => {
      const toggle = document.querySelector('#sidebar-toggle').getBoundingClientRect();
      const style = getComputedStyle(document.documentElement);
      const inset = parseFloat(style.getPropertyValue('--mygo-titlebar-inset-left'));
      const height = parseFloat(style.getPropertyValue('--mygo-titlebar-height'));
      return { height, centerY: toggle.y + toggle.height / 2, gap: toggle.left - inset };
    })()`);
    const expectedCenterY = process.platform === "darwin" ? 26 : report.nativeTitlebar.height / 2;
    assert(
      Math.abs(report.nativeTitlebar.centerY - expectedCenterY) <= 0.75,
      "sidebar toggle must be centered in the app toolbar",
    );
    assert.equal(report.nativeTitlebar.gap, 8);
    await sample("native-traffic", true);
    await auto
      .call("capture")
      .then((result) =>
        fs.writeFileSync(
          path.join(root, "icons-wkwebview.png"),
          Buffer.from(result.png, "base64"),
        ),
      );
    await evaluate("(window.desktop.navigate('extensions'),true)");
    await wait(
      async () =>
        await evaluate("!!document.querySelector('.extension-emblem')"),
    );
    await sample("native-extensions", true);
    assert.deepEqual(await evaluate("window.trafficView.metrics.errors"), []);
    assert.equal(
      report.failures.length,
      0,
      JSON.stringify(
        report.failures.map(({ scene, label, dx, dy, clipped }) => ({
          scene,
          label,
          dx,
          dy,
          clipped,
        })),
      ),
    );
    report.passed = true;
  } finally {
    fs.writeFileSync(
      path.join(root, "icon-report.json"),
      JSON.stringify(report, null, 2),
    );
  }
  await navigate("general");
  await page.locator("#preference-language-zh-Hans").click();
  await settled();
  await navigate("traffic");
  if ((await page.locator("html").getAttribute("data-theme")) !== "light") {
    await click("theme");
    await settled();
  }
  await evaluate("(window.desktop.navigate('traffic'),true)");
  await click("clear");
  await page.waitForFunction(() => window.trafficView.state().total === 0);
  return report;
};
