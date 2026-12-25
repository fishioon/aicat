const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const {buildTarball}=require("./_helpers.cjs");
const path = require("node:path");

async function channelInstallFailure({ root,page, home, current, stop, launch, preview, shot }) {
  let available=false;
  const name="@aicat/xchat",version="1.0.0";
  const {buf}=buildTarball(root,"retry",{"package.json":JSON.stringify({name,version,type:"module",aicat:{id:"xchat",channel_id:"xchat",api:4,fields:[{key:"username",type:"string",required:true}],entry:"index.mjs"}}),"index.mjs":"throw Error('should not run')"});
  const server = http.createServer((req, res) => {
    if(available){
      if(req.url==="/mock.tgz")return res.end(buf);
      return res.end(JSON.stringify({name,"dist-tags":{latest:version},versions:{[version]:{name,version,dist:{tarball:registry+"/mock.tgz",integrity:"sha512-"+require("node:crypto").createHash("sha512").update(buf).digest("base64")}}}}));
    }
    res.writeHead(404, { "Content-Type": "application/json" });
    res.end('{"error":"not found"}');
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  const original = process.env.AICAT_E2E_PLUGIN_REGISTRY;
  const registry = "http://127.0.0.1:" + server.address().port;
  const parent = path.join(home, "plugins/xchat");
  const installed = path.join(parent, "1.0.0");
  const choose = async () => {
    await page.locator("#nav-extensions").click();
    await page.locator("#extensions-all").click();
    await page.locator("#directory-extension-xchat").click();
  };
  const settle = () => page.locator('#extension-install-status[aria-busy="false"]').waitFor({ timeout: 120000 });
  const installRPC = async () => {
    const res = await preview("/rpc", { method: "Desktop.InstallExtension", args: ["xchat"] });
    assert.equal(res.status, 200);
  };
  try {
    process.env.AICAT_E2E_PLUGIN_REGISTRY = registry;
    await stop();
    await launch({extraEnv:{AICAT_E2E_PLUGIN_REGISTRY:registry,AICAT_E2E_PLUGIN_VERSION:version}});
    await choose();
    await page.locator("#extension-install").click();
    await settle();
    assert.equal((await current()).extensions.find((x) => x.id === "xchat").installed, false);
    assert(!fs.existsSync(installed));
    assert(!fs.readdirSync(parent).some((x) => x.startsWith(".install-")));
    assert.equal(await page.locator("#extension-install").isEnabled(), true);
    await shot("installation-failed");

    available=true;
    await stop();
    await launch({extraEnv:{AICAT_E2E_PLUGIN_REGISTRY:registry,AICAT_E2E_PLUGIN_VERSION:version}});
    await choose();
    await page.locator("#extension-install").click();
    await page.locator("#native-channel-settings").waitFor({ timeout: 120000 });
    await page.locator("#extension-install-status").waitFor({ state: "detached" });
    assert.equal((await current()).extensions.find((x) => x.id === "xchat").installed, true);
    assert.equal(await page.locator("#feature-xchat").isDisabled(), true);
    assert(!fs.existsSync(path.join(home, "state/channel-host")));
    await shot("installation-recovered");

    const stamp = path.join(installed, "installation.json");
    const before = fs.readFileSync(stamp, "utf8");
    process.env.AICAT_E2E_PLUGIN_REGISTRY = registry;
    await stop();
    await launch({extraEnv:{AICAT_E2E_PLUGIN_REGISTRY:registry,AICAT_E2E_PLUGIN_VERSION:version}});
    await installRPC();
    assert.equal(fs.readFileSync(stamp, "utf8"), before);
    fs.writeFileSync(stamp, "{}");

    available=true;
    await stop();
    await launch({extraEnv:{AICAT_E2E_PLUGIN_REGISTRY:registry,AICAT_E2E_PLUGIN_VERSION:version}});
    await choose();
    await page.locator("#extension-install").click();
    await page.locator("#native-channel-settings").waitFor({ timeout: 120000 });
    await page.locator("#extension-install-status").waitFor({ state: "detached" });
    assert.equal(JSON.parse(fs.readFileSync(stamp, "utf8")).version, "1.0.0");
    assert(!fs.readdirSync(parent).some((x) => x.startsWith(".replaced-")));
    return {
      passed: true,
      checks: [
        "实际安装按钮遇 registry 错误可恢复，无半安装或暂存残留",
        "重试安装测试包但不连接渠道，未验证账号不能启用",
        "重复安装无需访问 registry，损坏安装信息可经界面重新安装修复",
      ],
    };
  } finally {
    if (original === undefined) delete process.env.AICAT_E2E_PLUGIN_REGISTRY;
    else process.env.AICAT_E2E_PLUGIN_REGISTRY = original;
    await new Promise((r) => server.close(r));
  }
}

module.exports = { fn: channelInstallFailure, opts: {} };
