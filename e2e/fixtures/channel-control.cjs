const fs = require("node:fs");
const path = require("node:path");
const { randomUUID, createHash } = require("node:crypto");

function accountKey(id, username) {
  return (
    "ch-" +
    createHash("sha256")
      .update(id + "\0" + username)
      .digest("hex")
  );
}

function fixtureChannel({ media, sent, me } = {}) {
  const { id } = require("./package.json").aicat;
  const dir = process.env.AICAT_STATE_DIR;
  const file = path.join(path.dirname(dir), "fixture-control.json");
  const token = randomUUID(),
    session = randomUUID();
  const profileFile = path.join(dir, "profiles.json");
  const profiles = new Map(
      fs.existsSync(profileFile)
        ? JSON.parse(fs.readFileSync(profileFile))
        : [],
    ),
    uploads = new Map(),
    queue = [];
  let waiting, username;
  const reply = Response.json;
  const server = Bun.serve({
    hostname: "127.0.0.1",
    port: 0,
    idleTimeout: 40,
    async fetch(req) {
      const url = new URL(req.url),
        auth = req.headers.get("authorization");
      const route = url.pathname;
      if (route === "/" && auth === token) {
        const q = await req.json();
        for (const p of q.presentations ??
          (q.presentation ? [q.presentation] : []))
          profiles.set(p.roomid, p);
        if (q.presentation || q.presentations)
          fs.writeFileSync(profileFile, JSON.stringify([...profiles]));
        const messages =
          q.messages ?? q.input ?? (q.message ? [q.message] : []);
        if (messages.length) {
          await new Promise((resolve) => {
            queue.push({ cursor: randomUUID(), messages, resolve });
            waiting?.();
          });
        }
        return reply({ account: username });
      }
      if (
        route === "/v1/connect" &&
        auth === "Bearer " + process.env.AICAT_TOKEN
      ) {
        username = (await req.json()).username;
        fs.writeFileSync(file, JSON.stringify({ port: server.port, token }), {
          mode: 0o600,
        });
        return reply({
          channel_id: id,
          username,
          name: id,
          token: session,
          capabilities: ["rooms", "send", "media"],
          me: { id: me || username },
        });
      }
      if (auth !== "Bearer " + session)
        return new Response(null, { status: 401 });
      if (route === "/v1/room") {
        const room = url.searchParams.get("roomid");
        const p = profiles.get(room) || {};
        const msg = queue[0]?.messages.find((m) => m.roomid === room);
        return reply({
          id: room,
          type: p.kind || msg?.room_type || "direct",
          name: p.name,
          avatar: p.avatar,
          members: Object.entries(p.members || {}).map(([id, m]) => ({
            id,
            ...m,
          })),
        });
      }
      if (route === "/v1/media") {
        if (req.method === "POST") {
          const media_id = randomUUID();
          uploads.set(media_id, Buffer.from(await req.arrayBuffer()));
          if (sent) fs.writeFileSync(path.join(dir,media_id),uploads.get(media_id));
          return reply({ media_id });
        }
        return (
          media?.(url.searchParams.get("media_id")) ??
          new Response(null, { status: 404 })
        );
      }
      if (route === "/v1/messages" && req.method === "POST") {
        const event = await req.json();
        if (
          !event.request_id ||
          (["image", "file"].includes(event.msgtype) &&
            !uploads.has(event[event.msgtype].media_id))
        )
          return new Response(null, { status: 400 });
        fs.appendFileSync(
          sent || path.join(dir, "sent.jsonl"),
          JSON.stringify(event) + "\n",
        );
        if (event.text?.content.includes("uncertain"))
          return reply({ error: "PLATFORM_UNCERTAIN" }, { status: 500 });
        return reply({ msgid: randomUUID() });
      }
      if (route !== "/v1/messages") return new Response(null, { status: 404 });
      const cursor = url.searchParams.get("cursor") || "";
      if (queue[0]?.cursor === cursor) queue.shift().resolve();
      if (!queue.length)
        await new Promise((resolve) => {
          const done = () => {
            clearTimeout(timer);
            waiting = undefined;
            req.signal.removeEventListener("abort", done);
            resolve();
          };
          const timer = setTimeout(done, 2000);
          waiting = done;
          req.signal.addEventListener("abort", done);
        });
      return reply(queue[0] || { cursor, messages: [] });
    },
  });
  fs.writeFileSync(
    process.env.AICAT_PORT_FILE,
    "http://127.0.0.1:" + server.port + "\n",
  );
  process.on("SIGTERM", () => {
    if (
      fs.existsSync(file) &&
      JSON.parse(fs.readFileSync(file)).token === token
    )
      fs.unlinkSync(file);
    process.exit(0);
  });
}

async function sendFixture(home, channel, query) {
  const { port, token } = JSON.parse(
    fs.readFileSync(
      path.join(home, "state", "channels", channel, "fixture-control.json"),
      "utf8",
    ),
  );
  const response = await fetch("http://127.0.0.1:" + port, {
    method: "POST",
    headers: { "Content-Type": "application/json", Authorization: token },
    body: JSON.stringify(query),
    signal: AbortSignal.timeout(30000),
  });
  const result = await response.json();
  if (!response.ok) throw Error(result.error);
  return result;
}

module.exports = { fixtureChannel, sendFixture, accountKey };
