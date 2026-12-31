const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { execFileSync, spawn } = require("node:child_process");
const { once } = require("node:events");
const { setTimeout: sleep } = require("node:timers/promises");
const { scenarios, summarize } = require("./fixtures/room-prompt.cjs");

const model = process.env.AICAT_TEST_MODEL;
if (!model || !process.env.AICAT_TEST_PROVIDER_URL || !process.env.AICAT_TEST_PROVIDER_KEY)
  throw Error("Set AICAT_TEST_PROVIDER_URL, AICAT_TEST_PROVIDER_KEY and AICAT_TEST_MODEL for real-model regression");
const base = execFileSync("git", ["rev-parse", "--verify", "--end-of-options",
  (process.env.AICAT_PROMPT_BASE || "origin/main") + "^{commit}"], { encoding: "utf8" }).trim();
const root = fs.mkdtempSync(path.join(os.tmpdir(), "aicat-prompt-"));
const output = fs.mkdtempSync("build/prompt-");
const codex = execFileSync(process.env.AICAT_CODEX_BINARY || "codex", ["--version"], {
  env: require("./lib/cli-env.cjs").codexEnv(root), encoding: "utf8",
}).trim();
const candidate = execFileSync("git", ["rev-parse", "HEAD"], { encoding: "utf8" }).trim();
const dirty = execFileSync("git", ["status", "--porcelain"]).length > 0;
const report = { base, candidate, dirty, model, codex, passed: false, results: [] };
const save = () => fs.writeFileSync(output + "/report.json", JSON.stringify(report, null, 2) + "\n", { mode: 0o600 });

// Use the same harness, CLI and frontend assets for both Go binaries.
function build() {
  const options = { stdio: "inherit", env: { ...process.env, AICAT_TEST_PROVIDER_KEY: undefined } };
  const current = path.join(root, "current");
  for (const f of ["e2e/room-attachments.cjs", "e2e/fixtures", "e2e/lib"])
    fs.cpSync(f, path.join(current, f), { recursive: true });
  execFileSync("make", ["prompt-build"], options);
  fs.cpSync("bin/channel-host", path.join(current, "bin/channel-host"), { recursive: true });
  fs.copyFileSync("bin/aicat-e2e", path.join(current, "bin/aicat-e2e"));
  const archive = path.join(root, "base.tar");
  execFileSync("git", ["archive", "-o", archive, base], options);
  execFileSync("tar", ["-xf", archive, "-C", root], options);
  fs.cpSync("ui/dist-e2e", path.join(root, "ui/dist-e2e"), { recursive: true });
  fs.cpSync("bin/channel-host", path.join(root, "bin/channel-host"), { recursive: true });
  execFileSync("make", ["-C", root, "-f", path.resolve("Makefile"), "-o", "ui/dist-e2e/index.html",
    "-o", "bin/channel-host/.ready", "prompt-build"], options);
  // Older revisions select the CLI from messageExecution instead of an installed Agent.
  function target(src, dir) {
    const configured = fs.readFileSync(path.join(src, "internal/config/config.go"), "utf8").includes('yaml:"codexBinary,');
    const layout = fs.existsSync(path.join(src, "internal/home/home.go")) ? "current" : "legacy";
    return { binary: path.join(dir, "bin/aicat-e2e"), layout, launcher: configured ? "configured" : "managed" };
  }
  return { base: target(root, root), candidate: target(".", current) };
}

async function run(job, { binary, launcher, layout }) {
  const { version, kind, name, round } = job;
  const id = [version, kind, name, round].join("-");
  const dir = path.join(root, id);
  const child = spawn(process.execPath, [path.join(root, "current/e2e/room-attachments.cjs"), binary, dir, "prompt", kind, name, launcher, layout],
    { detached: true, stdio: ["ignore", "ignore", "inherit"] });
  const timer = setTimeout(() => process.kill(-child.pid, "SIGKILL"), 360000);
  const [code] = await once(child, "exit").finally(() => clearTimeout(timer));
  const file = path.join(dir, "report.json");
  const r = fs.existsSync(file) ? JSON.parse(fs.readFileSync(file)) : { error: "No report, exit " + code };
  const usage = path.join(dir, "home", layout === "legacy" ? "" : "state", "usage.jsonl");
  const served = fs.existsSync(usage) && fs.readFileSync(usage, "utf8").split("\n").filter(Boolean)
    .map(JSON.parse).some(i => i.status === 200 && i.model === model && i.out > 0);
  const valid = !!(served && r.realModel && r.codex === codex && r.name === name && r.kind === kind && r.replies);
  const passed = valid && code === 0 && r.passed === true;
  const { firstMs, followMs, finishMs, cancelMs, activity, inputs, replies, calls, delegations, binarySHA256, project } = r;
  report.results.push({ ...job, valid, passed, firstMs, followMs, finishMs, cancelMs, activity, delegations, inputs, replies, calls, binarySHA256, project,
    error: passed ? undefined : r.error || "Missing successful model call or mismatched report" });
  save();
  console.log(passed ? "PASS" : "FAIL", id, firstMs ?? "-", followMs ?? "", finishMs ?? "");
  if (name === "solo") console.log("OBSERVE", id, "用户要求不委派，实际委派次数", valid ? delegations : "未知");
  fs.rmSync(dir, { recursive: true, force: true });
}

async function main() {
  console.log("Prompt regression", base, model, codex, output);
  save();
  const binaries = build();
  const jobs = [];
  for (const name of scenarios) {
    for (let round = 1; round <= (name === "long" ? 3 : 1); round++) {
      for (const kind of ["group", "direct"]) {
        if (kind === "direct" && name === "quiet") continue;
        for (const version of ["base", "candidate"]) jobs.push({ version, kind, name, round });
      }
    }
  }
  const count = jobs.length;
  async function worker(delay) {
    await sleep(delay);
    while (jobs.length) {
      const job = jobs.shift();
      await run(job, binaries[job.version]);
    }
  }
  await Promise.all([0, 4000, 8000, 12000, 16000, 20000].map(worker));
  report.summary = summarize(report.results);
  report.passed = report.results.length === count && report.results.every(r => r.valid && (r.version === "base" || r.passed));
  save();
  console.table(report.summary);
  console.log("Report:", output + "/report.json");
  if (!report.passed) process.exitCode = 1;
}

main().finally(() => fs.rmSync(root, { recursive: true, force: true }));
