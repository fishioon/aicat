const fs = require("node:fs");
const path = require("node:path");

function installCodex(root, entry = "codex-room-agent.cjs", name = "codex") {
  const binary = path.join(root, name);
  const copy = (file) =>
    fs.copyFileSync(path.join(__dirname, file), path.join(root, file));
  copy("codex-protocol.cjs");
  copy(entry);
  writeLauncher(binary, path.join(root, entry));
  return binary;
}

function writeLauncher(binary, script) {
  const quote = (s) => "'" + s.replaceAll("'", "'\\''") + "'";
  fs.writeFileSync(
    binary,
    "#!/bin/sh\nexec " +
      quote(process.execPath) +
      " " +
      quote(script) +
      ' "$@"\n',
    { mode: 0o700 },
  );
}

async function startWithCodex(root, start, rpc, executable, env = process.env) {
  const { createRegistry } = require("./channel-registry.cjs");
  const registry = await createRegistry(
    path.join(root, "codex-registry"),
    { name: "@openai/codex", version: "1.0.0", bin: { codex: "index.mjs" } },
    `if (process.argv[2] === "--version") console.log("codex-cli 1.0.0");
     else {
       const child=Bun.spawn([` +
      JSON.stringify(executable) +
      `,...process.argv.slice(2)],{stdin:"inherit",stdout:"inherit",stderr:"inherit"});
       process.exit(await child.exited);
     }`,
  );
  try {
    const preview = await start({
      ...env,
      AICAT_E2E_PLUGIN_REGISTRY: registry.url,
    });
    await rpc("InstallExtension", "codex");
    return preview;
  } finally {
    await registry.close();
  }
}

module.exports = { installCodex, writeLauncher, startWithCodex };
