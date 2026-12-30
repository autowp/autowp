import {test as base, expect} from '@playwright/test';
import {mkdir, writeFile} from 'node:fs/promises';

import {routeTestRealm} from './sign-in.mjs';

const snapshots = new WeakMap();

// Chromium discards the outgoing document's counters on a hard navigation.
export async function snapshotPage(page) {
  if (page.url() !== 'about:blank') await snapshots.get(page)();
}

export async function reloadPage(page, options) {
  await snapshotPage(page);
  return page.reload(options);
}

export async function gotoPage(page, path, options) {
  await snapshotPage(page);
  return page.goto(path, options);
}

export async function openPage(page, path) {
  const response = await gotoPage(page, path);
  // Wait for Angular to claim its server-rendered root before clicking links or filling controls.
  await page.locator('app-root[ng-version]:not([ngh])').waitFor({state: 'attached', timeout: 20000});
  return response;
}

// Keep the public HTTPS origin used by SSR transfer state inside an isolated browser context.
export const test = base.extend({
  // Route handlers use the realm's userinfo endpoint until the browser context is drained.
  request: async ({context}, use) => {
    await use(context.request);
  },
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
    // Guests also complete the real silent SSO check against the disposable realm.
    await routeTestRealm(context);
    const errors = [];
    page.on('pageerror', (error) => errors.push(error.message));
    const profiler = await context.newCDPSession(page);
    await profiler.send('Profiler.enable');
    const entries = [];
    const record = ({result}) => {
      for (const {url, functions} of result) {
        if (url.startsWith('https://en.wheelsage.org/') && url.endsWith('.js')) entries.push({url, functions});
      }
    };
    profiler.on('Profiler.preciseCoverageDeltaUpdate', record);
    await profiler.send('Profiler.startPreciseCoverage', {
      callCount: true,
      detailed: true,
      allowTriggeredUpdates: true,
    });
    const collect = async () => record(await profiler.send('Profiler.takePreciseCoverage'));
    snapshots.set(page, collect);
    // A renderer can discard the preceding document's counters on navigation.
    // Sample deltas without blocking document requests or capturing application data.
    let pending;
    let samplingError;
    const sample = () => {
      if (!pending)
        pending = collect()
          .catch((error) => {
            samplingError = error;
          })
          .finally(() => {
            pending = undefined;
          });
    };
    // Links, form submissions and sign-in redirects can leave the document without a test navigation call.
    const onRequest = (request) => {
      if (request.isNavigationRequest()) sample();
    };
    page.on('request', onRequest);
    const timer = setInterval(sample, 500);
    try {
      await use(page);
    } finally {
      page.off('request', onRequest);
      clearInterval(timer);
      await pending;
      await collect();
      await profiler.send('Profiler.stopPreciseCoverage');
      await profiler.detach();
      await mkdir(testInfo.outputDir, {recursive: true});
      await writeFile(testInfo.outputPath('js-ranges.json'), JSON.stringify(entries));
      // Keep new requests off the network while in-flight fixture handlers finish using the context.
      await context.setOffline(true);
      await page.unrouteAll({behavior: 'wait'});
      await context.unrouteAll({behavior: 'wait'});
    }
    if (samplingError) throw samplingError;
    expect(errors).toEqual([]);
  },
});
