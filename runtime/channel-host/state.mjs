import fs from 'node:fs';
import path from 'node:path';
import readline from 'node:readline';

export function openHost(root) {
  const write = process.stdout.write.bind(process.stdout);
  process.stdout.write = process.stderr.write.bind(process.stderr);
  const emit = value => write(JSON.stringify({jsonrpc: '2.0', ...value}) + '\n');

  fs.mkdirSync(root, {recursive: true, mode: 0o700});
  const lock = path.join(root, 'host.lock');
  if (fs.existsSync(lock)) {
    const pid = Number(fs.readFileSync(lock, 'utf8'));
    if (!Number.isInteger(pid) || pid < 1) throw Error('INVALID_HOST_LOCK');
    try {
      process.kill(pid, 0);
      throw Error('HOST_ALREADY_RUNNING');
    } catch (error) {
      if (error.code !== 'ESRCH') throw error;
      fs.unlinkSync(lock);
    }
  }
  const lockFd = fs.openSync(lock, 'wx', 0o600);
  fs.writeFileSync(lockFd, String(process.pid));
  function release() {
    fs.closeSync(lockFd);
    if (fs.existsSync(lock) && fs.readFileSync(lock, 'utf8') === String(process.pid)) fs.unlinkSync(lock);
  }

  const file = path.join(root, 'unconfirmed.json');
  const pending = fs.existsSync(file) ? JSON.parse(fs.readFileSync(file, 'utf8')) : {};
  function savePending() {
    const next = file + '.next';
    const fd = fs.openSync(next, 'w', 0o600);
    try {
      fs.writeFileSync(fd, JSON.stringify(pending));
      fs.fsyncSync(fd);
    } finally {
      fs.closeSync(fd);
    }
    fs.renameSync(next, file);
    if (process.platform !== 'win32') {
      const dir = fs.openSync(root, 'r');
      try { fs.fsyncSync(dir); } finally { fs.closeSync(dir); }
    }
  }
  return {emit, pending, savePending, release};
}

export function serveRPC({emit, maxBytes, handle, onResponse, formatError, onRetry, onShutdown, release}) {
  const lines = readline.createInterface({input: process.stdin, crlfDelay: Infinity});
  lines.on('line', line => {
    let request;
    try {
      if (Buffer.byteLength(line) > maxBytes) throw Error('FRAME_TOO_LARGE');
      request = JSON.parse(line);
      if (!request.method) { onResponse(request); return; }
      Promise.resolve(handle(request.method, request.params ?? {})).then(
        result => emit({id: request.id, result}),
        error => emit({id: request.id, error: {code: -32000, message: formatError(error)}}),
      );
    } catch { emit({id: request?.id ?? null, error: {code: -32700, message: 'INVALID_FRAME'}}); }
  });
  const retry = setInterval(onRetry, 2000);
  let ending;
  const shutdown = () => (ending ??= (async () => {
    clearInterval(retry);
    await onShutdown();
    release();
    process.exit(0);
  })());
  lines.on('close', shutdown);
  process.on('SIGTERM', shutdown);
}
