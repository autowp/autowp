import {expect, test as base} from '@playwright/test';
import {mkdir, writeFile} from 'node:fs/promises';

export async function openPage(page, path) {
  const response = await page.goto(path);
  // Wait for Angular to claim its server-rendered root before clicking links or filling controls.
  await page.locator('app-root[ng-version]:not([ngh])').waitFor({state: 'attached', timeout: 20000});
  return response;
}

// Keep the public HTTPS origin used by SSR transfer state inside an isolated browser context.
export const test = base.extend({
  page: async ({page, context}, use, testInfo) => {
    await context.routeWebSocket('**/*', (socket) => socket.close());
    await context.route('**/*', async (route) => {
      const url = new URL(route.request().url());
      if (url.origin !== 'https://en.wheelsage.org') return route.abort();
      const response = await route.fetch({
        url: 'http://127.0.0.1:8080' + url.pathname + url.search,
        maxRedirects: 0,
      });
      try {
        await route.fulfill({response});
      } finally {
        await response.dispose();
      }
    });
    const errors = [];
    page.on('pageerror', (error) => errors.push(error.message));
    await page.coverage.startJSCoverage({resetOnNavigation: false});
    try {
      await use(page);
    } finally {
      const entries = (await page.coverage.stopJSCoverage())
        .filter(({url}) => url.startsWith('https://en.wheelsage.org/') && url.endsWith('.js'))
        .map(({url, functions}) => ({url, functions}));
      await mkdir(testInfo.outputDir, {recursive: true});
      await writeFile(testInfo.outputPath('js-ranges.json'), JSON.stringify(entries));
      // Keep new requests off the network while in-flight fixture handlers finish using the context.
      await context.setOffline(true);
      await page.unrouteAll({behavior: 'wait'});
      await context.unrouteAll({behavior: 'wait'});
    }
    expect(errors).toEqual([]);
  },
});
