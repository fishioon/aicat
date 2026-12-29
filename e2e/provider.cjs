const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const { runE2E, sleep, setLocale } = require("./lib/harness.cjs");
const { textRequest } = require("./fixtures/http.cjs");

const KEY = "sk-ant-e2e-HELD-BY-AICAT-9f3a";
const SAVED_KEY = "sk-saved-e2e-HELD-BY-AICAT-71c2";
const WRONG_KEY = "nc_ai_another-vendors-key-0000";
const AGENT_KEY = "agent-placeholder-must-not-leave";
const PNG_1PX = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aD1sAAAAASUVORK5CYII=", "base64");

function call(port, url, { method = "GET", body = "", headers = {} } = {}) {
  return new Promise((resolve, reject) => {
    const r = http.request({ host: "127.0.0.1", port, path: url, method, headers }, (res) => {
      const chunks = [];
      res.on("data", (b) => chunks.push({ at: Date.now(), text: String(b) }));
      res.on("end", () => resolve({ status: res.statusCode, headers: res.headers, chunks, text: chunks.map((c) => c.text).join("") }));
    });
    r.on("error", reject);
    r.end(body);
  });
}

async function runCoreProvider(mode) {
  const seen = [], iconSeen = [];
  let modelListStatus = 200;
  const messages = () => seen.filter((s) => s.url.startsWith("/v1/messages"));
  const iconSite = http.createServer((req, res) => {
    iconSeen.push({ url: req.url, headers: req.headers });
    if (req.url === "/v1/models") {
      const ok = req.headers.authorization === "Bearer " + KEY;
      res.writeHead(ok ? 200 : 401, { "Content-Type": "application/json" });
      return res.end(ok ? '{"data":[{"id":"icon-test"}]}' : '{"error":{"message":"bad key"}}');
    }
    if (req.headers.host.startsWith("localhost:") || req.url === "/favicon.ico") {
      res.writeHead(404, { "Content-Type": "text/html" }); return res.end("no icon");
    }
    if (req.url === "/site.png?v=1") { res.writeHead(200, { "Content-Type": "image/png" }); return res.end(PNG_1PX); }
    res.writeHead(200, { "Content-Type": "text/html" }); res.end('<link rel="icon" href="/site.png?v=1">');
  });
  await new Promise((r) => iconSite.listen(0, "127.0.0.1", r));
  const iconPort = iconSite.address().port;

  try {
    await runE2E({
      scenario: "provider" + (mode === "default" ? "" : "-" + mode),
      config: "traffic:\n  recording: true\nextensions:\n  traffic:\n    enabled: true\n",
      autoLaunch: false,
      upstream: (req, res) => {
        const chunks = [];
        req.on("data", (b) => chunks.push(b));
        req.on("end", async () => {
          seen.push({ url: req.url, headers: req.headers, body: Buffer.concat(chunks).toString() });
          if (req.method === "GET" && req.url === "/favicon.ico") {
            assert.equal(req.headers.authorization, undefined);
            assert.equal(req.headers["x-api-key"], undefined);
            res.writeHead(200, { "Content-Type": "image/png" }); return res.end(PNG_1PX);
          }
          if (req.headers["x-api-key"] !== KEY && req.headers.authorization !== "Bearer " + KEY && req.headers.authorization !== "Bearer " + SAVED_KEY) {
            res.writeHead(401, { "Content-Type": "application/json" }); return res.end('{"error":{"message":"bad key"}}');
          }
          if (req.method === "GET") {
            const found = req.url === "/v1/models";
            res.writeHead(found ? modelListStatus : 404, { "Content-Type": "application/json" });
            return res.end(found ? JSON.stringify({
              data: req.headers.authorization === "Bearer " + SAVED_KEY
                ? [{ id: "saved-test" }, { id: "saved-other" }]
                : [{ id: "claude-test" }, { id: "claude-other", supported_endpoints: ["/chat/completions"] }],
            }) : "{}");
          }
          if (req.url.startsWith("/v1/responses")) {
            res.writeHead(422, { "Content-Type": "application/json", "X-Upstream-Error": "unsupported-api" });
            return res.end('{"error":{"message":"Responses is not supported","type":"unsupported_api"}}');
          }
          res.writeHead(200, { "Content-Type": "text/event-stream" });
          res.write('event: message_start\ndata: {"type":"message_start","message":{"model":"claude-test","usage":{"input_tokens":120,"cache_read_input_tokens":300,"cache_creation_input_tokens":30,"output_tokens":1}}}\n\n');
          await sleep(400);
          res.write('event: content_block_delta\ndata: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}\n\n');
          res.end('event: message_delta\ndata: {"type":"message_delta","usage":{"output_tokens":45}}\n\nevent: message_stop\ndata: {"type":"message_stop"}\n\n');
        });
      },
    }, async ({ page, home, proxyPort: port, fixturePort: fixture, launch, shot, state, check, wait }) => {
      const secrets = path.join(home, "credentials/providers.json");
      const fixtureUrl = `http://127.0.0.1:${fixture}/v1`;
      fs.mkdirSync(path.dirname(secrets), { mode: 0o700, recursive: true });
      fs.mkdirSync(path.join(home, "state"), { mode: 0o700, recursive: true });
      fs.appendFileSync(path.join(home, "aicat.yaml"), `providers: [{id: openai, name: OpenAI, baseUrl: "${fixtureUrl}", credential: openai}]\n`);
      fs.writeFileSync(secrets, JSON.stringify({ openai: {baseUrl: fixtureUrl, key: SAVED_KEY} }), { mode: 0o600 });
      fs.writeFileSync(path.join(home, "state/provider-models.json"), "null");
      if (mode === "overview-provider") {
        fs.writeFileSync(path.join(home, "state/usage.jsonl"), ["", "removed-provider", "openai"].map((p) => JSON.stringify({
          t: new Date().toISOString(), provider: p, agent: "codex", model: "sample-model", api: "responses", status: 200, in: 100, ms: 100,
        })).join("\n") + "\n", { mode: 0o600 });
      }
      await launch();
      const switchTheme = async (theme) => { await setLocale(page, null, theme); await page.locator("#history-back").click(); };
      const message = (model = "anthropic/claude-test") => call(port, "/v1/messages?beta=true", {
        method: "POST", body: `{"model":"${model}","stream":true}`,
        headers: { "Content-Type": "application/json", "x-api-key": AGENT_KEY, Authorization: "Bearer " + AGENT_KEY, "anthropic-version": "2023-06-01", "User-Agent": "claude-cli/2.1.0 (external, cli)" },
      });

      if (mode === "appearance") {
        const row = page.locator('#module-sidebar [data-provider-id="openai"]');
        await row.waitFor();
        assert.equal(await row.locator(".provider-icon svg").count(), 1);
        assert.equal((await row.locator(".provider-icon").boundingBox()).width, 16);
        await shot("provider-default-icon-list-light");
        await row.click();
        const detailIcon = page.locator(".provider-heading .provider-icon svg");
        assert.equal(await detailIcon.count(), 1);
        const bounds = await detailIcon.boundingBox();
        assert(bounds.width > 0 && bounds.height > 0);
        assert.equal((await page.locator(".provider-heading .provider-icon").boundingBox()).width, 20);
        await shot("provider-default-icon-detail-light");
        await page.locator("#home-overview").click();
        await page.locator("#connect-provider").click();
        assert.equal(await page.locator("#provider .provider-icon").count(), 0);
        const boxes = await Promise.all(["#provider-name", "#provider-url", "#provider-key"].map((s) => page.locator(s).boundingBox()));
        assert(boxes.every((b) => b.x === boxes[0].x && b.width === boxes[0].width));
        await shot("provider-add-no-icon-light");
        await switchTheme("dark");
        assert.equal(await page.locator("#provider .provider-icon").count(), 0);
        await shot("provider-add-no-icon-dark");
        assert.equal(seen.length, 0, "viewing must not fetch models or icons");
        check("appearance & read-only view");
        return;
      }

      if (mode === "overview-provider") {
        const rows = page.locator("#overview-providers .provider");
        await wait(async () => (await rows.count()) === 3);
        for (const row of [rows.filter({ hasText: "未关联供应商" }), rows.filter({ hasText: "removed-provider" })]) {
          assert.equal(await row.evaluate((el) => el.tagName), "DIV");
          assert.equal(await row.locator("button, a").count(), 0);
          assert(!(await row.locator(".who").innerText()).trim().startsWith("·"));
          await row.click(); await page.locator("#overview").waitFor();
          assert.equal(await page.locator("#provider").count(), 0);
        }
        await shot("overview-provider-statistics-light");
        await switchTheme("dark");
        await shot("overview-provider-statistics-dark");
        const linked = rows.filter({ hasText: "OpenAI" });
        assert.equal(await linked.evaluate((el) => el.tagName), "BUTTON");
        await linked.click();
        await page.locator(".provider-heading", { hasText: "OpenAI" }).waitFor();
        assert.equal(await page.locator("#provider-name").inputValue(), "OpenAI");
        assert.equal(seen.length, 0, "viewing statistics must not fetch upstream");
        check("overview provider statistics & navigation");
        return;
      }

      if (mode === "model-path") {
        const requests = () => seen.filter((r) => r.headers.authorization || r.headers["x-api-key"]);
        const failSave = async (base, key, expectedPath, msg) => {
          seen.length = 0;
          await page.locator("#provider-url").fill(base);
          await page.locator("#provider-key").fill(key);
          await page.locator("#provider-save").click();
          await page.locator("#provider-status.bad", { hasText: msg }).waitFor();
          assert.deepEqual(requests().map((r) => r.url), [expectedPath]);
          assert.equal((await state()).providers.length, 1);
        };
        await page.locator("#connect-provider").click();
        await page.locator("#provider-name").fill("Model Path");
        await failSave(`http://127.0.0.1:${fixture}`, KEY, "/models", "没有模型列表");
        await shot("root-models-error");
        await failSave(`http://127.0.0.1:${fixture}/tenant/api/`, KEY, "/tenant/api/models", "没有模型列表");
        await failSave(`http://127.0.0.1:${fixture}/v1`, WRONG_KEY, "/v1/models", "拒绝了这把密钥");
        seen.length = 0;
        await page.locator("#provider-url").fill(`http://127.0.0.1:${fixture}/v1/`);
        await page.locator("#provider-key").fill(KEY);
        await page.locator("#provider-save").click();
        await page.locator("#provider-status.ok").waitFor();
        const saved = (await state()).providers.find((p) => p.id === "model-path");
        assert.equal(saved.baseUrl, `http://127.0.0.1:${fixture}/v1`);
        assert.equal(saved.models.source, saved.baseUrl + "/models");
        assert.equal(saved.models.models.length, 2);
        assert.deepEqual(requests().map((r) => r.url), ["/v1/models"]);
        await shot("configured-base-success");
        seen.length = 0;
        await page.locator("#provider-sync").click();
        await wait(async () => (await state()).providers.find((p) => p.id === saved.id).models.syncedAt !== saved.models.syncedAt);
        await page.locator("#provider-status.ok").waitFor();
        assert.deepEqual(requests().map((r) => r.url), ["/v1/models"]);
        modelListStatus = 503; seen.length = 0;
        await page.locator("#provider-sync").click();
        await page.locator("#provider-status.warn").waitFor();
        const failed = (await state()).providers.find((p) => p.id === saved.id);
        assert.match(failed.models.error, /503/);
        assert.equal(failed.baseUrl, saved.baseUrl);
        assert.deepEqual(failed.models.models, saved.models.models);
        assert.deepEqual(requests().map((r) => r.url), ["/v1/models"]);
        await shot("sync-error-keeps-models");
        check("model-path validation and sync");
        return;
      }

      // Default full provider scenario
      assert.equal((await message()).status, 400);
      assert.equal(messages().length, 0);
      check("unsaved provider not routed");

      await page.locator('#module-sidebar [data-provider-id="openai"]').waitFor();
      await page.waitForTimeout(650);
      assert.equal(seen.length, 0);
      await page.locator('#module-sidebar [data-provider-id="openai"]').click();
      await page.locator("#provider-sync").click();
      await page.locator("#provider-status.ok").waitFor();
      await page.locator("#home-overview").click();
      await wait(async () => (await state()).providers[0]?.models.models.length === 2);
      const savedProvider = (await state()).providers[0];
      assert.deepEqual([savedProvider.id, savedProvider.name, savedProvider.baseUrl], ["openai", "OpenAI", `http://127.0.0.1:${fixture}/v1`]);
      assert.equal(JSON.parse(fs.readFileSync(secrets)).openai.key, SAVED_KEY);
      await page.reload();
      await page.locator('#module-sidebar [data-provider-id="openai"]').waitFor();
      assert.equal(await page.locator("#usage-tokens").count(), 0);
      await shot("provider-no-calls-light");
      await switchTheme("dark"); await shot("provider-no-calls-dark"); await switchTheme("light");
      await page.locator('#module-sidebar [data-provider-id="openai"]').click();
      assert.equal(await page.locator("#provider-name").inputValue(), "OpenAI");
      assert.equal(await page.locator("#provider-models input[type=checkbox]").count(), 2);
      await page.locator("#home-overview").click();
      check("read-only startup, explicit sync, reload persistence");

      const chat = await call(port, "/v1/chat/completions", { method: "POST", body: '{"model":"openai/gpt-x","n":1}', headers: { Authorization: "Bearer " + AGENT_KEY } });
      assert.equal(chat.status, 200);
      assert.equal(seen.at(-1).url, "/v1/chat/completions");
      assert.equal(seen.at(-1).body, '{"model":"gpt-x","n":1}');
      assert.equal(seen.at(-1).headers.authorization, "Bearer " + SAVED_KEY);
      assert.equal(seen.at(-1).headers["x-api-key"], undefined);
      const mismatch = await message("openai/claude-test");
      assert.equal(mismatch.status, 401);
      assert.equal(seen.at(-1).url, "/v1/messages?beta=true");
      assert.equal(seen.at(-1).headers["x-api-key"], SAVED_KEY);
      assert.equal(seen.at(-1).headers.authorization, undefined);
      const reached = seen.length;
      assert.equal((await message("nobody-has-this")).status, 400);
      for (const [u, st] of [["/v1/embeddings", 404], ["/openai/v1/chat/completions", 404], ["/p/openai/chat/completions", 404]]) {
        assert.equal((await call(port, u, { method: "POST", body: '{"model":"openai/gpt-x"}' })).status, st, u);
      }
      assert.equal(seen.length, reached);
      await call(port, "/v1/chat/completions", { method: "POST", body: '{"model":"openai/gpt-x","stream":true}' });
      assert.deepEqual(JSON.parse(seen.at(-1).body), { model: "gpt-x", stream: true, stream_options: { include_usage: true } });
      check("routing, auth relay, unknown/old path rejection");

      await page.locator("#connect-provider").click();
      assert.equal(await page.locator("#provider-presets, #provider-protocol-openai, #provider-id, #provider-snippet, #provider .steps").count(), 0);
      assert.equal(await page.locator("#provider input").count(), 3);
      assert.equal(await page.locator("#provider-models").count(), 0);
      assert.equal(await page.locator("#provider-name").inputValue(), "");
      assert.equal(await page.locator("#provider-url").inputValue(), "");
      const boxes = await Promise.all(["#provider-name", "#provider-url", "#provider-key"].map((s) => page.locator(s).boundingBox()));
      assert(boxes.every((b) => b.x === boxes[0].x && b.width === boxes[0].width));
      await shot("provider-add-light");
      await page.locator("#provider-name").fill("Anthropic");
      assert.equal(await page.locator("#provider-save").isDisabled(), true);

      await page.locator("#provider-url").fill("http://example.com");
      await page.locator("#provider-key").fill(KEY);
      await page.locator("#provider-save").click();
      await page.locator("#provider-status.bad", { hasText: "https" }).waitFor();
      assert(!fs.readFileSync(secrets, "utf8").includes(KEY));
      assert.equal((await state()).providers.length, 1);

      const anthropic = async () => (await state()).providers.find((p) => p.id === "anthropic");
      const refused = async (u, k, why) => {
        await page.locator("#provider-url").fill(u); await page.locator("#provider-key").fill(k);
        await page.locator("#provider-save").click();
        await page.locator("#provider-status.bad", { hasText: why }).waitFor();
        assert.equal((await state()).providers.length, 1);
        assert(!fs.readFileSync(secrets, "utf8").includes(k));
        assert.equal((await message()).status, 400);
      };
      await refused(`http://127.0.0.1:${fixture}/`, WRONG_KEY, "拒绝了这把密钥");
      const details = page.locator("#provider-status details");
      assert.equal(await details.locator("pre").isVisible(), false);
      await details.locator("summary").click();
      assert.match(await details.locator("pre").innerText(), /401/);
      await details.locator("summary").click();
      await shot("provider-refused-light");
      await refused(`http://127.0.0.1:${fixture}/nolist`, KEY, "没有模型列表");
      check("form validation, plain http & refused key rejection");

      await page.locator("#provider-url").fill(`http://127.0.0.1:${fixture}/v1/`);
      await page.locator("#provider-key").fill(KEY);
      await page.locator("#provider-save").click();
      await wait(async () => (await anthropic())?.models.models.length === 2);
      await page.locator("#provider-status.ok").waitFor();
      const { id, name, baseUrl, keyHint } = await anthropic();
      assert.deepEqual({ id, name, baseUrl, keyHint }, { id: "anthropic", name: "Anthropic", baseUrl: `http://127.0.0.1:${fixture}/v1`, keyHint: "9f3a" });
      assert.equal(await page.locator("#provider-key").inputValue(), "");
      await page.locator(".provider-heading .provider-icon img").waitFor();
      assert.match(await page.locator(".provider-heading .provider-icon img").getAttribute("src"), /^data:image\/png;base64,/);
      assert(await page.locator(".provider-heading .provider-icon img").evaluate((img) => img.complete && img.naturalWidth > 0));
      const publicIcons = seen.filter((s) => s.url === "/favicon.ico");
      assert(publicIcons.length > 0 && publicIcons.every((s) => !s.headers.authorization && !s.headers["x-api-key"]));
      await shot("provider-saved-light");
      await page.locator("#home-overview").click();
      const connected = page.locator('#module-sidebar [data-provider-id="anthropic"]');
      await connected.waitFor();
      assert.match(await connected.innerText(), /2\/2/);
      await page.locator("#usage-period-7d").click(); await connected.waitFor();
      await page.locator("#usage-period-today").click(); await connected.click();
      assert.equal(await page.locator("#provider-name").inputValue(), "Anthropic");
      await page.locator("#provider-models-enabled").waitFor();

      await page.locator("#home-overview").click();
      await page.locator('#module-sidebar [data-provider-id="openai"]').click();
      await page.locator("#home-overview").click();
      await page.locator('#module-sidebar [data-provider-id="anthropic"]').click();
      await page.locator("#history-back").click(); await page.locator("#overview").waitFor();
      await page.locator("#history-back").click(); await page.locator("#provider").waitFor();
      assert.equal(await page.locator("#provider-name").inputValue(), "OpenAI");
      await page.locator("#history-forward").click(); await page.locator("#history-forward").click();
      assert.equal(await page.locator("#provider-name").inputValue(), "Anthropic");
      assert.equal(fs.statSync(secrets).mode & 0o777, 0o600);
      assert(fs.readFileSync(secrets, "utf8").includes(KEY));
      assert(!fs.readFileSync(path.join(home, "aicat.yaml"), "utf8").includes(KEY));
      assert(!JSON.stringify(await state()).includes(KEY));
      assert(!(await page.content()).includes(KEY));
      check("save, icon discovery, history, 0600 secrets");

      const answer = await message();
      assert.equal(answer.status, 200);
      assert.match(answer.text, /message_start[\s\S]*message_stop/);
      assert(answer.chunks.at(-1).at - answer.chunks[0].at >= 200, "streamed response was buffered");
      const sent = messages().at(-1);
      assert(seen.find((s) => s.url === "/v1/models" && s.headers["x-api-key"] === KEY));
      assert.equal(sent.url, "/v1/messages?beta=true");
      assert.equal(sent.headers["x-api-key"], KEY);
      assert.equal(sent.headers.authorization, undefined);
      assert.equal(sent.headers["anthropic-version"], "2023-06-01");
      assert.equal(sent.body, '{"model":"claude-test","stream":true}');
      assert.equal((await message("claude-test")).status, 200);
      assert.equal(messages().at(-1).headers["x-api-key"], KEY);
      const ids = async (headers) => JSON.parse((await call(port, "/v1/models", { headers })).text).data.map((m) => m.id);
      const allIds = ["openai/saved-test", "openai/saved-other", "anthropic/claude-test", "anthropic/claude-other"];
      assert.deepEqual(await ids({ "anthropic-version": "2023-06-01" }), allIds);
      assert.deepEqual(await ids({}), allIds);

      const ticks = page.locator("#provider-models input[type=checkbox]");
      assert.equal(await ticks.count(), 2);
      assert.match(await page.locator("#provider-models-enabled").innerText(), /已启用 2 \/ 2/);
      await ticks.first().uncheck();
      await wait(async () => (await anthropic()).enabled.join() === "claude-other");
      assert.equal((await anthropic()).picked, true);
      assert.match(fs.readFileSync(path.join(home, "aicat.yaml"), "utf8"), /disabled:\s*- claude-test/);
      assert.deepEqual(await ids({ "anthropic-version": "2023-06-01" }), ["openai/saved-test", "openai/saved-other", "anthropic/claude-other"]);
      assert.equal((await message("claude-test")).status, 400);
      assert.equal((await message("anthropic/claude-test")).status, 200);
      await page.locator("#provider-models-none").click();
      await wait(async () => (await anthropic()).enabled.length === 0);
      assert.deepEqual(await ids({ "anthropic-version": "2023-06-01" }), ["openai/saved-test", "openai/saved-other"]);
      await page.locator("#provider-models-filter").fill("other");
      assert.equal(await ticks.count(), 1);
      await page.locator("#provider-models-all").click();
      await wait(async () => (await anthropic()).enabled.join() === "claude-other");
      await page.locator("#provider-models-filter").fill("");
      await shot("provider-models-picked-light");
      await page.locator("#provider-models-all").click();
      await wait(async () => (await anthropic()).enabled.length === 2);
      assert.equal((await message("claude-test")).status, 200);
      check("streaming, merged models, model picker");

      const beforeResponses = seen.length;
      const unsupported = await call(port, "/v1/responses?beta=true", {
        method: "POST", body: '{"model":"anthropic/claude-other","input":"hi"}',
        headers: { Authorization: "Bearer " + AGENT_KEY, "x-api-key": AGENT_KEY },
      });
      assert.equal(unsupported.status, 422);
      assert.equal(unsupported.headers["x-upstream-error"], "unsupported-api");
      assert.equal(unsupported.text, '{"error":{"message":"Responses is not supported","type":"unsupported_api"}}');
      assert.equal(seen.length, beforeResponses + 1);
      assert.equal(seen.at(-1).headers.authorization, "Bearer " + KEY);
      assert.equal(seen.at(-1).headers["x-api-key"], undefined);
      assert.equal(seen.at(-1).url, "/v1/responses?beta=true");
      assert.deepEqual(JSON.parse(seen.at(-1).body), { model: "claude-other", input: "hi" });
      assert.equal((await call(port, "/v1/chat/completions", { method: "POST", body: '{"model":"anthropic/claude-other","messages":[]}' })).status, 200);
      assert.equal(seen.at(-1).headers.authorization, "Bearer " + KEY);
      assert.equal((await call(port, "/v1/messages", { method: "POST", headers: { Origin: "https://evil.invalid" } })).status, 403);

      const items = JSON.parse((await call(port, "/api/traffic")).text).items;
      const item = items.find((r) => r.url.includes("/v1/messages") && r.statusCode === 200);
      assert(item && item.state === "completed" && item.contentType === "text/event-stream");
      const record = (await call(port, "/api/traffic/" + item.id)).text;
      assert(!record.includes(KEY) && !record.includes(AGENT_KEY));
      const parsed = JSON.parse(record);
      assert.deepEqual(parsed.requestReceived.headers["X-Api-Key"], ["[aicat]"]);
      assert.equal(parsed.requestSent, undefined);
      assert.equal((await call(port, "/api/bodies/" + parsed.requestReceived.body.id)).text, '{"model":"claude-test","stream":true}');
      assert.match((await call(port, "/api/bodies/" + parsed.responseSent.body.id)).text, /message_stop/);
      await page.locator("#nav-traffic").click();
      await page.locator(`.traffic-row[data-id="${item.id}"]`).click();
      await page.locator('[data-side="response"] [data-view="events"]').click();
      await page.locator(".events li").nth(1).waitFor();
      assert(!(await page.content()).includes(KEY));
      await shot("provider-traffic-light");
      check("responses error relay, CORS denial, redacted traffic");

      const usage = async () => JSON.parse((await call(port, "/api/usage?period=today")).text);
      const held = await wait(async () => { const p = (await usage()).providers.find((g) => g.key === "anthropic"); return p?.requests >= 3 && p; });
      const calls = held.input / 120;
      assert(Number.isInteger(calls) && calls >= 3 && held.name === "Anthropic");
      assert.deepEqual([held.cacheRead, held.cacheWrite, held.output], [300 * calls, 30 * calls, 45 * calls]);
      assert(held.ttftMs >= 300, "first token time " + held.ttftMs);
      const summary = await usage();
      assert(summary.agents.some((a) => a.name === "Claude Code") && summary.models.some((m) => m.key === "claude-test"));
      const ledger = path.join(home, "state/usage.jsonl");
      assert.equal(fs.statSync(ledger).mode & 0o777, 0o600);
      const lines = fs.readFileSync(ledger, "utf8");
      assert(!lines.includes(KEY) && !lines.includes(AGENT_KEY));
      assert.equal((await call(port, "/api/usage?period=1y")).status, 400);
      await page.locator("#nav-overview").click();
      await wait(async () => (await page.locator("#usage-tokens").innerText()).trim() !== "0");
      await page.locator("#overview-providers").getByText("Anthropic").waitFor();
      await page.locator("#overview-agents").getByText("Claude Code").waitFor();
      await page.locator("#usage-period-7d").click(); await page.locator("#usage-period-7d[aria-checked=true]").waitFor();
      await page.locator("#usage-period-today").click();
      await shot("provider-usage-light");
      const originalSize = page.viewportSize();
      await page.setViewportSize({width: 900, height: 600});
      await page.locator(".uc-col").first().focus();
      const tip = page.getByRole("tooltip");
      for (const key of ["End", "Home"]) {
        await page.keyboard.press(key);
        const bounds = await tip.boundingBox();
        const plot = await page.locator(".uc-plot").boundingBox();
        assert(bounds && bounds.x >= plot.x - 1 && bounds.x + bounds.width <= plot.x + plot.width + 1);
      }
      await page.keyboard.press("Tab");
      await tip.waitFor({state:"hidden"});
      await page.setViewportSize(originalSize);

      const row = page.locator(".provider").filter({ hasText: "Anthropic" });
      await row.first().waitFor();
      const manage = row.getByText("管理");
      await ((await manage.count()) ? manage : row).first().click();
      await page.locator("#provider-url").fill(`http://localhost:${fixture}/v1`);
      assert(await page.locator("#provider-save").isDisabled());
      await page.locator("#provider-key").fill(KEY);
      await page.locator("#provider-save").click();
      await wait(async () => (await anthropic()).baseUrl === `http://localhost:${fixture}/v1`);
      assert.equal((await message()).status, 200);
      assert.equal(messages().at(-1).headers["x-api-key"], KEY);

      await page.locator("#provider-delete").click(); await page.locator("#dialog").waitFor();
      await page.keyboard.press("Escape"); await page.locator("#dialog").waitFor({ state: "hidden" });
      assert.equal(await page.evaluate(() => document.activeElement?.id), "provider-delete");
      await page.locator("#provider-delete").click();
      assert.match(await page.locator("#dialog-title").innerText(), /Anthropic/);
      await page.locator("#dialog button.danger").filter({ hasText: "移除 Anthropic" }).click();
      await wait(async () => (await state()).providers.length === 1);
      await page.locator("#overview").waitFor();
      assert.equal(await page.locator('#module-sidebar [data-provider-id="anthropic"]').count(), 0);
      await page.locator('#module-sidebar [data-provider-id="openai"]').waitFor();
      assert(!fs.readFileSync(secrets, "utf8").includes(KEY));
      const beforeDel = messages().length;
      assert.equal((await message()).status, 400);
      assert.equal(messages().length, beforeDel);

      for (const expected of ["localhost", "localhost-2"]) {
        await page.locator("#connect-provider").click();
        await page.locator("#provider-name").fill("我的中转站");
        await page.locator("#provider-url").fill(`http://localhost:${fixture}/v1`);
        await page.locator("#provider-key").fill(KEY);
        await page.locator("#provider-save").click();
        await page.locator("#provider-status.ok").waitFor();
        assert((await state()).providers.some((p) => p.id === expected && p.name === "我的中转站"));
        await page.locator("#provider-name").fill("改名后的中转站");
        await page.locator("#provider-save").click();
        await wait(async () => (await state()).providers.some((p) => p.id === expected && p.name === "改名后的中转站"));
        await page.locator("#home-overview").click();
      }
      assert.equal((await message("claude-test")).status, 400);

      await page.locator("#connect-provider").click();
      await page.locator("#provider-name").fill("Icon Timing");
      await page.locator("#provider-url").fill(`http://127.0.0.1:${iconPort}/v1`);
      await page.locator("#provider-key").fill(WRONG_KEY);
      await page.waitForTimeout(650);
      assert.equal(iconSeen.length, 0, "typing must not fetch models or icons");
      await page.locator("#provider-save").click();
      await page.locator("#provider-status.bad").waitFor();
      assert.deepEqual(iconSeen.map((r) => r.url), ["/v1/models"]);
      await page.locator("#provider-key").fill(KEY);
      await page.locator("#provider-save").click();
      await page.locator("#provider-status.ok").waitFor();
      const timing = (await state()).providers.find((p) => p.id === "icon-timing");
      assert.match(timing.icon, /^data:image\/png;base64,/);
      assert(iconSeen.findIndex((r) => r.url === "/favicon.ico") > iconSeen.findLastIndex((r) => r.url === "/v1/models"));
      assert.equal(JSON.parse(fs.readFileSync(path.join(home, "state/provider-models.json")))["icon-timing"].icon, timing.icon);
      const afterSave = iconSeen.length;
      await page.locator("#home-overview").click();
      await page.locator('#module-sidebar [data-provider-id="icon-timing"] .provider-icon img').waitFor();
      await page.reload();
      await page.locator('#module-sidebar [data-provider-id="icon-timing"] .provider-icon img').waitFor();
      await page.locator('#module-sidebar [data-provider-id="icon-timing"]').click();
      await page.waitForTimeout(650);
      assert.equal(iconSeen.length, afterSave, "viewing/reloading must only read saved data");
      await page.locator("#provider-name").fill("Icon Timing Renamed");
      await page.locator("#provider-save").click();
      await wait(async () => (await state()).providers.some((p) => p.name === "Icon Timing Renamed"));
      assert.equal(iconSeen.length, afterSave, "renaming must not fetch");
      await page.locator("#provider-sync").click();
      await wait(() => iconSeen.length === afterSave + 4);
      await page.locator("#provider-status.ok").waitFor();
      assert(iconSeen.filter((r) => r.url !== "/v1/models").every((r) => !r.headers.authorization && !r.headers["x-api-key"]));
      check("usage, edit, delete, Chinese IDs, icon timing");
    });
  } finally {
    iconSite.close();
  }
}

async function runLifecycle() {
  let release, entered = false, status = 200;
  return runE2E({
    scenario: "provider-lifecycle",
    upstream: async (req, res) => {
      if (req.url !== "/v1/models") { res.writeHead(404); return res.end(); }
      entered = true;
      await new Promise((r) => { release = r; });
      res.writeHead(status, { "Content-Type": "application/json" });
      res.end(JSON.stringify(status === 200 ? { data: [{ id: "lifecycle-model" }] } : { error: { message: "fixture unavailable" } }));
    },
  }, async ({ page, fixturePort, wait, current, shot, check }) => {
    const address = `http://127.0.0.1:${fixturePort}/v1`;
    const fill = async (name) => {
      await page.locator("#provider-name").fill(name);
      await page.locator("#provider-url").fill(address);
      await page.locator("#provider-key").fill("fixture-lifecycle-key");
    };
    try {
      await setLocale(page, "en");
      await page.locator("#nav-overview").click();
      await page.locator("#connect-provider").click();
      assert.equal(await page.locator('label[for="provider-name"]').innerText(), "Name");
      await fill("Unsaved");
      await page.locator("#history-back").click();
      await page.locator("#dialog[open]").waitFor();
      await shot("leave-confirmation");
      await page.keyboard.press("Escape");
      assert.equal(await page.locator("#provider-key").inputValue(), "fixture-lifecycle-key");
      await page.locator("#nav-messages").click();
      await page.locator("#dialog .danger").click();
      await page.locator("#history-back").click();
      assert.equal(await page.locator("#provider-key").inputValue(), "");
      assert.equal(await page.locator("#provider-name").inputValue(), "");
      check("Navigation can be cancelled without losing edits, explicit discard clears the key");
      await fill("First provider");
      await page.locator("#provider-save").click();
      await wait(() => entered);
      await page.locator("#home-overview").click();
      await page.locator("#connect-provider").click();
      await fill("My next draft");
      release();
      await wait(async () => (await current()).providers.some((p) => p.name === "First provider"));
      await page.waitForTimeout(250);
      assert.equal(await page.locator("#provider-name").inputValue(), "My next draft");
      assert.equal(await page.locator("#provider-key").inputValue(), "fixture-lifecycle-key");
      assert.equal(await page.locator("#provider-models").count(), 0);
      await shot("late-save-preserves-draft"); check("late save preserves new draft");

      status = 503; entered = false;
      await page.locator("#provider-save").click();
      await wait(() => entered);
      await page.locator("#home-overview").click();
      release();
      await page.locator("#notice.bad").waitFor();
      assert.equal((await current()).providers.length, 1);
      await shot("late-save-failure-visible"); check("late save failure visible after navigation");

      await page.locator("#connect-provider").click();
      await fill("Retry provider");
      entered = false; await page.locator("#provider-save").click(); await wait(() => entered);
      for (const s of ["#provider-name", "#provider-url", "#provider-key"]) assert(await page.locator(s).isDisabled());
      release();
      await page.locator("#provider-status.bad").waitFor();
      assert(!(await page.locator("#provider-name").isDisabled()));
      assert.equal(await page.locator("#provider-name").inputValue(), "Retry provider");
      assert.equal(await page.locator("#provider-url").inputValue(), address);
      assert.equal(await page.locator("#provider-key").inputValue(), "fixture-lifecycle-key");
      status = 200; entered = false;
      await page.locator("#provider-save").click(); await wait(() => entered); release();
      await page.locator("#provider-status.ok").waitFor();
      assert.equal(await page.locator("#provider-key").inputValue(), "");
      assert.equal((await current()).providers.length, 2);
      await shot("retry-success"); check("lock inputs during save, retain draft on failure, clear key on retry");
    } finally {
      release?.();
    }
  });
}

async function runModelState() {
  let models = ["alpha", "beta"], modelStatus = 200, failNetwork = false;
  let mode = "pass", held, holdDelete = false, deleted, selections = 0;
  const inference = [];
  return runE2E({
    scenario: "provider-model-state",
    upstream: (req, res) => {
      if (req.url.endsWith("/models")) {
        if (failNetwork) return req.socket.destroy();
        res.writeHead(modelStatus, { "Content-Type": "application/json" });
        return res.end(JSON.stringify(modelStatus === 200 ? { data: models.map((id) => ({ id })) } : { error: { message: "models unavailable" } }));
      }
      if (req.url.endsWith("/chat/completions")) {
        let body = ""; req.on("data", (c) => (body += c));
        return req.on("end", () => {
          const parsed = JSON.parse(body);
          inference.push({ url: req.url, body: parsed, auth: req.headers.authorization });
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify({ model: parsed.model }));
        });
      }
      res.writeHead(404); res.end();
    },
  }, async ({ page, proxyPort, fixturePort, current, wait, settled, shot, check }) => {
    const origin = `http://127.0.0.1:${fixturePort}`;
    const gateway = async (p, body) => {
      const { status, data } = await textRequest(proxyPort, p, {
        method: body ? "POST" : "GET",
        headers: { "Content-Type": "application/json", Authorization: "Bearer agent-key" },
        body: body ? JSON.stringify(body) : undefined,
      });
      return { status, data: JSON.parse(data) };
    };
    const tick = (id) => page.locator(`#provider-models input[type="checkbox"][value="${id}"]`);
    await page.route("**/rpc", async (route) => {
      const req = route.request().postDataJSON();
      if (req.method === "Desktop.DeleteProvider" && holdDelete) {
        const res = await route.fetch();
        await new Promise((r) => { deleted = r; });
        return route.fulfill({ response: res });
      }
      if (req.method !== "Desktop.SetProviderModels") return route.continue();
      selections++;
      if (mode === "fail") return route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ error: "Model selection interrupted" }) });
      if (mode === "hold") await new Promise((r) => { held = r; });
      return route.continue();
    });
    try {
      await setLocale(page, "zh-Hans");
      await page.locator("#nav-overview").click();
      await page.locator("#connect-provider").click();
      await page.locator("#provider-name").fill("Model provider");
      await page.locator("#provider-url").fill(origin + "/a/v1");
      await page.locator("#provider-key").fill("fixture-model-key");
      await page.locator("#provider-save").click();
      await page.locator("#provider-models").waitFor();
      await page.locator("#provider-save:not(.primary)").waitFor();
      await page.locator("#provider-name").fill("Edited provider"); await page.locator("#provider-save.primary").waitFor();
      await page.locator("#provider-name").fill("Model provider"); await page.locator("#provider-save:not(.primary)").waitFor();
      const id = (await current()).providers.find((p) => p.name === "Model provider").id;
      const saved = async () => (await current()).providers.find((p) => p.id === id);

      mode = "fail"; await tick("alpha").click();
      await page.locator("#notice", { hasText: "Model selection interrupted" }).waitFor();
      await settled();
      assert.deepEqual((await saved()).enabled, ["alpha", "beta"]);
      assert(await tick("alpha").isChecked());
      assert(await tick("alpha").evaluate((el) => document.activeElement === el));
      await shot("selection-failed");
      mode = "pass"; await tick("alpha").uncheck();
      await wait(async () => (await saved()).enabled.join() === "beta"); await settled();
      assert.equal((await gateway("/v1/chat/completions", { model: "alpha" })).status, 400);
      assert.equal((await gateway("/v1/chat/completions", { model: id + "/alpha" })).status, 200);
      assert.deepEqual(inference.at(-1), { url: "/a/v1/chat/completions", body: { model: "alpha" }, auth: "Bearer fixture-model-key" });

      mode = "hold"; await tick("alpha").check(); await wait(() => held);
      for (const s of ["#provider-models-all", "#provider-models-none", "#provider-save", "#provider-delete", "#provider-sync"]) assert(await page.locator(s).isDisabled(), s);
      assert(await tick("beta").isDisabled());
      mode = "pass"; held(); held = undefined;
      await wait(async () => (await saved()).enabled.length === 2); await settled();
      assert(await tick("alpha").isChecked());
      await page.locator("#provider-models-filter").fill("alpha");
      assert.equal(await page.locator("#provider-models-enabled").innerText(), "匹配 1 项 · 已启用 1 项");
      assert(await page.locator("#provider-models-all").isDisabled());
      await page.locator("#provider-models-none").click();
      await wait(async () => (await saved()).enabled.join() === "beta"); await settled();
      assert(await page.locator("#provider-models-none").isDisabled());
      await page.locator("#provider-models-all").click();
      await wait(async () => (await saved()).enabled.length === 2); await settled();
      await page.locator("#provider-models-filter").fill("missing model");
      assert(await page.locator("#provider-models-all").isDisabled());
      assert(await page.locator("#provider-models-none").isDisabled());
      await page.getByText("没有匹配的模型", { exact: true }).waitFor();
      const before = selections;
      await shot("models-filter-empty");
      await page.locator("#provider-models-filter").fill("");
      assert.equal(selections, before);

      await tick("alpha").uncheck();
      await wait(async () => (await saved()).enabled.join() === "beta"); await settled();
      models = ["alpha", "beta", "gamma"];
      await page.locator("#provider-sync").click();
      await wait(async () => (await saved()).models.models.length === 3);
      assert.deepEqual((await saved()).enabled, ["beta", "gamma"]);
      assert(await tick("gamma").isChecked());
      assert(!(await page.locator("#provider-status").innerText()).includes("密钥有效"));
      modelStatus = 503; await page.locator("#provider-sync").click();
      await page.locator("#provider-status.warn").waitFor();
      assert.equal((await saved()).models.models.length, 3);
      modelStatus = 401; await page.locator("#provider-sync").click();
      await wait(async () => (await saved()).models.errorKind === "auth");
      await page.locator("#provider-status.bad", { hasText: "API Key" }).waitFor();
      assert.equal((await saved()).models.models.length, 3);
      modelStatus = 200; failNetwork = true;
      await page.locator("#provider-sync").click();
      await wait(async () => (await saved()).models.errorKind === "network");
      await page.locator("#provider-status.bad", { hasText: "连不上" }).waitFor();
      assert.equal((await saved()).models.models.length, 3);
      await shot("models-network-failed");
      failNetwork = false; await page.locator("#provider-sync").click();
      await page.locator("#provider-status.ok").waitFor();
      await page.locator("#provider-key").fill("fixture-replacement-key");
      await page.locator("#provider-save").click();
      await wait(async () => (await saved()).keyHint.endsWith("-key"));
      await page.waitForFunction(() => !document.querySelector("#provider-name").disabled);
      assert.deepEqual((await saved()).enabled, ["beta", "gamma"]);
      await page.locator("#provider-url").fill(origin + "/b/v1");
      await page.locator("#provider-key").fill("fixture-replacement-key");
      await page.locator("#provider-save").click();
      await wait(async () => (await saved()).baseUrl === origin + "/b/v1");
      await page.waitForFunction(() => !document.querySelector("#provider-name").disabled);
      assert.deepEqual((await saved()).enabled, ["alpha", "beta", "gamma"]);
      assert.equal((await saved()).picked, false);
      assert.deepEqual((await gateway("/v1/models")).data.data.map((m) => m.id), models.map((m) => id + "/" + m));
      assert.equal((await gateway("/v1/chat/completions", { model: "gamma" })).status, 200);
      assert.equal(inference.at(-1).url, "/b/v1/chat/completions");
      assert.equal(inference.at(-1).auth, "Bearer fixture-replacement-key");
      check("model selection, filter, sync errors, key/url edits");

      await page.locator("#provider-models-filter").fill("beta");
      models = ["alpha"];
      await page.locator("#provider-sync").click();
      await wait(async () => (await saved()).models.models.length === 1);
      await page.locator("#provider-models-filter").fill("");
      await page.locator(".model-tools").waitFor({state:"detached"});
      await tick("alpha").uncheck();
      await wait(async () => !(await saved()).enabled.length);
      await tick("alpha").check();
      await wait(async () => (await saved()).enabled.join() === "alpha");
      check("a pending filter stays clearable after sync, a single model only needs a checkbox");

      holdDelete = true;
      await page.locator("#provider-delete").click();
      await page.locator("#dialog button.danger").click();
      await wait(() => deleted);
      await page.locator("#history-back").click();
      await page.locator("#history-back").click();
      await page.locator("#settings-general").waitFor();
      deleted(); deleted = undefined;
      await settled();
      assert.equal(await page.locator("#settings-general").count(), 1);
      assert(!(await current()).providers.some((p) => p.id === id));
      assert.equal((await gateway("/v1/chat/completions", { model: id + "/alpha" })).status, 400);
      await shot("removed-history-preserved");
      check("late provider removal preserves history navigation");
    } finally {
      held?.(); deleted?.();
    }
  });
}

const rawSub = process.argv[4] || "default";
const sub = rawSub.replace(/^--/, "");
const handlers = {
  default: () => runCoreProvider("default"),
  appearance: () => runCoreProvider("appearance"),
  "model-path": () => runCoreProvider("model-path"),
  "overview-provider": () => runCoreProvider("overview-provider"),
  lifecycle: runLifecycle,
  "model-state": runModelState,
};
const fn = handlers[sub];
if (!fn) {
  console.error(`Unknown provider subscenario: ${rawSub}. Available: ${Object.keys(handlers).join(", ")}`);
  process.exit(1);
}
fn().catch((e) => { console.error(e); process.exitCode = 1; });
