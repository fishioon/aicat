import fs from "node:fs";
import path from "node:path";
import readline from "node:readline";
import crypto from "node:crypto";
import { pathToFileURL } from "node:url";

const root = path.resolve(process.argv[2]);
const entry = process.argv[3];
const output = process.stdout.write.bind(process.stdout);
process.stdout.write = process.stderr.write.bind(process.stderr);
const emit = (value) => output(JSON.stringify({ jsonrpc: "2.0", ...value }) + "\n");
fs.mkdirSync(root, { recursive: true, mode: 0o700 });
const lockFile=path.join(root,"host.lock");
if(fs.existsSync(lockFile)) {
  const pid=Number(fs.readFileSync(lockFile,"utf8"));
  if(!Number.isInteger(pid) || pid<1) throw Error("INVALID_HOST_LOCK");
  try {process.kill(pid,0);throw Error("HOST_ALREADY_RUNNING");}
  catch(error) {if(error.code!=="ESRCH") throw error;fs.unlinkSync(lockFile);}
}
const lock=fs.openSync(lockFile,"wx",0o600);
fs.writeFileSync(lock,String(process.pid));
const pendingFile = path.join(root, "unconfirmed.json");
const pending = fs.existsSync(pendingFile)
  ? JSON.parse(fs.readFileSync(pendingFile, "utf8")) : {};
const messageReceived = "org.aicat.message.received.v1";
const presentationUpdated = "org.aicat.room.presentation.updated.v1";
const presentationsUpdated = "org.aicat.room.presentations.updated.v1";
const defaultsUpdated = "org.aicat.channel.defaults.updated.v1";
for (const { event } of Object.values(pending)) {
  if (event.type === messageReceived) delete event.data.raw_content;
}
const accounts = new Map();
const waiters = new Map();
const publishCalls = new Map();
let closing = false;

function savePending() {
  const file = pendingFile + ".next";
  const fd = fs.openSync(file, "w", 0o600);
  try { fs.writeFileSync(fd, JSON.stringify(pending)); fs.fsyncSync(fd); }
  finally { fs.closeSync(fd); }
  fs.renameSync(file, pendingFile);
  const dir = fs.openSync(root, "r");
  try { fs.fsyncSync(dir); } finally { fs.closeSync(dir); }
}

function removePending(key) {
  const record = pending[key];
  delete pending[key];
  try { savePending(); }
  catch (error) { pending[key] = record; throw error; }
}

function pushStored(record) {
  const account = accounts.get(record.accountId);
  if (!account || !account.active || account.closing || account.binding.source !== record.event.source) return;
  emit({ id: record.event.id, method: "message_push", params: {
    accountId: record.accountId, session: account.binding.session, event: record.event,
  } });
}

async function publishOnce(account, event) {
  const id = crypto.randomUUID();
  const { accountId, session } = account.binding;
  let timeout;
  let abort;
  try {
    return await new Promise((resolve, reject) => {
      abort = () => reject(Error("ACCOUNT_SESSION_CLOSED"));
      account.controller.signal.addEventListener("abort", abort, { once: true });
      timeout = setTimeout(() => reject(Error("ROOM_RECEIVE_TIMEOUT")), 30000);
      publishCalls.set(id, (reply) => {
        const ack = reply.result;
        if (ack?.status === "accepted" && ack.id === event.id && ack.source === event.source) resolve(ack);
        else reject(Error(reply.error?.code === -32002 ? "INVALID_IMAGE_ATTACHMENT" : "ROOM_RECEIVE_FAILED"));
      });
      emit({ id, method: "message_publish", params: { accountId, session, event } });
    });
  } finally {
    clearTimeout(timeout);
    account.controller.signal.removeEventListener("abort", abort);
    publishCalls.delete(id);
  }
}

async function open(binding) {
  if (!binding.accountId || !binding.session || accounts.has(binding.accountId))
    throw Error("INVALID_ACCOUNT_BINDING");
  const account = { binding, closing: false, controller: new AbortController() };
  accounts.set(binding.accountId, account);
  const directory = path.join(root, crypto.createHash("sha256").update(binding.accountId).digest("hex"));
  fs.mkdirSync(directory, { recursive: true, mode: 0o700 });
  let attachmentDirectory = binding.attachmentDirectory;
  const dynamic = !binding.source;
  let activated;
  const ready = dynamic && new Promise(resolve => { activated = resolve; });
  account.activate = dynamic ? (source, directory) => {
    if (!source || !directory || account.active) throw Error("INVALID_ACCOUNT_BINDING");
    fs.mkdirSync(directory, {recursive:true, mode:0o700});
    binding.source = source;
    attachmentDirectory = directory;
    account.active = true;
    activated();
  } : undefined;
  account.active = !dynamic;
  account.controller.signal.addEventListener("abort", () => activated?.(), {once:true});
  if (attachmentDirectory) fs.mkdirSync(attachmentDirectory, { recursive: true, mode: 0o700 });
  const status = (phase, error = "") => {
    if (!account.closing && account.active) emit({ method: "channel_status", params: {
      accountId: binding.accountId, session: binding.session, phase, error,
    } });
  };
  function waitForAck(id) {
    return new Promise((resolve, reject) => {
      const list = waiters.get(id) ?? [];
      list.push({ resolve, reject });
      waiters.set(id, list);
    });
  }
  function enqueue(event, superseded = []) {
        const key = crypto.createHash("sha256").update(binding.source + "\0" + event.id).digest("hex");
        const record = { accountId: binding.accountId, event };
        if (Buffer.byteLength(JSON.stringify(event)) > 256 * 1024) throw Error("CHANNEL_MESSAGE_TOO_LARGE");
        if (pending[key]) {
          const stored = { ...pending[key].event.data, sender_remark: undefined };
          const retry = { ...event.data, sender_remark: undefined };
          if (JSON.stringify(stored) !== JSON.stringify(retry))
            throw Error("MESSAGE_ID_CONFLICT");
          const acknowledged = waitForAck(event.id);
          pushStored(pending[key]);
          return acknowledged;
        }
        if (event.type === defaultsUpdated) superseded = Object.entries(pending).filter(([, old]) =>
          old.event.source === event.source && old.event.type === defaultsUpdated);
        for (const [oldKey] of superseded) delete pending[oldKey];
        pending[key] = record;
        try {
          if (Buffer.byteLength(JSON.stringify(pending)) > 32 * 1024 * 1024) throw Error("UNCONFIRMED_QUEUE_FULL");
          savePending();
        } catch (error) {
          delete pending[key];
          for (const [oldKey, old] of superseded) pending[oldKey] = old;
          throw error;
        }
        for (const [, old] of superseded) {
          for (const waiter of waiters.get(old.event.id) ?? []) waiter.reject(Error(event.type === defaultsUpdated ? "CHANNEL_DEFAULTS_SUPERSEDED" : "ROOM_PRESENTATION_SUPERSEDED"));
          waiters.delete(old.event.id);
        }
        const acknowledged = waitForAck(event.id);
        pushStored(record);
        return acknowledged;
  }
  function enqueueRooms(event) {
    if (account.closing || closing) throw Error("ACCOUNT_SESSION_CLOSED");
    const rooms = new Set((event.type === presentationUpdated ? [event.data] : event.data.rooms).map(room => room.roomid));
    const replaced = [];
    for (const entry of Object.entries(pending)) {
      const previous = entry[1].event;
      if (previous.source !== binding.source || previous.id === event.id) continue;
      if (previous.type !== presentationUpdated && previous.type !== presentationsUpdated) continue;
      const oldRooms = previous.type === presentationUpdated ? [previous.data] : previous.data.rooms;
      if (!oldRooms.some(room => rooms.has(room.roomid))) continue;
      if (!waiters.has(previous.id) && oldRooms.every(room => rooms.has(room.roomid))) {
        replaced.push(entry);
        continue;
      }
      const acknowledged = waiters.has(previous.id) ? waitForAck(previous.id) : enqueue(previous);
      return acknowledged.then(() => enqueueRooms(event));
    }
    return enqueue(event, replaced);
  }
  function messageEvent(message) {
    if (account.closing || closing || !message?.msgid || !message?.roomid)
      throw Error("INVALID_CHANNEL_MESSAGE");
    if (typeof message.msgid !== "string" || typeof message.roomid !== "string" || message.roomid.length>256 || message.reply_id || message.delivery ||
        (message.msgtime != null && (!Number.isSafeInteger(message.msgtime) || message.msgtime<0 || message.msgtime>253402300799999)) ||
        (message.summary != null && (typeof message.summary!=="string" || Buffer.byteLength(message.summary)>8192)))
      throw Error("INVALID_CHANNEL_MESSAGE");
    const eventId = crypto.createHash("sha256").update(binding.source + "\0" + message.roomid + "\0" + message.msgid).digest("hex");
    const action = typeof message.action === "string" && message.action ? message.action : "send";
    const data = { ...message, action };
    delete data.raw_content;
    if (data.image && "attachment_id" in Object(data.image)) throw Error("INVALID_IMAGE_ATTACHMENT");
    if (data.image && "path" in Object(data.image) &&
        (!attachmentDirectory || data.msgtype !== "image" ||
         typeof data.image.path !== "string" ||
         typeof data.image.md5sum !== "string" || !/^[a-f0-9]{32}$/.test(data.image.md5sum)))
      throw Error("INVALID_IMAGE_ATTACHMENT");
    const event = { specversion: "1.0", id: eventId, source: binding.source,
      type: messageReceived, datacontenttype: "application/json",
      time: message.msgtime != null ? new Date(message.msgtime).toISOString() : new Date().toISOString(),
      data,
    };
    if (Buffer.byteLength(JSON.stringify(event)) > 256 * 1024) throw Error("CHANNEL_MESSAGE_TOO_LARGE");
    return event;
  }
  try {
    const module = await import(pathToFileURL(entry).href);
    if (typeof module.createChannel !== "function") throw Error("INVALID_CHANNEL_ENTRY");
    const api = {
      stateDirectory: directory, get attachmentDirectory() { return attachmentDirectory; }, userInitiated: !!binding.userInitiated,
      signal: account.controller.signal,
      configuration: binding.configuration ?? {}, native: binding.nativeContext ?? {}, status,
      updateDefaults(template) {
        if (account.closing || closing || !template || Array.isArray(template) || typeof template !== "object" || template.automatic === true)
          throw Error("INVALID_CHANNEL_DEFAULTS");
        const data = JSON.parse(JSON.stringify(template));
        const id = crypto.randomUUID();
        return enqueue({ specversion: "1.0", id, source: binding.source,
          type: defaultsUpdated, datacontenttype: "application/json", data });
      },
      updateRoom(presentation) {
        if (account.closing || closing || typeof presentation?.roomid !== "string" || !presentation.roomid)
          throw Error("INVALID_ROOM_PRESENTATION");
        const data = JSON.parse(JSON.stringify(presentation));
        const id = crypto.createHash("sha256").update(binding.source + "\0presentation\0" + JSON.stringify(data)).digest("hex");
        return enqueueRooms({ specversion: "1.0", id, source: binding.source,
          type: presentationUpdated, datacontenttype: "application/json", data });
      },
      updateRooms(rooms) {
        if (account.closing || closing || !Array.isArray(rooms) || !rooms.length || rooms.length > 64 ||
            rooms.some(room => typeof room?.roomid !== "string" || !room.roomid) ||
            new Set(rooms.map(room => room.roomid)).size !== rooms.length)
          throw Error("INVALID_ROOM_PRESENTATION");
        const data = JSON.parse(JSON.stringify({ rooms }));
        const id = crypto.createHash("sha256").update(binding.source + "\0presentations\0" + JSON.stringify(data)).digest("hex");
        return enqueueRooms({ specversion: "1.0", id, source: binding.source,
          type: presentationsUpdated, datacontenttype: "application/json", data });
      },
      publish(messages) {
        if (!Array.isArray(messages) || !messages.length || messages.length > 500) throw Error("INVALID_CHANNEL_BATCH");
        const events = messages.map(messageEvent);
        return publishOnce(account, { id: crypto.randomUUID(), source: binding.source, events });
      },
    };
    if (dynamic) {
      for (const name of ["publish", "updateRoom", "updateRooms", "updateDefaults"]) {
        const deliver = api[name];
        api[name] = (...args) => account.active ? deliver(...args) : ready.then(() => deliver(...args));
      }
    }
    account.plugin = await module.createChannel(api);
    if (!account.plugin || typeof account.plugin.open !== "function") throw Error("INVALID_CHANNEL_LIFECYCLE");
    const result = await account.plugin.open();
    if (!dynamic) status("connected");
    return result ?? { opened: true };
  } catch (error) {
    await close(account).catch(() => {});
    throw error;
  }
}

async function close(account) {
  if (account.stopping) return account.stopping;
  account.closing = true;
  account.controller.abort();
  for(const record of Object.values(pending)) {
    if(record.accountId!==account.binding.accountId) continue;
    for(const waiter of waiters.get(record.event.id) ?? []) waiter.reject(Error("ACCOUNT_SESSION_CLOSED"));
    waiters.delete(record.event.id);
  }
  account.stopping = Promise.resolve().then(() => account.plugin?.close?.()).finally(() => {
    accounts.delete(account.binding.accountId);
  });
  return account.stopping;
}

async function handle(method, params) {
  if (closing) throw Error("HOST_CLOSING");
  if (method === "channel_open") return open(params);
  const account = accounts.get(params.accountId);
  if (!account || account.closing || account.binding.session !== params.session)
    throw Error("ACCOUNT_SESSION_CLOSED");
  if (method === "channel_bound" && account.activate) {
    account.activate(params.source, params.attachmentDirectory);
    emit({ method: "channel_status", params: { accountId:params.accountId, session:params.session, phase:"connected" } });
    return { accepted:true };
  }
  if (method === "channel_close") { await close(account); return { closed: true }; }
  if (method === "channel_send") {
    if (typeof account.plugin.send !== "function") throw Error("CHANNEL_SEND_UNSUPPORTED");
    return account.plugin.send(params.event);
  }
  if (method === "channel_observe") {
    if (typeof account.plugin.observe !== "function") throw Error("CHANNEL_OBSERVE_UNSUPPORTED");
    return (await account.plugin.observe(params.event)) ?? {};
  }
  if (method === "channel_get_media") {
    if (typeof account.plugin.getMedia !== "function") return null;
    const request = { media_id: params.media_id, msgtype: params.msgtype, directory: params.directory };
    if (params.roomid !== undefined) request.roomid = params.roomid;
    return (await account.plugin.getMedia(request)) ?? null;
  }
  throw Error("UNSUPPORTED_METHOD");
}

const lines = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
lines.on("line", (line) => {
  let request;
  try {
    if (Buffer.byteLength(line) > 4 * 1024 * 1024) throw Error("FRAME_TOO_LARGE");
    request = JSON.parse(line);
    if (!request.method) {
      const publish = publishCalls.get(request.id);
      if (publish) {
        publish(request);
        return;
      }
      const ack = request.result;
      if (request.error) {
        const invalidAttachment = request.error.code === -32002;
        if (invalidAttachment) {
          const entry = Object.entries(pending).find(([, record]) => record.event.id === request.id);
          if (entry) removePending(entry[0]);
        }
        const error = Error(invalidAttachment ? "INVALID_IMAGE_ATTACHMENT" : "ROOM_RECEIVE_FAILED");
        for (const waiter of waiters.get(request.id) ?? []) waiter.reject(error);
        waiters.delete(request.id);
        return;
      }
      for (const [key, record] of Object.entries(pending)) {
        if (record.event.id === request.id && ack?.status === "accepted" &&
            ack.source === record.event.source && ack.id === record.event.id) {
          removePending(key);
          for (const waiter of waiters.get(record.event.id) ?? []) waiter.resolve(ack);
          waiters.delete(record.event.id);
          break;
        }
      }
      return;
    }
    Promise.resolve(handle(request.method, request.params ?? {})).then(
      (result) => emit({ id: request.id, result }),
      (error) => emit({ id: request.id, error: { code: -32000, message:
        (/^[A-Z_]+$/.test(error.message) || (request.method === "channel_open" && typeof error.message === "string" && error.message.length <= 512 && /[\u3400-\u9fff]/.test(error.message))) ? error.message : "CHANNEL_OPERATION_FAILED" } }),
    );
  } catch { emit({ id: request?.id ?? null, error: { code: -32700, message: "INVALID_FRAME" } }); }
});
const retry = setInterval(() => Object.values(pending).forEach(pushStored), 2000);
let stopping;
function shutdown() {
  return stopping ??= (async () => {
    closing = true;
    clearInterval(retry);
    for (const list of waiters.values()) for (const waiter of list) waiter.reject(Error("HOST_CLOSING"));
    waiters.clear();
    await Promise.allSettled([...accounts.values()].map(close));
    fs.closeSync(lock);
    if(fs.existsSync(lockFile) && fs.readFileSync(lockFile,"utf8")===String(process.pid)) fs.unlinkSync(lockFile);
    process.exit(0);
  })();
}
lines.on("close", shutdown);
process.on("SIGTERM", shutdown);
