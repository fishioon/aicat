const fs = require("node:fs");
const path = require("node:path");
const { runE2E } = require("./lib/harness.cjs");

const names = [
  "traffic-default", "traffic-content", "traffic-lifecycle", "traffic-events", "traffic-browse",
  "follow-traffic", "control-traffic", "inspector-copy", "http-origins", "agent-traffic",
];
const entries = Object.fromEntries(names.map((n) => [n, require(`./suites/traffic/${n}.cjs`)]));
const scenarios = Object.fromEntries(names.map((n) => [n, entries[n].fn]));

async function main() {
  const name = process.argv[4];
  if (name) {
    const entry = entries[name];
    if (!entry) throw new Error(`Unknown traffic subscenario: ${name} (valid: ${names.join(", ")})`);
    return runE2E({ scenario: name, ...entry.opts }, entry.fn);
  }
  const baseRoot = path.resolve(process.argv[3] || fs.mkdtempSync("build/traffic-"));
  fs.mkdirSync(baseRoot, { recursive: true, mode: 0o700 });
  const results = {};
  for (const [key, entry] of Object.entries(entries)) {
    process.argv[3] = path.join(baseRoot, key);
    await runE2E({ scenario: key, ...entry.opts }, entry.fn);
    const sub = JSON.parse(fs.readFileSync(path.join(baseRoot, key, "report.json"), "utf8"));
    results[key] = { passed: sub.passed, error: sub.error };
  }
  const passed = Object.values(results).every((r) => r.passed);
  fs.writeFileSync(path.join(baseRoot, "report.json"), JSON.stringify({ passed, scenario: "traffic", results }, null, 2) + "\n");
  if (!passed) process.exitCode = 1;
}

module.exports = { scenarios };
if (require.main === module) main().catch((err) => { console.error(err); process.exitCode = 1; });
