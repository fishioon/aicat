const http = require("node:http");

// Keep the raw request target intact for absolute-form proxy requests.
function request(port, path, { host = "127.0.0.1", method, headers, body, timeout, onData } = {}) {
  return new Promise((resolve, reject) => {
    const req = http.request({ host, port, path, method, headers }, (res) => {
      const chunks = [];
      res.on("data", (chunk) => {
        chunks.push(chunk);
        onData?.(Buffer.concat(chunks).toString());
      });
      res.on("error", reject);
      res.on("end", () =>
        resolve({
          status: res.statusCode,
          headers: res.headers,
          data: Buffer.concat(chunks),
        }),
      );
    });
    if (timeout) req.setTimeout(timeout, () => req.destroy(Error("HTTP fixture timed out")));
    req.on("error", reject);
    req.end(body);
  });
}

async function textRequest(port, path, options) {
  const { status, data } = await request(port, path, options);
  return { status, data: data.toString() };
}

module.exports = { request, textRequest };
