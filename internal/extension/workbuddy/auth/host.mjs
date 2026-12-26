// OpenCode v1 provider hooks used by Magpie's WorkBuddy plugin. Only the
// browser flow is enabled. The desktop application's credentials stay separate.
import { readFileSync, writeFileSync, renameSync, existsSync } from "node:fs";
import { WorkBuddyAuthPlugin } from "./node_modules/@magpie-community/opencode-workbuddy-auth/opencode.mjs";

const send = (value) => process.stdout.write(JSON.stringify(value) + "\n");
const file = "account.json";
const read = () =>
  existsSync(file) ? JSON.parse(readFileSync(file, "utf8")) : null;
function save(auth) {
  writeFileSync(file + ".new", JSON.stringify(auth), { mode: 0o600 });
  renameSync(file + ".new", file);
}
const id = "workbuddy";
const client = {
  auth: {
    async set({ path, body }) {
      if (path.id !== id) throw Error();
      save(body);
    },
    async lock({ path }, fn) {
      if (path.id !== id) throw Error();
      await fn(read());
    },
  },
};
const hooks = await WorkBuddyAuthPlugin({ client });
const cfg = {};
await hooks.config(cfg);
const provider = { ...cfg.provider[id], id };

async function run() {
  const { action, model, body } = await Bun.stdin.json();
  if (action === "login") {
    const method = hooks.auth.methods.find(
      (m) => m.type === "oauth" && m.label.includes("(browser)"),
    );
    const start = await method.authorize();
    if (start.method !== "auto") throw Error();
    send({ url: start.url });
    const login = await start.callback(undefined, {
      signal: AbortSignal.timeout(295000),
    });
    if (login.type !== "success") throw Error();
    save({ ...login, type: "oauth" });
  }
  if (!read()) return send({ status: 401 });
  const models = await hooks.provider.models(provider, { auth: read() });
  const compatible = Object.entries(models).filter(
    ([, m]) =>
      m.tool_call !== false &&
      m.capabilities?.toolcall !== false &&
      m.capabilities?.input?.text !== false &&
      m.capabilities?.output?.text !== false &&
      (m.modalities?.input ?? ["text"]).includes("text") &&
      (m.modalities?.output ?? ["text"]).includes("text") &&
      !(m.api?.npm ?? m.provider?.npm ?? "").includes("anthropic"),
  );
  if (action !== "request") {
    return send({
      models: compatible.map(([model, m], i) => ({
        model,
        displayName: m.name || model,
        isDefault: i === 0,
      })),
    });
  }
  const entry = compatible.find(([key]) => key === model)?.[1];
  if (!entry) throw Error();
  const { fetch } = await hooks.auth.loader(async () => read(), provider);
  const headers = { "content-type": "application/json" };
  await hooks["chat.headers"]?.(
    {
      sessionID: crypto.randomUUID(),
      model: { ...entry, id: model, providerID: id },
    },
    { headers },
  );
  const res = await fetch(
    new URL("chat/completions", (entry.api?.url || provider.api) + "/").href,
    {
      method: "POST",
      headers,
      body: JSON.stringify({
        ...body,
        model,
        stream: true,
        stream_options: { include_usage: true },
      }),
      signal: AbortSignal.timeout(600000),
    },
  );
  send({
    status: res.status,
    stream: res.headers.get("content-type")?.includes("text/event-stream"),
  });
  if (res.ok)
    for await (const chunk of res.body) await Bun.write(Bun.stdout, chunk);
}
await run();
