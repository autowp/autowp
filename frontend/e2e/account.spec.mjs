import {expect} from '@playwright/test';

import {gotoPage, openPage, reloadPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test('a guest signs in with Keycloak and returns to their private email page', async ({page, request}) => {
  test.setTimeout(60000);
  await signIn(page, request, '/account/email');
  await expect(page.getByRole('heading', {name: 'My e-mail'})).toBeVisible();
  await expect(page.getByRole('link', {name: 'ui-reader@example.test'})).toHaveAttribute(
    'href',
    'mailto:ui-reader@example.test',
  );
});

test('restoring an accepted account never opens the terms dialog while its profile loads', async ({page, request}) => {
  await signIn(page, request, '/account/email');
  await expect(page.getByRole('link', {name: 'ui-reader@example.test'})).toBeVisible();
  await page.getByRole('button', {name: 'Reject non-essential'}).click();

  const started = Promise.withResolvers();
  const resume = Promise.withResolvers();
  await page.route('**/api/v3/users/me', async (route) => {
    started.resolve();
    await resume.promise;
    await route.fallback();
  });
  const dialog = page.getByRole('dialog', {name: 'Terms of Service'});
  try {
    await reloadPage(page, {waitUntil: 'domcontentloaded'});
    await started.promise;
    await expect(page.getByRole('link', {name: 'Personal messages'})).toBeVisible();
    await expect(dialog).toHaveCount(0);
  } finally {
    resume.resolve();
  }
  await expect(page.getByRole('link', {name: 'ui-reader@example.test'})).toBeVisible();
  await expect(dialog).toHaveCount(0);
});

test('a failed terms check can be retried and an outstanding agreement still requires acceptance', async ({
  page,
  request,
}) => {
  await signIn(page, request, '/account/email');
  await expect(page.getByRole('link', {name: 'ui-reader@example.test'})).toBeVisible();
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  let calls = 0;
  await page.route('**/api/v3/users/me', (route) => {
    calls++;
    return calls === 1
      ? route.fulfill({status: 503, json: {message: 'Profile temporarily unavailable'}})
      : route.fulfill({json: {id: '41', identity: 'ui-reader', termsAcceptanceRequired: true}});
  });
  await page.route('**/api/v3/account/terms-acceptance', (route) => {
    expect(route.request().postDataJSON()).toEqual({userId: '41', version: 1});
    return route.fulfill({json: {}});
  });
  await reloadPage(page, {waitUntil: 'domcontentloaded'});
  const dialog = page.getByRole('dialog', {name: 'Terms of Service'});
  await dialog.getByRole('button', {name: 'Refresh'}).click();
  await dialog.getByRole('button', {name: 'Accept and continue'}).click();
  await expect(dialog).toHaveCount(0);
});

test('opening the sign-in page with an existing session returns to the referring account page', async ({
  page,
  request,
}) => {
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const account = page.url();
  await gotoPage(page, '/login', {referer: account, waitUntil: 'domcontentloaded'});
  await expect(page).toHaveURL(account);
  await expect(page.getByRole('heading', {name: 'My e-mail'})).toBeVisible();
});

test('a guest can read the public catalogue while the sign-in provider is unavailable', async ({page}) => {
  await page.context().route('https://auth.wheelsage.org/**', (route) => route.abort());
  await openPage(page, '/lancia');
  await expect(page.getByRole('heading', {name: 'Lancia', exact: true})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Sign in', exact: true})).toBeVisible();
});
