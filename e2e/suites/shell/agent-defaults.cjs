const assert = require("node:assert/strict");
const fs = require("node:fs");
const { runE2E } = require("../../lib/harness.cjs");
const { buildTarball } = require("../extensions/_helpers.cjs");

module.exports = () =>
  runE2E(
    { scenario: "agent-defaults", viewport: { width: 860, height: 760 } },
    async ({
      root,
      page,
      navigate,
      rpc,
      stop,
      launch,
      settled,
      check,
      shot,
      wait,
    }) => {
      await navigate("settings");
      await page.locator("button#default-agent").waitFor();
      await assert.rejects(rpc("SetDefaultAgent", "load"));
      const { file } = buildTarball(root, "account-agent", {
        "package.json": JSON.stringify({
          name: "@fixture/load",
          version: "1.0.0",
          bin: { agent: "index.cjs" },
          aicat: {
            api: 1,
            id: "load",
            agent: { protocol: "acp", bin: "agent", args: [root, "load"] },
          },
        }),
        "index.cjs": fs.readFileSync("e2e/fixtures/acp-room-agent.cjs"),
      });
      await rpc("InstallExtensionSource", { source: file });
      const agent = page.locator("select#default-agent");
      assert.equal((await rpc("State")).roomDefaultAgent, "load");
      assert(!fs.existsSync(root+"/acp.jsonl"));
      await navigate("extensions");
      await page.locator("#extension-load").click();
      await page.locator("button#agent-default-model").click();
      await wait(async () => (await rpc("State")).roomDefaultAgent === "load");
      await navigate("settings");
      check("The first explicit install selects the Agent without running custom code.");
      await wait(
        async () =>
          (await agent.isEnabled()) && (await agent.inputValue()) === "load",
      );
      assert.equal(await agent.locator("option:enabled").count(), 1);
      await shot("default-agent");
      check("Only installed Agents are selectable as the global default.");
      await navigate("extensions");
      await page.locator("#extension-load").click();
      await page.locator("button#agent-default-model").click();
      const field = page.locator("select#agent-default-model");
      await field.selectOption("load-model");
      await wait(async () => (await field.inputValue()) === "load-model");
      await assert.rejects(rpc("SetAgentDefaultModel", "load", "other"));
      await settled();
      await shot("account-model");
      await stop();
      await launch();
      const current = async () =>
        (await rpc("State")).extensions.find((x) => x.id === "load");
      assert.equal((await rpc("State")).roomDefaultAgent, "load");
      assert.equal((await current()).defaultModel, "load-model");
      await assert.rejects(rpc("SetAgentDefaultModel", "load", ""));
      assert.equal((await current()).defaultModel,"load-model");
      check(
        "The Agent supplies its own models, persists its default and rejects empty choices.",
      );
    },
  );
