import assert from 'node:assert/strict';
import {readdirSync} from 'node:fs';
import test from 'node:test';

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
  const dir = new URL('../goautowp/migrations/', import.meta.url);
  const files = readdirSync(dir).filter((file) => /\.sql$/i.test(file));
  checkMigrations(files);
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
