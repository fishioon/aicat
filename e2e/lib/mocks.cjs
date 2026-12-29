const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const net = require("node:net");
const path = require("node:path");
const tls = require("node:tls");
const { execFileSync } = require("node:child_process");

function createMCPClient(port, token, { host = "127.0.0.1" } = {}) {
  let id = 0;
  let sessionId = "";
  async function rpc(method, params = {}, { headers = {}, auth = true } = {}) {
    if (method === "initialize") sessionId = "";
    const res = await fetch(`http://${host}:${port}/mcp`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Accept: "application/json, text/event-stream",
        ...(auth && token ? { Authorization: `Bearer ${token}` } : {}),
        ...(sessionId && method !== "initialize" ? { "Mcp-Session-Id": sessionId } : {}),
        ...headers,
      },
      body: JSON.stringify({ jsonrpc: "2.0", id: ++id, method, params }),
    });
    const sid = res.headers.get("mcp-session-id");
    if (sid) sessionId = sid;
    const text = await res.text();
    let json;
    try {
      const line = text.startsWith("data:")
        ? text.split("\n").find((l) => l.startsWith("data:"))?.slice(5).trim()
        : text;
      json = line ? JSON.parse(line) : null;
    } catch {}
    return { status: res.status, text, json };
  }
  return {
    rpc,
    tool: (name, args = {}, opts) => rpc("tools/call", { name, arguments: args }, opts),
    listTools: (opts) => rpc("tools/list", {}, opts),
  };
}

async function roomMCP(home, port, name, args, { auth = true, headers, method = "tools/call" } = {}) {
  const token = auth ? fs.readFileSync(path.join(home, "credentials/mcp-token"), "utf8").trim() : "";
  const client = createMCPClient(port, token);
  if (auth) {
    const init = await client.rpc("initialize", {
      protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "rooms-e2e", version: "1" },
    });
    assert.equal(init.status, 200, init.text);
  }
  const res = await client.rpc(method, method === "tools/call" ? { name, arguments: args } : {}, { auth, headers });
  return res.status === 200 ? res.json : { httpStatus: res.status };
}

function packTarball(dir, files, outFile) {
  const pkgDir = path.join(dir, "package");
  fs.rmSync(pkgDir, { recursive: true, force: true });
  for (const [rel, content] of Object.entries(files)) {
    const dest = path.join(pkgDir, rel);
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    fs.writeFileSync(dest, content);
  }
  execFileSync("tar", ["-czf", outFile, "-C", dir, "package"]);
  const buf = fs.readFileSync(outFile);
  return {
    buf,
    sha1: crypto.createHash("sha1").update(buf).digest("hex"),
    integrity: "sha512-" + crypto.createHash("sha512").update(buf).digest("base64"),
  };
}

async function createRegistryMock(workDir, packages) {
  const tarballs = new Map();
  const manifests = new Map();
  const hits = [];
  for (const [name, versions] of Object.entries(packages)) {
    const vers = {};
    let latest;
    for (const [ver, spec] of Object.entries(versions)) {
      latest = ver;
      const tgzName = `${name.replace(/[@/]/g, "_")}-${ver}.tgz`;
      const tgzPath = path.join(workDir, tgzName);
      const files = {
        "package.json": JSON.stringify({ name, version: ver, ...(spec.pkg || {}) }),
        ...(spec.files || {}),
      };
      const packed = packTarball(path.join(workDir, "stage-" + tgzName), files, tgzPath);
      tarballs.set("/tgz/" + tgzName, { ...packed, corrupt: spec.corrupt });
      vers[ver] = {
        name,
        version: ver,
        ...(spec.pkg || {}),
        dist: {
          tarball: "",
          shasum: spec.badIntegrity ? "0".repeat(40) : packed.sha1,
          integrity: spec.badIntegrity ? "sha512-invalid==" : packed.integrity,
        },
        _tgzPath: "/tgz/" + tgzName,
      };
    }
    manifests.set(name, { name, "dist-tags": { latest }, versions: vers });
  }
  const server = http.createServer((req, res) => {
    hits.push({ method: req.method, url: req.url });
    if (tarballs.has(req.url)) {
      const t = tarballs.get(req.url);
      res.writeHead(200, { "Content-Type": "application/gzip" });
      return res.end(t.corrupt ? Buffer.from("corrupt-tgz") : t.buf);
    }
    const pkgName = decodeURIComponent(req.url.slice(1));
    const doc = manifests.get(pkgName);
    if (!doc) {
      res.writeHead(404);
      return res.end("not found");
    }
    const base = `http://127.0.0.1:${server.address().port}`;
    const body = JSON.parse(JSON.stringify(doc));
    for (const v of Object.values(body.versions)) {
      v.dist.tarball = base + v._tgzPath;
      delete v._tgzPath;
    }
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify(body));
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  return {
    url: `http://127.0.0.1:${server.address().port}`,
    hits,
    close: () => new Promise((r) => server.close(r)),
  };
}

function createSelfSignedCert(dir, { cn = "localhost", san = "DNS:localhost,IP:127.0.0.1" } = {}) {
  const ssl = (...a) => execFileSync("openssl", a, { stdio: "ignore" });
  const caCnf = path.join(dir, "ca.cnf");
  const caKey = path.join(dir, "ca.key");
  const caPem = path.join(dir, "ca.pem");
  const leafKey = path.join(dir, "leaf.key");
  const leafCsr = path.join(dir, "leaf.csr");
  const leafExt = path.join(dir, "leaf.ext");
  const leafPem = path.join(dir, "leaf.pem");
  fs.writeFileSync(
    caCnf,
    "[req]\ndistinguished_name=dn\nx509_extensions=v3_ca\nprompt=no\n[dn]\nCN=AICat E2E Root\n[v3_ca]\nbasicConstraints=critical,CA:true\nkeyUsage=critical,keyCertSign,cRLSign\nsubjectKeyIdentifier=hash\n",
  );
  ssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", caKey, "-out", caPem, "-days", "2", "-config", caCnf);
  ssl("req", "-newkey", "rsa:2048", "-nodes", "-keyout", leafKey, "-out", leafCsr, "-subj", `/CN=${cn}`);
  fs.writeFileSync(
    leafExt,
    `subjectAltName=${san}\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\n`,
  );
  ssl("x509", "-req", "-in", leafCsr, "-CA", caPem, "-CAkey", caKey, "-CAcreateserial", "-out", leafPem, "-days", "2", "-extfile", leafExt);
  return { caKey, caPem, leafKey, leafPem };
}

function tlsConnectProbe(proxyPort, targetHost, targetPort, { ca, proxyHost = "127.0.0.1", requestPath = "/" } = {}) {
  return new Promise((resolve, reject) => {
    const authority = targetHost.includes(":") ? `[${targetHost}]:${targetPort}` : `${targetHost}:${targetPort}`;
    const socket = net.connect(proxyPort, proxyHost, () => {
      socket.write(`CONNECT ${authority} HTTP/1.1\r\nHost: ${authority}\r\n\r\n`);
    });
    let head = "";
    const onData = (chunk) => {
      head += chunk.toString("latin1");
      if (!head.includes("\r\n\r\n")) return;
      socket.off("data", onData);
      if (!head.startsWith("HTTP/1.1 200")) return reject(new Error("CONNECT failed: " + head.split("\r\n")[0]));
      const tlsSock = tls.connect({ socket, servername: targetHost.includes(":") ? undefined : targetHost, ca, rejectUnauthorized: !!ca }, () => {
        const cert = tlsSock.getPeerCertificate(true);
        tlsSock.write(`GET ${requestPath} HTTP/1.1\r\nHost: ${authority}\r\nConnection: close\r\n\r\n`);
        let resp = "";
        tlsSock.on("data", (d) => (resp += d.toString("utf8")));
        tlsSock.on("end", () => resolve({ cert, response: resp }));
      });
      tlsSock.on("error", reject);
    };
    socket.on("data", onData);
    socket.on("error", reject);
  });
}

module.exports = { createMCPClient, roomMCP, packTarball, createRegistryMock, createSelfSignedCert, tlsConnectProbe };
