const http = require("node:http");

async function listenServer(handler, host = "127.0.0.1") {
  const server = http.createServer(handler);
  await new Promise((r) => server.listen(0, host, r));
  return {
    server,
    port: server.address().port,
    close: async () => {
      server.closeAllConnections();
      await new Promise((r) => server.close(r));
    },
  };
}

async function clearTrafficUI(page, api, wait) {
  const response = page.waitForResponse(
    (r) => r.url().endsWith("/rpc") && r.request().postDataJSON()?.method === "Desktop.ClearTraffic",
  );
  await page.locator("#clear").click();
  if (await page.locator("#dialog[open]").count()) await page.locator("#dialog button.danger").click();
  await (await response).finished();
  await page.evaluate(() => new Promise(requestAnimationFrame));
  if (api && wait) await wait(async () => !(await api()).length);
}


module.exports = { listenServer, clearTrafficUI };
