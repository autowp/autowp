import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test from 'node:test';

function compare(t, before, after) {
  const dir = mkdtempSync(join(tmpdir(), 'buf-lint-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const images = [before, after].map((source, i) => {
    const file = join(dir, 'spec.proto');
    const image = join(dir, i + '.binpb');
    writeFileSync(file, 'syntax = "proto3"; package example;\n' + source);
    const result = spawnSync('protoc', ['-I', dir, '--include_source_info', '--descriptor_set_out=' + image, file], {
      encoding: 'utf8',
      stdio: ['ignore', 'ignore', 'pipe'],
    });
    assert.equal(result.status, 0, result.stderr);
    return image;
  });
  return spawnSync(process.execPath, ['scripts/check-buf-lint.mjs', ...images], {
    encoding: 'utf8',
    stdio: ['ignore', 'ignore', 'pipe'],
  });
}

const legacy = 'message Legacy { string badName = 1; }';
const clean = 'message Other { string good_name = 1; }';

test('moving an existing violation does not introduce a new one', (t) => {
  const result = compare(t, legacy + clean, clean + '\n\n' + legacy);
  assert.equal(result.status, 0, result.stderr);
});

test('fixing one field cannot mask the same violation in another message', (t) => {
  const result = compare(
    t,
    legacy + clean,
    legacy.replace('badName', 'bad_name') + clean.replace('good_name', 'badName'),
  );
  assert.equal(result.status, 1);
  assert.match(result.stderr, /spec.proto:2:\d+: FIELD_LOWER_SNAKE_CASE/);
});

test('reusing a shared RPC type is reported for the new method', (t) => {
  const api =
    'message Shared {} service ExampleService { rpc Read(Shared) returns (Shared); rpc List(Shared) returns (Shared); }';
  const result = compare(t, api, api.replace(/\}$/, 'rpc Fetch(Shared) returns (Shared); }'));
  assert.equal(result.status, 1);
  assert.match(result.stderr, /RPC_REQUEST_RESPONSE_UNIQUE/);
  assert.match(result.stderr, /FetchRequest/);
  assert.doesNotMatch(result.stderr, /ReadRequest|ListRequest/);
});

test('inline ignores cannot hide new violations', (t) => {
  const result = compare(
    t,
    clean,
    'message Other {\n  // buf:lint:ignore FIELD_LOWER_SNAKE_CASE\n  string badName = 1;\n}',
  );
  assert.equal(result.status, 1);
  assert.match(result.stderr, /FIELD_LOWER_SNAKE_CASE/);
});
