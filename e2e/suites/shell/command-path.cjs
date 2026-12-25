const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { runE2E } = require("../../lib/harness.cjs");

module.exports = () => runE2E({
  scenario: "command-path",
  autoLaunch: false,
  config: "roomDefaults:\n  agent: load\nmessageExecution:\n  acpAgents:\n    load:\n      command: path-test-acp\n",
  env: { PATH: "/usr/bin:/bin" },
  viewport: { width: 860, height: 760 },
}, async ({ root, home, page, navigate, rpc, stop, launch, settled, check, shot, setLocale }) => {
  const bin = path.join(root, "Agent tools");
  const helpers = path.join(root, "Node");
  fs.mkdirSync(bin);
  fs.mkdirSync(helpers);
  fs.symlinkSync(process.execPath, path.join(helpers, "node"));
  fs.copyFileSync(path.resolve(__dirname, "../../fixtures/acp-room-agent.cjs"), path.join(bin, "agent.cjs"));
  fs.writeFileSync(path.join(bin, "path-test-acp"), '#!/bin/sh\nexec node "$(dirname "$0")/agent.cjs" "$PWD" load\n', { mode: 0o700 });
  fs.writeFileSync(path.join(bin, "codex"), '#!/bin/sh\nif test "$1" = --version; then echo codex-cli 1.2.3; else test "$3" = --help; fi\n', { mode: 0o700 });
  fs.writeFileSync(path.join(helpers, "codex"), "#!/bin/sh\nexit 1\n", { mode: 0o700 });

  const localBin = path.join(home, ".local", "bin");
  fs.mkdirSync(localBin, { recursive: true });
  const start = () => launch({ extraEnv: { HOME: home } });
  const open = () => page.locator("#command-path summary").click();
  const input = page.locator("#command-path textarea");
  const save = page.locator("#command-path button");
  const edit = async (text) => {
    await input.fill(text);
    await save.click();
    await settled();
  };
  const codexPath = async () => (await rpc("CodexRuntime", false)).path;
  await start();
  const original = await codexPath();
  const { extraPaths: defaults } = await rpc("State");
  assert(defaults.includes(localBin));
  await navigate("settings");
  assert.equal(await page.locator("#codex-runtime").count(),0);
  assert(!await input.isVisible());
  await open();
  assert.equal(await input.inputValue(), defaults.join("\n"));
  assert(await save.isDisabled());
  await shot("defaults");

  await edit(bin + "\nrelative");
  assert.equal(await input.inputValue(), bin + "\nrelative");
  assert.deepEqual((await rpc("State")).extraPaths, defaults);
  await edit(` ${bin} \n\n${helpers}\n${bin}\n`);
  assert.equal(await input.inputValue(), bin + "\n" + helpers);
  assert(await save.isDisabled());
  assert.equal(await codexPath(), original);
  check("Invalid edits preserve the draft and settings. Blank and duplicate lines are removed.");

  await stop();
  await start();
  await navigate("settings");
  await page.locator("#nav-extensions").click();
  await page.locator("#directory-extension-codex").click();
  await page.locator("#codex-path").waitFor();
  assert.equal(await page.locator("#codex-path").innerText(), path.join(bin, "codex"));
  assert.equal(await page.locator("#extension-update, #extension-install").count(),0);
  await navigate("settings");
  assert.equal((await rpc("ListRoomModels", ""))[0].model, "load-model");
  await page.locator("#load-default-models").click();
  await page.locator("#room-default-model").selectOption("load-model");
  await settled();
  assert.equal((await rpc("State")).roomDefaultModel, "load-model");
  await page.locator("#room-default-model").selectOption("");
  await settled();
  assert.equal((await rpc("State")).roomDefaultModel, "");
  check("The default ACP agent lists its own models and can revert to its own default.");
  await setLocale("en", "dark");
  await open();
  assert.equal(await input.inputValue(), bin + "\n" + helpers);
  await shot("active");
  check("After restart Codex honors directory order and the ACP agent finds Node.");

  await edit("");
  assert.equal(await input.inputValue(), defaults.join("\n"));
  assert(!fs.readFileSync(path.join(home, "aicat.yaml"), "utf8").includes("extraPaths"));
  await stop();
  await start();
  assert.equal(await codexPath(), original);
  check("Clearing the field restores defaults on save and the original command on restart.");
});
