import {XmlParser} from '@angular/compiler';
import {readFileSync} from 'node:fs';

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

export function checkCatalog(xml, file, reference, translated = false) {
  const {rootNodes, errors} = new XmlParser().parse(xml, file, {tokenizeExpansionForms: true});
  if (errors.length) throw new Error(`${file}: ${errors[0]}`);
  const [root] = children({children: rootNodes}, 'xliff');
  const units =
    root &&
    children(root, 'file').flatMap((section) =>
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
    if (translated) {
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
  const locales = Object.values(JSON.parse(read('angular.json')).projects.wheelsage.i18n.locales);
  const extracted = 'tmp/i18n/messages.xlf';
  const reference = checkCatalog(read(extracted), extracted);
  const source = 'src/locale/messages.xlf';
  checkCatalog(read(source), source, reference);
  for (const {translation} of locales) checkCatalog(read(translation), translation, reference, true);
  console.log(`Checked ${reference.size} messages in ${locales.length} locales.`);
}
