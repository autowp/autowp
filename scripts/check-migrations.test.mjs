import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {readdirSync, readFileSync} from 'node:fs';
import {join} from 'node:path';
import test from 'node:test';
import {fileURLToPath} from 'node:url';

const root = fileURLToPath(new URL('../', import.meta.url));
const directory = 'goautowp/migrations';
const emptyRollbacks = new Set(['16_from-mysql.down.sql', '17_foreign-keys.down.sql']);

function git(...args) {
  return execFileSync('git', args, {cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit']});
}

function checkContent(file, sql) {
  if (emptyRollbacks.has(file)) return;
  const statements = sql
    .replace(/--[^\n]*|\/\*[\s\S]*?\*\//g, '')
    .replaceAll(';', '')
    .trim();
  assert.ok(statements, `Empty migration: ${file}`);
}

function checkMigrations(files) {
  const versions = new Map();
  for (const file of files) {
    const match = /^(\d+)_(.+)\.(up|down)\.sql$/.exec(file);
    assert.ok(match, `Invalid migration filename: ${file}`);
    const [, number, name, direction] = match;
    const version = Number(number);
    const stem = `${number}_${name}`;
    const pair = versions.get(version) ?? {stem};
    assert.ok(!pair[direction], `Duplicate version ${version}: ${pair[direction]} and ${file}`);
    assert.equal(stem, pair.stem, `Mismatched migration names: ${pair.stem} and ${stem}`);
    pair[direction] = file;
    versions.set(version, pair);
  }

  assert.ok(versions.size, 'No migrations found');
  let expected = 1;
  for (const version of [...versions.keys()].sort((a, b) => a - b)) {
    const pair = versions.get(version);
    assert.equal(version, expected, `Expected version ${expected}, found ${pair.stem}`);
    assert.ok(pair.up, `Missing ${pair.stem}.up.sql`);
    assert.ok(pair.down, `Missing ${pair.stem}.down.sql`);
    expected++;
  }
}

test('SQL migrations are paired and numbered consecutively from 1', () => {
  const dir = join(root, directory);
  const files = readdirSync(dir).filter((file) => /\.sql$/i.test(file));
  checkMigrations(files);
  for (const file of files) checkContent(file, readFileSync(join(dir, file), 'utf8'));
});

test('rejects empty SQL except for two historical rollbacks', () => {
  for (const sql of ['', '  ', '-- no rollback\n', '/* TODO */ ;']) {
    assert.throws(() => checkContent('60_new.down.sql', sql), /Empty migration/);
  }
  checkContent('16_from-mysql.down.sql', '');
  checkContent('60_new.up.sql', '-- create table\nSELECT 1;');
});

function checkPublished(file, published, current) {
  // EditorConfig added a final LF to four files after v8.94.1.
  const finalNewline = !published.endsWith('\n') && current === published + '\n';
  assert.ok(current === published || finalNewline, `Published migration changed: ${file}. Add a new version instead.`);
}

test('published migrations cannot be edited, renamed or removed', () => {
  const tag = git('describe', '--tags', '--first-parent', '--abbrev=0', '--match', 'v[0-9]*').trim();
  const removed = git('diff', '--name-only', '--no-renames', '--diff-filter=DT', tag, '--', directory);
  assert.equal(removed, '', `Published migrations removed, renamed or replaced since ${tag}:\n${removed}`);
  const changed = git('diff', '--name-only', '--no-renames', '--diff-filter=M', '-z', tag, '--', directory);
  for (const file of changed.split('\0').filter(Boolean)) {
    const published = git('show', `${tag}:${file}`);
    checkPublished(file, published, readFileSync(join(root, file), 'utf8'));
  }
});

test('only adding a missing final newline can change published SQL', () => {
  const file = '1_init.up.sql';
  checkPublished(file, 'SELECT 1;', 'SELECT 1;\n');
  assert.throws(() => checkPublished(file, 'SELECT 1;', 'SELECT 2;'), /Published migration changed/);
  assert.throws(() => checkPublished(file, 'SELECT 1;\n', 'SELECT 1;\n\n'), /Published migration changed/);
});

test('rejects missing directions and mismatched names', () => {
  assert.throws(() => checkMigrations(['1_a.up.sql']), /Missing 1_a\.down\.sql/);
  assert.throws(() => checkMigrations(['1_a.down.sql']), /Missing 1_a\.up\.sql/);
  assert.throws(() => checkMigrations(['1_a.up.sql', '1_b.down.sql']), /Mismatched migration names/);
});

test('rejects malformed, duplicate and skipped versions', () => {
  assert.throws(() => checkMigrations([]), /No migrations/);
  assert.throws(() => checkMigrations(['new.up.sql']), /Invalid migration filename/);
  assert.throws(() => checkMigrations(['1_a.up.sql', '01_b.up.sql']), /Duplicate version 1/);
  const first = ['1_a.up.sql', '1_a.down.sql'];
  assert.throws(() => checkMigrations([...first, '3_b.up.sql', '3_b.down.sql']), /Expected version 2/);
});
