const fs = require("node:fs");
const path = require("node:path");

function installCodex(root, entry = "codex-room-agent.cjs", name = "codex") {
  const binary = path.join(root, name);
  const copy = (file) => fs.copyFileSync(path.join(__dirname, file), path.join(root, file));
  copy("codex-protocol.cjs");
  copy(entry);
  writeLauncher(binary, path.join(root, entry));
  return binary;
}

function writeLauncher(binary, script) {
  const quote = (s) => "'" + s.replaceAll("'", "'\\''") + "'";
  fs.writeFileSync(
    binary,
    "#!/bin/sh\nexec " + quote(process.execPath) + " " + quote(script) + ' "$@"\n',
    { mode: 0o700 },
  );
}

module.exports = { installCodex, writeLauncher };
