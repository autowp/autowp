import {CoverageReport} from 'monocart-coverage-reports';
import {glob, mkdir, readFile} from 'node:fs/promises';
import {basename, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';

const assets = 'tmp/ui-build/browser/en-GB';
const readJson = async (path) => JSON.parse(await readFile(path, 'utf8'));

export default async function reportCoverage() {
  const ranges = new Map();
  for await (const path of glob('tmp/ui-results/**/js-ranges.json')) {
    for (const {url, functions} of await readJson(path)) {
      const file = basename(new URL(url).pathname);
      if (!ranges.has(file)) ranges.set(file, []);
      ranges.get(file).push(functions);
    }
  }
  if (!ranges.size) throw new Error('Chrome returned no JavaScript coverage');

  const report = new CoverageReport({
    name: 'Angular UI',
    outputDir: 'coverage/ui',
    reports: ['lcovonly', ['cobertura', {file: 'cobertura.xml', projectRoot: resolve('..')}], 'json-summary'],
    sourceFilter: 'src/app/**/*.ts',
  });
  await mkdir('coverage/ui', {recursive: true});
  report.cleanCache();
  report.clean();

  // Visit lazy chunks as well, so opening fewer pages cannot inflate the percentage.
  for await (const path of glob(assets + '/*.js.map')) {
    const sourceMap = await readJson(path);
    if (!sourceMap.sources.some((name) => name.includes('src/app/'))) continue;
    const script = path.slice(0, -4);
    const source = await readFile(script, 'utf8');
    // Angular's localized maps use paths relative to the build workspace.
    sourceMap.sources = sourceMap.sources.map((name) => {
      const app = name.match(/(?:^|\/)(src\/app\/.+)$/u);
      return app ? pathToFileURL(resolve(app[1])).href : name;
    });
    const uncovered = [
      {functionName: '', isBlockCoverage: true, ranges: [{startOffset: 0, endOffset: source.length, count: 0}]},
    ];
    for (const functions of ranges.get(basename(script)) ?? [uncovered]) {
      await report.add([{url: pathToFileURL(resolve(script)).href, source, sourceMap, functions}]);
    }
  }
  await report.generate();
  const {total} = await readJson('coverage/ui/coverage-summary.json');
  if (!total.lines.covered) throw new Error('No executed lines mapped back to src/app');
  console.log(`UI line coverage: ${total.lines.pct}% (${total.lines.covered}/${total.lines.total})`);
}
