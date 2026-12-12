const fs = require("node:fs");
const path = require("node:path");
const { freePort, runDesktop, desktopRPC, wait } = require("../preview.cjs");

async function runExtensionPage(binary, root, report, verify) {
  const home = path.join(root, "home");
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  const previewFile = path.join(root, "preview-url");
  report.artifacts = root;
  report.errors = [];
  report.external = [];
  const { errors, external } = report;
  const port = await freePort();
  fs.writeFileSync(
    path.join(home, "aicat.yaml"),
    `ui:\n  language: zh-Hans\n  theme: light\ngateway:\n  addr: 127.0.0.1:${port}\n`,
  );
  const osState = path.join(root, "os-state.json");
  fs.writeFileSync(
    osState,
    JSON.stringify({
      trusted: false,
      proxy: { http: { enabled: false }, https: { enabled: false } },
    }),
  );
  await runDesktop(
    { binary, root, home, previewFile, osState, report, timeout: 15000 },
    async ({ browser, url }) => {
      const rpc = desktopRPC(url);
      const { origin } = new URL(url);
      await wait(() => rpc("State"));
      const page = await browser.newPage({ viewport: { width: 1180, height: 1000 } });
      page.on("pageerror", (error) => errors.push(error.message));
      page.on("request", (request) => {
        if (!request.url().startsWith(origin) && !request.url().startsWith("data:"))
          external.push(request.url());
      });
      try {
        await page.goto(url);
        await page.waitForFunction(() => !!window.desktop?.state());
        await page.locator("#nav-extensions").click();
        await verify({ page, home, rpc, errors, external });
      } catch (error) {
        await page.screenshot({ path: path.join(root, "failure.png") }).catch(() => {});
        throw error;
      }
    },
  );
}

module.exports = { runExtensionPage, wait };
