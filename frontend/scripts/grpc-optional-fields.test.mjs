import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {
  copyFileSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import test from 'node:test';
import ts from 'typescript';

import {adaptMessageTypes} from './grpc-optional-fields.mjs';

test('adapts optional message fields and constructor inputs without changing runtime code', () => {
  const source = `
    namespace Example {
      export interface AsObject {
        id: string;
        child?: Child.AsObject;
        items?: Child.AsObject[];
        existing?: number | undefined;
      }
    }
    interface Other { value?: string; }
    class Example {
      constructor(_value?: RecursivePartial<Example.AsObject>) {}
    }
  `;
  const result = adaptMessageTypes(source, 'example.pb.ts');
  assert.match(result, /id: string;/);
  assert.match(result, /child\?: Child\.AsObject \| undefined;/);
  assert.match(result, /items\?: Child\.AsObject\[\] \| undefined;/);
  assert.match(result, /existing\?: number \| undefined;/);
  assert.match(result, /value\?: string;/);
  assert.match(result, /constructor\(_value\?: MessageInput<Example.AsObject>\)/);
  assert.equal(adaptMessageTypes(result, 'example.pb.ts'), result);
  assert.equal(ts.transpile(result), ts.transpile(source));
});

test('fresh Go and Angular stubs match the build and need no further processing', (t) => {
  const root = resolve(import.meta.dirname, '../..');
  const work = mkdtempSync(join(tmpdir(), 'autowp-proto-'));
  t.after(() => rmSync(work, {recursive: true, force: true}));
  mkdirSync(join(work, 'frontend/src/grpc'), {recursive: true});
  mkdirSync(join(work, 'frontend/scripts'));
  symlinkSync(join(root, 'frontend/node_modules'), join(work, 'frontend/node_modules'), 'dir');
  for (const name of [
    'spec.proto',
    'frontend/scripts/grpc-optional-fields.mjs',
    'frontend/scripts/protoc-gen-ng.json',
  ]) {
    copyFileSync(join(root, name), join(work, name));
  }
  const grpc = join(work, 'frontend/src/grpc');
  writeFileSync(join(grpc, '.keep'), 'keep');
  copyFileSync(join(root, 'frontend/src/grpc/spec.pb.ts'), join(grpc, 'obsolete.pb.ts'));
  execFileSync(join(root, 'protoc.sh'), {cwd: work});
  assert.match(readFileSync(join(grpc, 'google/rpc/code.pb.ts'), 'utf8'), /export enum Code\b/);
  assert.ok(readdirSync(grpc).every((name) => !/\.pb(?:sc|conf)\.ts$/.test(name)));
  assert.equal(readFileSync(join(grpc, '.keep'), 'utf8'), 'keep');

  for (const [directory, suffix] of [
    ['goautowp/api/pb', '.pb.go'],
    ['frontend/src/grpc', '.ts'],
  ]) {
    const files = (base) =>
      readdirSync(join(base, directory), {recursive: true})
        .filter((file) => file.endsWith(suffix))
        .sort();
    const generated = files(work);
    assert.ok(generated.length, directory);
    assert.deepEqual(generated, files(root));
    for (const name of generated) {
      const file = join(directory, name);
      const content = readFileSync(join(work, file));
      assert.ok(content.equals(readFileSync(join(root, file))), file);
      if (name.endsWith('.pb.ts')) {
        const source = content.toString();
        assert.ok(adaptMessageTypes(source, name) === source, file);
      }
    }
  }
});
