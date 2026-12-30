import {defineConfig} from '@playwright/test';

export default defineConfig({
  testDir: './e2e',
  workers: process.env.CI ? 2 : 1,
  forbidOnly: !!process.env.CI,
  outputDir: './tmp/ui-results',
  reporter: [['list'], ['junit', {outputFile: 'tmp/ui-junit.xml'}]],
  globalTeardown: './e2e/report-coverage.mjs',
  use: {
    baseURL: 'https://en.wheelsage.org',
    channel: 'chrome',
    screenshot: 'only-on-failure',
    serviceWorkers: 'block',
  },
  webServer: {
    command: 'node e2e/stand.mjs',
    url: 'http://127.0.0.1:8080/health/ui',
    reuseExistingServer: false,
  },
});
