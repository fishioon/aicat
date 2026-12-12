import fs from 'node:fs';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import {parseArgs} from 'node:util';

const root = fileURLToPath(new URL('../..', import.meta.url));
const source = path.join(root, 'runtime/channel-host');
const {version} = JSON.parse(fs.readFileSync(path.join(source, 'bun.json'), 'utf8'));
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
let bun = values.bun || process.env.AICAT_BUILD_BUN || 'bun';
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
fs.rmSync(path.join(output, '.ready'), {force: true});
for (const name of ['host.mjs', 'native.mjs', 'state.mjs', 'validate.mjs', 'shim']) {
  fs.rmSync(path.join(output, name), {recursive: true, force: true});
  fs.cpSync(path.join(source, name), path.join(output, name), {recursive: true, dereference: true});
}
for (const name of ['node_modules', 'wecom-local', 'sqlite3mc', 'packages', 'packages.json']) {
  fs.rmSync(path.join(output, name), {recursive: true, force: true});
}
const name = goos === 'windows' ? 'bun.exe' : 'bun';
fs.copyFileSync(bun, path.join(output, name + '.next'));
fs.renameSync(path.join(output, name + '.next'), path.join(output, name));
fs.chmodSync(path.join(output, name), 0o755);
fs.rmSync(path.join(output, goos === 'windows' ? 'bun' : 'bun.exe'), {force: true});
fs.writeFileSync(path.join(output, 'manifest.json'), JSON.stringify({bun: version,
  platform: goos === 'windows' ? 'win32' : goos, arch: goarch === 'amd64' ? 'x64' : goarch,
  hostApi: '2026.5.12-aicat-prototype'}) + '\n');
fs.writeFileSync(path.join(output, '.ready'), '');
