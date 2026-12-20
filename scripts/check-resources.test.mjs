import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test, {after} from 'node:test';

const dir = mkdtempSync(join(tmpdir(), 'autowp-resources-'));
after(() => rmSync(dir, {recursive: true, force: true}));

function check(...resources) {
  const file = join(dir, 'resources.json');
  writeFileSync(file, resources.map((resource) => JSON.stringify(resource)).join('\n'));
  const result = spawnSync('jq', ['-se', '--arg', 'namespace', 'autowp', '-f', 'scripts/check-resources.jq', file], {
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  if (result.error) throw result.error;
  return result;
}

const ingress = {
  apiVersion: 'networking.k8s.io/v1',
  kind: 'Ingress',
  metadata: {name: 'redirect-example.org'},
};

test('detects duplicate Ingress names across API versions and implicit release namespaces', () => {
  const result = check(ingress, {
    ...ingress,
    apiVersion: 'networking.k8s.io/v1beta1',
    metadata: {...ingress.metadata, namespace: 'autowp'},
  });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /networking\.k8s\.io\/Ingress\/autowp\/redirect-example\.org/);
});

test('allows the same name in different namespaces, kinds and API groups', () => {
  const result = check(
    ingress,
    {...ingress, metadata: {...ingress.metadata, namespace: 'other'}},
    {...ingress, kind: 'NetworkPolicy'},
    {...ingress, apiVersion: 'example.org/v1'},
  );
  assert.equal(result.status, 0, result.stderr);
});

test('checks List items without printing Secret data', () => {
  const secret = {apiVersion: 'v1', kind: 'Secret', metadata: {name: 'app'}, stringData: {key: 'hidden-value'}};
  const result = check(secret, {apiVersion: 'v1', kind: 'List', items: [secret]});
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /core\/Secret\/autowp\/app/);
  assert.doesNotMatch(result.stdout + result.stderr, /hidden-value/);
});

test('rejects empty renders', () => {
  assert.notEqual(check().status, 0);
});
