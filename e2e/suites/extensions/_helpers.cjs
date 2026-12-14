const fs = require("node:fs");
const path = require("node:path");
const { execFileSync } = require("node:child_process");

function buildTarball(root, key, files, prefix = "package") {
  const base = path.join(root, "fixtures", key);
  const dir = path.join(base, prefix);
  fs.mkdirSync(dir, { recursive: true });
  for (const [rel, content] of Object.entries(files)) {
    const dest = path.join(dir, rel);
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    fs.writeFileSync(dest, content);
  }
  const file = path.join(root, key + ".tgz");
  execFileSync("tar", ["-czf", file, "-C", base, prefix], { env: { ...process.env, COPYFILE_DISABLE: "1" } });
  return { file, buf: fs.readFileSync(file) };
}

module.exports = { buildTarball };
