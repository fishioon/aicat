const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
const { chromium } = require("playwright");

async function main() {
  const source = process.argv[2];
  assert(source, "Pass the extracted Codex c3db79ed303e.css path");
  const out = path.resolve(process.argv[3] || "build/codex-style-sample/source-token-check.json");
  const mappings = [
    ["--surface", "--app-color-background-surface"],
    ["--chrome", "--app-color-background-surface-under"],
    ["--ink", "--app-color-text-foreground"],
    ["--ink-2", "--app-color-text-foreground-secondary"],
    ["--ink-3", "--app-color-text-foreground-tertiary"],
    ["--line", "--app-color-border"],
    ["--line-strong", "--app-color-border-heavy"],
    ["--hover", "--color-background-secondary-ghost-hover"],
    ["--active", "--color-background-secondary-ghost-active"],
    ["--action", "--color-background-neutral-solid"],
    ["--on-action", "--color-text-neutral-solid"],
    ["--focus-ring", "--color-ring"],
  ];
  const browser = await chromium.launch({ headless: true, executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" });
  const results = [];
  try {
    for (const theme of ["light", "dark"]) {
      const values = [];
      for (const [file, column] of [[source, 1], ["ui/src/app.css", 0]]) {
        const page = await browser.newPage();
        await page.setContent(`<html data-codex-window-type="electron" data-theme="${theme}"><head></head><body><div id="probe"></div></body></html>`);
        await page.addStyleTag({ content: fs.readFileSync(file, "utf8") });
        values.push(await page.evaluate((names) => {
          const probe = document.getElementById("probe");
          return names.map((name) => {
            probe.style.backgroundColor = `var(${name})`;
            return getComputedStyle(probe).backgroundColor;
          });
        }, mappings.map((m) => m[column])));
        await page.close();
      }
      mappings.forEach(([aicat, codex], i) => results.push({ theme, aicat, codex, expected: values[0][i], actual: values[1][i], equal: values[0][i] === values[1][i] }));
    }
  } finally {
    await browser.close();
  }
  fs.mkdirSync(path.dirname(out), { recursive: true });
  fs.writeFileSync(out, JSON.stringify({ scope: "Isolated source CSS cascade, electron/default theme; not live Codex runtime", passed: results.every((r) => r.equal), results }, null, 2));
  const failures = results.filter((r) => !r.equal);
  console.log(JSON.stringify({ checks: results.length, failures }));
  assert.equal(failures.length, 0);
}
main().catch((error) => { console.error(error); process.exitCode = 1; });
