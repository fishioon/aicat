const { verifyIcons, verifyAppTree, verifyListSelection } = require("./suites/shell/_helpers.cjs");

const names = [
  "shell", "settings-navigation", "command-path", "tray", "list-selection", "app-tree", "overview",
  "titlebar-navigation", "sidebar-resize", "navigation", "desktop-shell", "busy-state", "branding",
];
const scenarios = Object.fromEntries(names.map((n) => [n, require(`./suites/shell/${n}.cjs`)]));

module.exports = { verifyIcons, verifyAppTree, verifyListSelection, scenarios };

if (require.main === module) {
  const raw = process.argv[4] || "shell";
  const sub = raw === "redesign" ? "shell" : raw;
  const run = scenarios[sub];
  if (!run) {
    console.error(`Unknown shell scenario: ${sub} (available: ${names.join(", ")})`);
    process.exit(1);
  }
  run().catch((err) => { console.error(err); process.exitCode = 1; });
}
