const fs = require("node:fs"), path = require("node:path");
process.env.AICAT_CODEX_MODE = "room";
let dir = __dirname;
while (!fs.existsSync(path.join(dir, "codex-agent.cjs")) && !fs.existsSync(path.join(dir, "e2e/fixtures/codex-agent.cjs")) && dir !== path.dirname(dir)) dir = path.dirname(dir);
require(fs.existsSync(path.join(dir, "codex-agent.cjs")) ? path.join(dir, "codex-agent.cjs") : path.join(dir, "e2e/fixtures/codex-agent.cjs"));
