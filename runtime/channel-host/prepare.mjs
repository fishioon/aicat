import fs from 'node:fs';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {fileURLToPath} from 'node:url';
import {parseArgs} from 'node:util';

const root = fileURLToPath(new URL('../..', import.meta.url));
const source = path.join(root, 'runtime/channel-host');
const {version, darwin} = JSON.parse(fs.readFileSync(path.join(source, 'bun.json'), 'utf8'));
const {values} = parseArgs({options: {output: {type: 'string'}, target: {type: 'string'}, bun: {type: 'string'}}});
const hostOS = process.platform === 'win32' ? 'windows' : process.platform;
const hostArch = process.arch === 'x64' ? 'amd64' : process.arch;
const target = values.target || `${process.env.GOOS || hostOS}/${process.env.GOARCH || hostArch}`;
const [goos, goarch] = target.split('/');
const native = target === `${hostOS}/${hostArch}`;
if (!native && (!values.bun || !values.output || goos !== 'windows' || !['amd64', 'arm64'].includes(goarch))) {
  throw Error('Cross-platform resources require scripts/build-windows.py; do not copy the build host runtime');
}
const output = path.resolve(values.output || path.join(root, 'bin/channel-host'));
// A Homebrew build may target only the build machine's macOS release.
function macRuntime({asset, sha256}) {
  const cache = path.join(root, 'build', 'bun-v' + version);
  fs.mkdirSync(cache, {recursive: true});
  const archive = path.join(cache, asset);
  const matches = file => createHash('sha256').update(fs.readFileSync(file)).digest('hex') === sha256;
  const work = fs.mkdtempSync(path.join(cache, 'extract-'));
  try {
    if (!fs.existsSync(archive) || !matches(archive)) {
      const download = path.join(work, asset);
      execFileSync('/usr/bin/curl', ['-fsSL', '--max-time', '120', '-o', download,
        `https://github.com/oven-sh/bun/releases/download/bun-v${version}/${asset}`]);
      if (!matches(download)) throw Error('Bun archive checksum does not match the pinned release');
      fs.renameSync(download, archive);
    }
    const entry = path.basename(asset, '.zip') + '/bun';
    execFileSync('/usr/bin/unzip', ['-q', archive, entry, '-d', work]);
    const binary = path.join(cache, 'bun');
    fs.renameSync(path.join(work, entry), binary);
    return binary;
  } finally {
    fs.rmSync(work, {recursive: true, force: true});
  }
}
let bun = values.bun || process.env.AICAT_BUILD_BUN ||
  (native && target === 'darwin/arm64' ? macRuntime(darwin.arm64) : 'bun');
if (native) {
  const info = JSON.parse(execFileSync(bun, ['-p', 'JSON.stringify({executable:process.execPath,version:Bun.version,platform:process.platform,arch:process.arch})'], {encoding: 'utf8'}));
  if (info.version !== version || info.platform !== process.platform || info.arch !== process.arch) {
    throw Error(`Channel runtime requires native Bun ${version}; set AICAT_BUILD_BUN to its executable`);
  }
  bun = info.executable;
}
if (goos === 'windows') {
  const data = fs.readFileSync(bun);
  const offset = data.readUInt32LE(0x3c);
  if (data.toString('ascii', 0, 2) !== 'MZ' || data.toString('ascii', offset, offset + 4) !== 'PE\0\0' ||
      data.readUInt16LE(offset + 4) !== (goarch === 'amd64' ? 0x8664 : 0xaa64)) {
    throw Error(`Bun executable does not match ${target}`);
  }
}
fs.mkdirSync(output, {recursive: true});
if (!values.output && fs.realpathSync(output) !== path.join(fs.realpathSync(root), 'bin/channel-host')) {
  throw Error('Refusing to clean a redirected channel-host directory');
}
const name = goos === 'windows' ? 'bun.exe' : 'bun';
fs.copyFileSync(bun, path.join(output, name + '.next'));
// Only the repository's generated host directory belongs to us.
if (!values.output) {
  for (const file of fs.readdirSync(output)) {
    if (file !== name && file !== name + '.next') fs.rmSync(path.join(output, file), {recursive: true, force: true});
  }
}
fs.cpSync(path.join(source, 'shim'), path.join(output, 'shim'), {recursive: true, dereference: true});
fs.renameSync(path.join(output, name + '.next'), path.join(output, name));
fs.chmodSync(path.join(output, name), 0o755);
fs.writeFileSync(path.join(output, 'manifest.json'), JSON.stringify({bun: version,
  platform: goos === 'windows' ? 'win32' : goos, arch: goarch === 'amd64' ? 'x64' : goarch,
  hostApi: '2026.5.12-aicat-prototype'}) + '\n');
fs.writeFileSync(path.join(output, '.ready'), '');
