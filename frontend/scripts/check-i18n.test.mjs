import assert from 'node:assert/strict';
import test from 'node:test';

import {checkCatalog, checkLanguages} from './check-i18n.mjs';

const xml = (units) => `<xliff><file source-language="en" target-language="ru"><body>${units}</body></file></xliff>`;
const unit = (source, target = '', key = 'a') =>
  `<trans-unit id="${key}"><source>${source}</source>${target}</trans-unit>`;
const target = (text) => `<target>${text}</target>`;
const x = '<x id="COUNT"/>';
const reference = checkCatalog(xml(unit(x)), 'source');
const check = (units) => checkCatalog(xml(units), 'translation', reference, {targetLocale: 'ru'});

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
  const validate = (count) => checkCatalog(xml(unit(source, forms(count))), 'translation', ref, {targetLocale: 'ru'});
  validate(x);
  assert.throws(() => validate(''), /placeholder mismatch/);
});

function languagesFixture() {
  const languages = [
    {code: 'en', locale: 'en-GB'},
    {code: 'pt-br', locale: 'pt-BR'},
  ];
  const translation = 'src/locale/messages.pt-BR.xlf';
  return {
    project: {
      i18n: {sourceLocale: {code: 'en-GB'}, locales: {'pt-BR': {translation}}},
      architect: {
        build: {
          options: {localize: ['pt-BR', 'en-GB']},
          configurations: {production: {}, serve: {localize: ['en-GB']}},
        },
      },
    },
    languages,
    schemaLanguages: languages.map(({code, locale}) => ({properties: {code: {const: code}, locale: {const: locale}}})),
    goCodes: ['pt-br', 'en'],
    goFiles: ['en.json', 'pt-br.json'],
    catalogs: [translation, 'src/locale/messages.xlf'],
    environments: {'environment.prod.ts': structuredClone(languages)},
  };
}

test('compares exact language mappings independently of order and the serve subset', () => {
  const data = languagesFixture();
  checkLanguages(data);
  const [en, pt] = data.environments['environment.prod.ts'];
  [en.locale, pt.locale] = [pt.locale, en.locale];
  assert.throws(() => checkLanguages(data), /environment.prod.ts/);
});

test('rejects Helm schema mappings that differ from the Angular build', () => {
  const data = languagesFixture();
  data.schemaLanguages[0].properties.locale.const = 'pt-BR';
  assert.throws(() => checkLanguages(data), /values\.schema\.json/);
});

test('rejects missing, extra and duplicate locales and files', () => {
  const data = languagesFixture();
  assert.throws(() => checkLanguages({...data, goCodes: [...data.goCodes, 'fr']}), /chart\/values.yaml codes/);
  assert.throws(() => checkLanguages({...data, goFiles: ['en.json']}), /Go translations/);
  assert.throws(() => checkLanguages({...data, catalogs: [...data.catalogs, 'extra.xlf']}), /Angular translations/);
  const {build} = data.project.architect;
  build.configurations.production.localize = ['pt-BR'];
  assert.throws(() => checkLanguages(data), /production localize/);
  build.configurations.production.localize = ['pt-BR', 'en-GB', 'en-GB'];
  assert.throws(() => checkLanguages(data), /production localize/);
});

test('validates XLIFF language headers including the base English source', () => {
  const catalog = xml(unit(x, target(x)));
  checkCatalog(catalog, 'ru', reference, {sourceLocale: 'en-GB', targetLocale: 'ru'});
  assert.throws(() => checkCatalog(catalog, 'ru', reference, {sourceLocale: 'de'}), /source-language/);
  assert.throws(() => checkCatalog(catalog, 'fr', reference, {targetLocale: 'fr'}), /target-language/);
});
