const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const { codexEnv, fixtureEnv } = require("./lib/cli-env.cjs");

test("Room CLIs discard inherited proxy credentials, CA paths and personal settings", () => {
  const inherited = {
    https_proxy: "http://aicat:fixture@127.0.0.1:4321",
    HTTP_PROXY: "http://other.invalid",
    no_proxy: "*",
    CODEX_HOME: "/personal",
    GIT_ASKPASS: "/personal/helper",
    SSH_AUTH_SOCK: "/personal/socket",
    AICAT_TEST_PROVIDER_KEY: "secret",
    NODE_EXTRA_CA_CERTS: "/personal/ca",
    CODEX_CA_CERTIFICATE: "/personal/ca",
    XDG_CONFIG_HOME: "/personal/config",
  };
  const modulePath = require.resolve("./lib/cli-env.cjs");
  const output = execFileSync(process.execPath, ["-e", `
    const { codexEnv, fixtureEnv } = require(${JSON.stringify(modulePath)});
    console.log(JSON.stringify([codexEnv("isolated"), fixtureEnv("isolated")]));
  `], { env: { PATH: process.env.PATH, ...inherited } });
  const [codex, acp] = JSON.parse(output);
  assert.equal(codex.CODEX_HOME, "isolated");
  for (const env of [codex, acp]) {
    assert.equal(env.HOME, "isolated");
    for (const [key, value] of Object.entries(inherited)) assert.notEqual(env[key], value, key);
    for (const key of ["HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"]) {
      assert.equal(env[key], env[key.toLowerCase()]);
      assert.equal(env[key], key === "NO_PROXY" ? "localhost,127.0.0.1,::1" : "http://127.0.0.1:1");
    }
  }
});

test("Git cannot persist an AICat proxy label through a configured helper", (t) => {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), "aicat-git-"));
  t.after(() => fs.rmSync(home, { recursive: true, force: true }));
  const marker = path.join(home, "helper-called");
  const git = (env, args, input) => execFileSync("git", args, { cwd: home, env, input });
  const control = { PATH: process.env.PATH, HOME: home, GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: os.devNull };
  git(control, ["init", "-q"]);
  git(control, ["config", "credential.helper", '!echo called >> "$HOME/helper-called"']);
  const approve = (env) => {
    assert.equal(env.GIT_CONFIG_NOSYSTEM, "1");
    assert.equal(env.GIT_CONFIG_GLOBAL, os.devNull);
    git(env, ["credential", "approve"], "protocol=http\nhost=127.0.0.1:4321\nusername=aicat\npassword=fixture\n\n");
  };
  approve(control);
  assert.ok(fs.existsSync(marker));
  fs.unlinkSync(marker);
  approve(codexEnv(home));
  approve(fixtureEnv(home));
  assert.ok(!fs.existsSync(marker));
});
