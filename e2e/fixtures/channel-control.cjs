const fs = require("node:fs");
const path = require("node:path");
const http = require("node:http");
const { randomUUID } = require("node:crypto");

function fixtureChannel(api, { receive, ...plugin }) {
  const file = path.join(path.dirname(api.stateDirectory), "fixture-control.json");
  const token = randomUUID();
  let server;
  return {
    ...plugin,
    async open(...args) {
      const result = await plugin.open?.(...args);
      server = http.createServer(async (req, res) => {
        res.setHeader("Content-Type", "application/json");
        if (req.method !== "POST" || req.headers.authorization !== token) {
          res.writeHead(403).end(JSON.stringify({ error: "FORBIDDEN" }));
          return;
        }
        try {
          const chunks = [];
          for await (const chunk of req) chunks.push(chunk);
          const value = await receive(JSON.parse(Buffer.concat(chunks).toString()));
          res.end(JSON.stringify(value ?? {}));
        } catch (error) {
          res.writeHead(500).end(JSON.stringify({ error: error.message }));
        }
      });
      await new Promise((resolve, reject) => {
        server.once("error", reject);
        server.listen(0, "127.0.0.1", resolve);
      });
      fs.writeFileSync(file, JSON.stringify({ port: server.address().port, token }), { mode: 0o600 });
      return result;
    },
    async close(...args) {
      if (fs.existsSync(file) && JSON.parse(fs.readFileSync(file, "utf8")).token === token)
        fs.unlinkSync(file);
      if (server) {
        server.closeAllConnections();
        await new Promise((resolve) => server.close(resolve));
      }
      return plugin.close?.(...args);
    },
  };
}

async function sendFixture(home, channel, query) {
  const { port, token } = JSON.parse(fs.readFileSync(path.join(home, "state", channel, "fixture-control.json"), "utf8"));
  const response = await fetch(`http://127.0.0.1:${port}`, {
    method: "POST",
    headers: { "Content-Type": "application/json", Authorization: token },
    body: JSON.stringify(query),
    signal: AbortSignal.timeout(30000),
  });
  const result = await response.json();
  if (!response.ok) throw Error(result.error);
  return result;
}

module.exports = { fixtureChannel, sendFixture };
