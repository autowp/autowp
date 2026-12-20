import {XmlParser} from '@angular/compiler';
import {readdirSync, readFileSync} from 'node:fs';
import {parse} from 'yaml';

function sameList(label, actual, expected) {
  const values = [...actual].sort();
  const wanted = [...expected].sort();
  if (new Set(values).size !== values.length || JSON.stringify(values) !== JSON.stringify(wanted)) {
    throw new Error(`${label}: expected [${wanted.join(', ')}] exactly once, got [${values.join(', ')}]`);
  }
}

export function checkLanguages({project, languages, schemaLanguages, goCodes, goFiles, catalogs, environments}) {
  const {sourceLocale, locales} = project.i18n;
  const codes = languages.map(({code}) => code);
  const angularLocales = [sourceLocale.code, ...Object.keys(locales)];
  sameList('chart/values.yaml codes', codes, goCodes);
  sameList(
    'Go translations',
    goFiles,
    codes.map((code) => `${code}.json`),
  );
  sameList(
    'chart/values.yaml locales',
    languages.map(({locale}) => locale),
    angularLocales,
  );
  const build = project.architect.build;
  sameList('production localize', build.configurations.production.localize ?? build.options.localize, angularLocales);
  sameList('Angular translations', catalogs, [
    'src/locale/messages.xlf',
    ...Object.values(locales).map(({translation}) => translation),
  ]);
  // The runtime selects the API language code by the exact Angular LOCALE_ID.
  const pairs = (entries) => entries.map(({code, locale}) => `${code}=${locale}`);
  sameList(
    'chart/values.schema.json code and locale pairs',
    schemaLanguages.map(({properties}) => `${properties.code.const}=${properties.locale.const}`),
    pairs(languages),
  );
  for (const [file, entries] of Object.entries(environments)) {
    sameList(file, pairs(entries), pairs(languages));
  }
}

function children(node, name) {
  return node.children.filter((child) => child.name === name);
}

function id(node) {
  return node.attrs.find((attr) => attr.name === 'id')?.value;
}

// Source locations and equiv-text are compiler metadata, not translatable text.
function content(nodes) {
  return nodes.map((node) => {
    if (node.cases) {
      return [node.switchValue, node.type, node.cases.map((item) => [item.value, content(item.expression)])];
    }
    if (node.name === 'x' && id(node)) return {placeholder: id(node)};
    if (!node.name && typeof node.value === 'string') return node.value;
    throw new Error(`Unexpected XLIFF content at ${node.sourceSpan.start}`);
  });
}

function placeholders(nodes) {
  return nodes
    .filter((node) => node.placeholder)
    .map((node) => node.placeholder)
    .sort();
}

function checkPlaceholders(source, target) {
  if (JSON.stringify(placeholders(source)) !== JSON.stringify(placeholders(target))) return false;
  const expressions = source.filter(Array.isArray);
  const translations = target.filter(Array.isArray);
  if (expressions.length !== translations.length) return false;
  return expressions.every(([variable, type, cases], index) => {
    const [translatedVariable, translatedType, translatedCases] = translations[index];
    if (variable !== translatedVariable || type !== translatedType) return false;
    const forms = new Map(cases);
    // For example, Slavic languages add a "few" form to English plurals.
    return (
      translatedCases.some(([key]) => key === 'other') &&
      translatedCases.every(([key, value]) => checkPlaceholders(forms.get(key) ?? forms.get('other'), value))
    );
  });
}

export function checkCatalog(xml, file, reference, {sourceLocale, targetLocale} = {}) {
  const {rootNodes, errors} = new XmlParser().parse(xml, file, {tokenizeExpansionForms: true});
  if (errors.length) throw new Error(`${file}: ${errors[0]}`);
  const [root] = children({children: rootNodes}, 'xliff');
  const sections = root ? children(root, 'file') : [];
  for (const section of sections) {
    const attr = (name) => section.attrs.find((item) => item.name === name)?.value;
    // Older catalogs use the base language ("en") for the en-GB source.
    if (sourceLocale && ![new Intl.Locale(sourceLocale).language, sourceLocale].includes(attr('source-language'))) {
      throw new Error(`${file}: unexpected source-language, expected ${sourceLocale}`);
    }
    if (targetLocale && attr('target-language') !== targetLocale) {
      throw new Error(`${file}: expected target-language ${targetLocale}`);
    }
  }
  const units = sections.flatMap((section) =>
    children(section, 'body').flatMap((body) => children(body, 'trans-unit')),
  );
  if (!units?.length) throw new Error(`${file}: missing translation units`);
  const messages = new Map();
  for (const unit of units) {
    const key = id(unit);
    const location = `${file}:${unit.sourceSpan.start.line + 1} (${key})`;
    if (!key || messages.has(key)) throw new Error(`${location}: missing or duplicate ID`);
    const sources = children(unit, 'source');
    if (sources.length !== 1) throw new Error(`${location}: expected one source`);
    const source = content(sources[0].children);
    messages.set(key, JSON.stringify(source));
    if (reference && reference.get(key) !== messages.get(key))
      throw new Error(`${location}: obsolete ID or changed source`);
    if (targetLocale) {
      const targets = children(unit, 'target');
      if (targets.length !== 1 || !targets[0].children.some((node) => node.name || node.cases || node.value?.trim())) {
        throw new Error(`${location}: expected one non-empty target`);
      }
      // XLIFF 1.2 allows targets without a state. Reject explicit unfinished or unknown states.
      const state = targets[0].attrs.find((attr) => attr.name === 'state')?.value;
      if (state !== undefined && !['final', 'signed-off', 'translated'].includes(state)) {
        throw new Error(`${location}: unexpected translation state "${state}"`);
      }
      if (!checkPlaceholders(source, content(targets[0].children)))
        throw new Error(`${location}: placeholder mismatch`);
    }
  }
  for (const key of reference?.keys() ?? []) {
    if (!messages.has(key)) throw new Error(`${file}: missing ID ${key}`);
  }
  return messages;
}

if (import.meta.main) {
  const read = (file) => readFileSync(file, 'utf8');
  const project = JSON.parse(read('angular.json')).projects.wheelsage;
  const {
    locales,
    sourceLocale: {code: sourceLocale},
  } = project.i18n;
  const environments = {};
  for (const file of ['environment.ts', 'environment.dev.ts', 'environment.prod.ts']) {
    const {environment} = await import(`../src/environments/${file}`);
    environments[file] = environment.languages;
  }
  checkLanguages({
    project,
    languages: parse(read('../chart/values.yaml')).languages,
    schemaLanguages: JSON.parse(read('../chart/values.schema.json')).properties.languages.items.oneOf,
    goCodes: Object.keys(parse(read('../goautowp/defaults.yaml')).languages),
    goFiles: readdirSync('../goautowp/internal/i18nbundle').filter((name) => name.endsWith('.json')),
    catalogs: readdirSync('src/locale')
      .filter((name) => name.endsWith('.xlf'))
      .map((name) => `src/locale/${name}`),
    environments,
  });
  const extracted = 'tmp/i18n/messages.xlf';
  const reference = checkCatalog(read(extracted), extracted, undefined, {sourceLocale});
  const source = 'src/locale/messages.xlf';
  checkCatalog(read(source), source, reference, {sourceLocale});
  for (const [targetLocale, {translation}] of Object.entries(locales)) {
    checkCatalog(read(translation), translation, reference, {sourceLocale, targetLocale});
  }
  console.log(`Checked ${reference.size} messages in ${Object.keys(locales).length} translations of ${sourceLocale}.`);
}
