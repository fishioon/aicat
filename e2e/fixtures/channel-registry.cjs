const fs = require("node:fs");
const path = require("node:path");
const http = require("node:http");
const crypto = require("node:crypto");
const { execFileSync } = require("node:child_process");

async function createRegistry(
  root,
  manifest,
  source,
  { control = false, provider, archiveName = "fixture.tgz" } = {},
) {
  const directory = path.join(root, control ? "package" : "fixture-package");
  fs.mkdirSync(directory, { recursive: true });
  fs.writeFileSync(path.join(directory, "package.json"), JSON.stringify(manifest));
  fs.writeFileSync(path.join(directory, "index.mjs"), source);
  if (control)
    fs.copyFileSync(
      path.join(__dirname, "channel-control.cjs"),
      path.join(directory, "channel-control.cjs"),
    );
  const archiveFile = path.join(root, archiveName);
  execFileSync("tar", ["-czf", archiveFile, "-C", root, path.basename(directory)]);
  const archive = fs.readFileSync(archiveFile);
  const shasum = crypto.createHash("sha1").update(archive).digest("hex");
  const metadata = control ? { name: manifest.name, version: manifest.version } : manifest;
  const server = http.createServer((request, response) => {
    if (provider && request.url.startsWith("/v1/")) return provider(request, response);
    if (request.url === "/" + archiveName) return response.end(archive);
    response.setHeader("Content-Type", "application/json");
    response.end(
      JSON.stringify({
        name: manifest.name,
        "dist-tags": { latest: manifest.version },
        versions: {
          [manifest.version]: {
            ...metadata,
            dist: { tarball: `http://127.0.0.1:${server.address().port}/${archiveName}`, shasum },
          },
        },
      }),
    );
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  return {
    url: `http://127.0.0.1:${server.address().port}`,
    close: () => new Promise((resolve) => server.close(resolve)),
  };
}

module.exports = { createRegistry };
