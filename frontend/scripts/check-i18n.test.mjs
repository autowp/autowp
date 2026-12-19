import assert from 'node:assert/strict';
import test from 'node:test';

import {checkCatalog} from './check-i18n.mjs';

const xml = (units) => `<xliff><file><body>${units}</body></file></xliff>`;
const unit = (source, target = '', key = 'a') =>
  `<trans-unit id="${key}"><source>${source}</source>${target}</trans-unit>`;
const target = (text) => `<target>${text}</target>`;
const x = '<x id="COUNT"/>';
const reference = checkCatalog(xml(unit(x)), 'source');
const check = (units) => checkCatalog(xml(units), 'translation', reference, true);

test('rejects duplicate, missing, obsolete and stale messages', () => {
  assert.throws(() => check(unit(x, target(x)).repeat(2)), /duplicate ID/);
  assert.throws(() => check(unit(x, target(x), 'b')), /obsolete ID/);
  assert.throws(() => check(unit('changed', target(x))), /changed source/);
  const two = checkCatalog(xml(unit(x) + unit(x, '', 'b')), 'source');
  assert.throws(() => checkCatalog(xml(unit(x)), 'catalog', two), /missing ID b/);
});

test('requires a single non-empty translation and preserves placeholders', () => {
  for (const value of ['', target(' '), target(x).repeat(2)]) {
    assert.throws(() => check(unit(x, value)), /non-empty target/);
  }
  for (const value of ['missing', x + x, '<x id="OTHER"/>']) {
    assert.throws(() => check(unit(x, target(value))), /placeholder mismatch/);
  }
  check(unit('<x equiv-text="count" id="COUNT"/>', target(x)));
});

test('rejects unfinished translations even when the target has text and all placeholders', () => {
  const withState = (state) => unit(x, `<target state="${state}">Total: ${x}</target>`);
  for (const state of ['needs-translation', 'needs-review-translation', 'new', 'unknown', '']) {
    assert.throws(() => check(withState(state)), /translation:1 \(a\): unexpected translation state/);
  }
  for (const state of ['final', 'signed-off', 'translated']) {
    check(withState(state));
  }
  check(unit(x, target(x)));
});

test('checks placeholders in each plural form including locale-specific forms', () => {
  const source = `{VAR_PLURAL, plural, one {${x} item} other {${x} items}}`;
  const forms = (count) =>
    target(`{VAR_PLURAL, plural, one {${x} элемент} few {${count} элемента} other {${x} элементов}}`);
  const ref = checkCatalog(xml(unit(source)), 'source');
  const validate = (count) => checkCatalog(xml(unit(source, forms(count))), 'translation', ref, true);
  validate(x);
  assert.throws(() => validate(''), /placeholder mismatch/);
});
