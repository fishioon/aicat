const { runE2E } = require("./lib/harness.cjs");

async function main() {
  const [suite, scenario] = process.argv.slice(4);
  if (![suite, scenario].every(name => name && /^[a-z][a-z0-9-]*$/.test(name)))
    throw Error("Expected a suite and scenario");
  const entry = require("./suites/" + suite + "/" + scenario + ".cjs");
  if (typeof entry === "function") return entry();
  return runE2E({ scenario, ...entry.opts }, entry.fn);
}

main().catch(err => { console.error(err); process.exitCode = 1; });
