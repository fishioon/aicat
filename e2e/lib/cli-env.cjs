const { devNull, tmpdir } = require("node:os");

// Git for macOS can save proxy credentials even when terminal prompts are off.
const gitEnv = {
  GIT_ASKPASS: undefined,
  SSH_ASKPASS: undefined,
  GIT_CONFIG_PARAMETERS: undefined,
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_CONFIG_GLOBAL: devNull,
  GIT_CONFIG_COUNT: "1",
  GIT_CONFIG_KEY_0: "credential.helper",
  GIT_CONFIG_VALUE_0: "",
  GIT_TERMINAL_PROMPT: "0",
};

function fixtureEnv(home) {
  const env = {
    ...gitEnv,
    HOME: home,
    PATH: process.env.PATH,
    LANG: "en_US.UTF-8",
    TMPDIR: tmpdir(),
  };
  if (process.platform === "win32") {
    Object.assign(env, {
      USERPROFILE: home, APPDATA: home, LOCALAPPDATA: home,
      SystemRoot: process.env.SystemRoot, TEMP: env.TMPDIR, TMP: env.TMPDIR,
    });
  }
  for (const name of ["HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"]) {
    const value = name === "NO_PROXY" ? "localhost,127.0.0.1,::1" : "http://127.0.0.1:1";
    env[name] = env[name.toLowerCase()] = value;
  }
  return env;
}

function codexEnv(home) {
  return { ...fixtureEnv(home), CODEX_HOME: home, OPENAI_API_KEY: "wrong-personal-key" };
}

module.exports = { fixtureEnv, codexEnv, gitEnv };
