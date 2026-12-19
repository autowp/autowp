import {spawnSync} from 'node:child_process';

function buf(args, allowed = [0]) {
  const result = spawnSync('node_modules/.bin/buf', args, {
    encoding: 'utf8',
    maxBuffer: 16 * 1024 * 1024,
    stdio: ['ignore', 'pipe', 'inherit'],
  });
  if (result.error) throw result.error;
  if (!allowed.includes(result.status)) throw new Error(`buf ${args[0]} failed (${result.signal ?? result.status})`);
  return result.stdout.trim();
}

// SourceCodeInfo paths alternate descriptor field numbers and repeated-field indices.
// Follow them to get stable names even when declarations move or share the same line.
const children = {
  file: {4: 'messageType', 5: 'enumType', 6: 'service'},
  messageType: {2: 'field', 3: 'nestedType', 4: 'enumType'},
  enumType: {2: 'value'},
  service: {2: 'method'},
};

function symbol(file, path) {
  let kind = 'file';
  let descriptor = file;
  const names = [file.package];
  for (let i = 0; i + 1 < path.length; i += 2) {
    const field = children[kind]?.[path[i]];
    if (!field) return;
    descriptor = descriptor[field][path[i + 1]];
    kind = field === 'nestedType' ? 'messageType' : field;
    names.push(descriptor.name);
  }
  return names.join('.');
}

function lint(image) {
  const args = [image, '--config', 'buf.yaml', '--path', 'spec.proto'];
  // Buf returns 100 for lint findings. Other failures must stop the job.
  const report = buf(['lint', ...args, '--error-format=json'], [0, 100]);
  if (!report) return [];
  const {
    file: [file],
  } = JSON.parse(buf(['build', ...args, '--as-file-descriptor-set', '--exclude-imports', '-o', '-#format=json']));
  const symbols = new Map();
  for (const {
    path,
    span: [line, column],
  } of file.sourceCodeInfo.location) {
    if (!path) continue;
    const name = symbol(file, path);
    if (name) symbols.set(`${line + 1}:${column + 1}`, name);
  }
  return report.split('\n').map((line) => {
    const {path, start_line, start_column, type, message} = JSON.parse(line);
    const position = `${start_line}:${start_column}`;
    const name = symbols.get(position);
    return {
      key: name && JSON.stringify([path, name, type, message]),
      diagnostic: `${path}:${position}: ${type}: ${message}`,
    };
  });
}

const [previous, current] = process.argv.slice(2);
const counts = new Map();
for (const {key} of lint(previous)) {
  if (key) counts.set(key, (counts.get(key) ?? 0) + 1);
}
for (const {key, diagnostic} of lint(current)) {
  if (counts.get(key) > 0) {
    counts.set(key, counts.get(key) - 1);
  } else {
    console.error(diagnostic);
    process.exitCode = 1;
  }
}
