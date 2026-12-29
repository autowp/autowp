import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import test from 'node:test';
import ts from 'typescript';

// Compile the generated enum with the parser for this standalone Node test.
const generated = readFileSync(new URL('../src/grpc/models.ts', import.meta.url), 'utf8');
const declaration = /export const UserContactPlatform = \{[^}]+\} as const;/u.exec(generated)?.[0];
assert.ok(declaration);
const source = readFileSync(new URL('../src/app/services/user-contact.ts', import.meta.url), 'utf8');
const code = ts.transpile(source.replace("import {UserContactPlatform} from '@grpc/models';", declaration), {
  module: ts.ModuleKind.ESNext,
  target: ts.ScriptTarget.ES2022,
});
const {SOCIAL_PLATFORMS, detectContact, parseContact, socialContactUrl} = await import(
  'data:text/javascript;base64,' + Buffer.from(code).toString('base64')
);

test('stored social handles and their canonical URLs round trip', () => {
  for (const platform of SOCIAL_PLATFORMS) {
    const sample = platform.name === 'YouTube' ? '@example' : 'example';
    const url = socialContactUrl(platform.id, sample);
    assert.deepEqual(detectContact(url), {platform: platform.id, username: sample}, url);
    assert.deepEqual(parseContact(platform.id, sample), {username: sample}, sample);
  }
  for (const url of [
    'https://youtube.com/c/abc',
    'youtube.com/user/Abc',
    'https://dzen.ru/id/0123456789abcdef01234567',
    'https://drive2.ru/users/abc-/',
    'https://github.com/example-',
  ]) {
    const contact = detectContact(url);
    assert.ok(contact, url);
    const {platform, username} = contact;
    assert.deepEqual(parseContact(platform, username), {username}, url);
    assert.deepEqual(detectContact(socialContactUrl(platform, username)), contact, url);
  }
});

test('bare names never trigger platform detection', () => {
  for (const name of ['first.last', 'vk.com', '@example', 'example', 'c/abc', 'id/0123456789abcdef01234567']) {
    assert.equal(detectContact(name), null, name);
  }
});
