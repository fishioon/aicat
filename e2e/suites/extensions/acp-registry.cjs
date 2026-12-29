const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { buildTarball } = require("./_helpers.cjs");

async function registryAgent({
  root,
  home,
  launch,
  stop,
  page,
  check,
  rpc,
  wait,
  shot,
}) {
  const name = "@aicat/example";
  let latest = "1.0.0",
    reads = 0;
  const archives = new Map();
  const versions = {};
  const download = Promise.withResolvers();
  const server = http.createServer(async (req, res) => {
    if (archives.has(req.url)) {
      await download.promise;
      return res.end(archives.get(req.url));
    }
    res.setHeader("Content-Type", "application/json");
    if (req.url === "/v1/models")
      return res.end(
        JSON.stringify({ data: [{ id: "chat" }, { id: "chat-2" }] }),
      );
    if (req.url === "/index.json") {
      reads++;
      return res.end(
        JSON.stringify({
          version: "1.0.0",
          agents: [
            { id: "claude-acp", name: "Claude", version: latest, distribution: { npx: { package: "@agentclientprotocol/claude-agent-acp@" + latest } } },
            { id: "codebuddy-code", name: "CodeBuddy", version: latest, distribution: { npx: { package: "@tencent-ai/codebuddy-code@" + latest } } },
            {
              id: "sample",
              name: "Sample",
              repository: "https://github.com/example/sample",
              website: "https://sample.example.org/",
              version: latest,
              distribution: {
                npx: { package: name + "@" + latest, args: ["acp"] },
              },
            },
            {
              id: "web",
              name: "Web",
              version: latest,
              repository: "https://github.com@example.org/web",
              website: "https://web.example.org/docs",
              distribution: { npx: { package: "web@" + latest } },
            },
            {
              id: "offline",
              name: "Offline",
              version: latest,
              repository: "javascript:alert(1)",
              website: "file:///tmp/example",
              distribution: { npx: { package: "offline@" + latest } },
            },
          ],
        }),
      );
    }
    res.end(
      JSON.stringify({ name, versions, "dist-tags": { latest: "2.0.0" } }),
    );
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const url = "http://127.0.0.1:" + server.address().port;
  try {
    for (const version of ["1.0.0", "1.1.0", "2.0.0"]) {
      const filename = "/" + version + ".tgz";
      const { buf } = buildTarball(root, version, {
        "package.json": JSON.stringify({
          name,
          version,
          bin: { sample: "cli.js" },
          aicat: {
            api: 1,
            id: "native-sample",
            name: "Native Sample",
            agent: {
              protocol: "acp",
              bin: "sample",
              args: ["acp"],
              nativeAuth: true,
            },
          },
          scripts: { postinstall: "exit 33" },
        }),
        "cli.js": `
          import { createInterface } from "node:readline";
          if (process.argv[2] !== "acp" || process.env.OPENAI_API_KEY) process.exit(1);
          import fs from 'node:fs';
          const file = process.env.HOME+"/account";
          const lines=createInterface({ input: process.stdin });
          if(process.argv[3]) process.exit(3);
          for await (const line of lines) {
            const { id, method, params } = JSON.parse(line);
            const logged=fs.existsSync(file);
            let result={};
            switch(method){
              case "initialize":{
                if(params.clientCapabilities?.auth?.terminal) process.exit(4);
                const authMethods=[{type:"terminal",name:"Test terminal",id:"tty",args:["--login"]}];
                if(!fs.existsSync(file+".manual")) authMethods.push(
                  {id:"user",name:"Sample subscription"},
                  {id:"unknown",type:"custom",name:"Unknown"});
                const agentCapabilities={auth:{status:{},logout:{}},loadSession:true,mcpCapabilities:{http:${version !== "1.1.0"}}};
                result={protocolVersion:1,agentCapabilities,authMethods};
                break;
              }
              case "auth/status":
                result = {state:logged ? "unknown" : "unauthenticated"};
                if (logged) setTimeout(()=>console.log(JSON.stringify({
                  jsonrpc:"2.0",method:"auth/status_update",
                  params:{state:"authenticated",accounts:[{active:true,label:"Sample Plus"}]}
                })),25);
                break;
              case "authenticate":
                if(params.methodId!=="user")process.exit(8);
                fs.writeFileSync(file,"agent");break;
              case "logout":fs.rmSync(file,{force:true});break;
              case "session/new":
                if(!logged){
                  console.log(JSON.stringify({jsonrpc:"2.0",id,error:{code:-32000,message:"Auth required"}}));
                  continue;
                }
                if(params.mcpServers.length)process.exit(6);
                result={sessionId:"s",models:{currentModelId:"basic",availableModels:[{modelId:"basic",name:"Basic"},{modelId:"plus",name:"Plus"}]}};
                break;
              default:process.exit(2);
            }
            console.log(JSON.stringify({jsonrpc:"2.0",id,result}));
          }
        `,
      });
      archives.set(filename, buf);
      versions[version] = {
        name,
        version,
        dist: {
          tarball: url + filename,
          integrity:
            "sha512-" +
            crypto.createHash("sha512").update(buf).digest("base64"),
        },
      };
    }
    const start = () =>
      launch({
        extraEnv: {
          AICAT_E2E_ACP_REGISTRY: url + "/index.json",
          AICAT_E2E_PLUGIN_REGISTRY: url,
          OPENAI_API_KEY: "must-not-inherit",
        },
      });
    const state = async () =>
      (await rpc("State")).extensions.find((x) => x.id === "acp-sample");
    await start();
    await page.locator("#nav-extensions").click();
    assert.equal(reads, 0);
    await page.locator("#extension-search").fill("Claude Code");
    await page.locator("#search-acp").click();
    assert.equal(await page.locator("#acp-search").inputValue(), "Claude Code");
    await page.locator("#acp-install-claude-acp").waitFor();
    await shot("claude-search");
    await page.locator("#acp-search").fill("claude-code");
    await page.locator("#acp-install-claude-acp").waitFor();
    await page.locator("#acp-search").fill("Code Buddy");
    await page.locator("#acp-install-codebuddy-code").waitFor();
    await page.locator("#acp-search").fill("");
    check("Empty directory forwards the search and the registry accepts common agent aliases");
    await page.locator("#acp-install-offline").waitFor();
    const opened = [];
    const interceptLink = async (route) => {
      const { method, args } = route.request().postDataJSON();
      if (method !== "Desktop.OpenLink") return route.continue();
      opened.push(args[0]);
      await route.fulfill({ json: null });
    };
    await page.route("**/rpc", interceptLink);
    const urls = [
      "https://github.com/agentclientprotocol/registry",
      "https://github.com/example/sample",
      "https://web.example.org/docs",
    ];
    const links = page.locator(".ext-dir-head a, .acp-entry a");
    assert.deepEqual(await links.allTextContents(), ["GitHub", "GitHub", "官网"]);
    for (const [i, url] of urls.entries()) {
      assert.equal(await links.nth(i).getAttribute("href"), url);
      await links.nth(i).click();
      await wait(() => opened.length === i + 1);
    }
    assert.deepEqual(opened, urls);
    await page.unroute("**/rpc", interceptLink);
    assert.equal(reads, 1);
    check("Registry and project links use the external browser, prefer repositories and skip unsafe URLs.");
    await page.locator("#acp-search").fill("example");
    await page.locator(".main-header #acp-registry-refresh").click();
    await wait(() => reads === 2);
    await page.locator("#acp-registry-refresh:enabled").waitFor();
    assert.equal(await page.locator("#acp-search").inputValue(), "example");
    await page.locator("#acp-install-sample").click();
    const active = page.locator("#acp-install-sample:disabled");
    await active.getByText("正在下载 Agent…").waitFor();
    assert(await page.locator(".main-header #npm-mirror").isDisabled());
    assert(await page.locator(".main-header #acp-registry-refresh").isDisabled());
    await page.locator("#acp-search").fill("");
    await active.locator(".spin").waitFor();
    assert.equal(await page.locator(".acp-entry .spin").count(), 1);
    assert(await page.locator("#acp-install-offline").isDisabled());
    await shot("acp-downloading");
    await page.locator("#acp-search").fill("offline");
    await page.locator("#custom-install-cancel").waitFor();
    await page.locator("#acp-search").fill("example");
    await active.locator(".spin").waitFor();
    download.resolve();
    await page.locator(".agent-detail").waitFor();
    assert.equal((await state()).packageSource, "acp");
    assert(await page.locator("#npm-mirror").isVisible());
    const first = await state();
    assert.equal(first.installedVersion, "1.0.0");
    assert(!first.modelApi);
    assert.equal(
      first.agentHome,
      path.join(home, "agents", "acp-sample", "account"),
    );
    assert(fs.existsSync(first.agentHome));
    check(
      "Loaded on demand, installed the registry pin without a lifecycle grant and probed ACP without inherited credentials.",
    );
    const source = page.locator("#acp-source");
    const ready = () => page.locator("#acp-refresh:enabled").waitFor();
    await ready();
    assert.deepEqual(
      await page.locator("#acp-method option").allTextContents(),
      ["Sample subscription"],
    );
    await assert.rejects(
      rpc("ACPAccount", first.id, "login", "forged"),
      /登录方式/,
    );
    await assert.rejects(rpc("ListAgentModels", first.id), /登录 Agent/);
    await page.locator("#acp-login").click();
    await page.locator("#acp-logout").waitFor();
    assert.match(await page.locator("#acp-status").innerText(), /Sample Plus/);
    const models = page.locator("select#agent-default-model");
    await models.selectOption("plus");
    await wait(async () => (await state()).defaultModel === "plus");
    await shot("signed-in");
    check(
      "Discovered supported methods, rejected a forged method and read native models after persistent sign-in.",
    );
    const pid = await rpc("SaveProvider", {
      name: "Fixture",
      baseUrl: url + "/v1",
      key: "test",
    });
    await source.selectOption("gateway");
    await wait(async () => {
      const current = await state();
      return current.modelApi === "chat" && current.defaultModel === pid + "/chat";
    });
    const gateway = await state();
    assert.notEqual(gateway.agentHome, first.agentHome);
    assert(!fs.existsSync(path.join(gateway.agentHome, "account")));
    assert.equal(gateway.defaultModel, pid + "/chat");
    await models.selectOption(pid + "/chat-2");
    await wait(async () => (await state()).defaultModel === pid + "/chat-2");
    await source.selectOption("agent");
    await page.locator("#acp-logout").waitFor();
    assert.equal((await state()).defaultModel, "plus");
    assert.equal((await state()).nativeAccount, undefined);
    check(
      "Both sources keep separate credentials and model choices without exporting a subscription.",
    );
    await page.locator("#acp-logout").click();
    await page.locator("#dialog[open] button.danger").click();
    await page.locator("#acp-login").waitFor();
    assert(!fs.existsSync(path.join(first.agentHome, "account")));
    const account = path.join(first.agentHome, "account");
    fs.writeFileSync(account + ".manual", "");
    await page.locator("#acp-refresh").click();
    await page.getByText("Agent 没有提供可用的 ACP 登录方式，请在独立主目录中配置。").waitFor();
    assert.equal(await page.locator("#acp-login, #acp-method").count(), 0);
    assert(!fs.existsSync(account));
    fs.writeFileSync(account, "manual");
    await page.locator("#acp-refresh").click();
    await page.locator("#acp-logout").waitFor();
    assert.equal((await state()).defaultModel, "plus");
    check("Terminal-only agents offer manual setup and recognize an existing login after refresh.");
    await source.selectOption("gateway");
    await wait(async () => (await state()).defaultModel === pid + "/chat-2");
    latest = "1.1.0";
    await assert.rejects(rpc("UpdateExtension", first.id), /HTTP MCP/);
    assert.equal((await state()).installedVersion, "1.0.0");
    latest = "2.0.0";
    await rpc("UpdateExtension", first.id);
    const before = reads;
    await stop();
    await start();
    assert.equal((await state()).installedVersion, latest);
    assert.equal(reads, before);
    assert.equal((await state()).defaultModel, pid + "/chat-2");
    await rpc("SetACPSource", first.id, false);
    assert.equal(
      (await rpc("ACPAccount", first.id, "status", "")).state,
      "authenticated",
    );
    assert.equal((await state()).defaultModel, "plus");
    await rpc("ACPAccount", first.id, "logout", "");
    assert.equal(
      (await rpc("ACPAccount", first.id, "status", "")).state,
      "unauthenticated",
    );
    check(
      "Rejected an incompatible release and restored a compatible upgrade after restart without fetching the index.",
    );

    // The same CLI packaged for direct installation opts into native auth,
    // without acquiring a Registry source or enabling a gateway override.
    await rpc("InstallExtensionSource", { source: url + "/2.0.0.tgz" });
    await page.locator("#nav-extensions").click();
    await page.locator("#extension-native-sample").click();
    await ready();
    assert.equal(await page.locator("#acp-source").count(), 0);
    await assert.rejects(rpc("SetACPSource", "native-sample", true), /不支持/);
    await page.locator("#acp-login").click();
    await page.locator("#acp-logout").waitFor();
    const profile = path.join(home, "agents", "native-sample", "account");
    assert(fs.existsSync(path.join(profile, "account")));
    assert(!fs.existsSync(path.join(first.agentHome, "account")));
    await page.locator("#acp-logout").click();
    await page.locator("#dialog[open] button.danger").click();
    await page.locator("#acp-login").waitFor();
    check("The external ACP package has an isolated native login and no gateway switch.");
  } finally {
    server.closeAllConnections();
    server.close();
  }
}
module.exports = { fn: registryAgent, opts: { autoLaunch: false, config: "" } };
