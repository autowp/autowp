import {expect} from '@playwright/test';

import {gotoPage, openPage, reloadPage, test} from './browser.mjs';
import {signIn, signInWithForm} from './sign-in.mjs';

test('a guest signs in, returns to their private email page and opens their email settings in Keycloak', async ({
  page,
  request,
}) => {
  test.setTimeout(60000);
  await signInWithForm(page, request, '/account/email');
  await expect(page.getByRole('heading', {name: 'My e-mail'})).toBeVisible();
  await expect(page.getByRole('link', {name: 'ui-reader@example.test'})).toHaveAttribute(
    'href',
    'mailto:ui-reader@example.test',
  );
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'Change', exact: true}).click();
  await expect(page.getByRole('textbox', {name: /email/i})).toHaveValue('ui-reader@example.test');
});

test('a reader opens their personal information in Keycloak from their profile', async ({page, request}) => {
  await signIn(page, request, '/account/profile');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('app-account-profile').getByRole('link', {name: 'Change', exact: true}).click();
  await expect(page.getByRole('textbox', {name: /first name/i})).toHaveValue('UI');
  await expect(page.getByRole('textbox', {name: /last name/i})).toHaveValue('Reader');
  await expect(page).toHaveURL((url) => url.origin === 'https://auth.wheelsage.org');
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
  let acceptances = 0;
  await page.route('**/api/v3/account/terms-acceptance', (route) => {
    expect(route.request().postDataJSON()).toEqual({userId: '41', version: 1});
    if (++acceptances === 1) return route.fulfill({status: 503, json: {message: 'Acceptance unavailable'}});
    return route.fulfill({json: {}});
  });
  await reloadPage(page, {waitUntil: 'domcontentloaded'});
  const dialog = page.getByRole('dialog', {name: 'Terms of Service'});
  await dialog.getByRole('button', {name: 'Refresh'}).click();
  await dialog.getByRole('button', {name: 'Accept and continue'}).click();
  await expect(dialog.getByRole('alert')).toHaveText('Acceptance unavailable');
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

for (const [path, referrer, destination] of [
  ['/signup', 'https://en.wheelsage.org/login', '/'],
  ['/login', 'https://example.test/', '/'],
  ['/login', 'https://en.wheelsage.org/articles/test-drive', '/articles/test-drive'],
]) {
  test(path + ' chooses a local return destination for ' + referrer, async ({page}) => {
    const origin = 'https://en.wheelsage.org';
    await gotoPage(page, path, {referer: referrer, waitUntil: 'domcontentloaded'});
    await expect(page).toHaveURL(
      (url) =>
        url.origin === 'https://auth.wheelsage.org' &&
        url.pathname.endsWith(path === '/signup' ? '/registrations' : '/auth'),
    );
    expect(new URL(page.url()).searchParams.get('redirect_uri')).toBe(origin + destination);
  });
}

test('after a curator signs out the next reader on the same browser sees their own email and public catalogue controls', async ({
  page,
  request,
}) => {
  test.setTimeout(90000);
  await signInWithForm(page, request, '/account/email', 'ui-curator');
  await expect(page.getByRole('link', {name: 'ui-curator@example.test'})).toBeVisible();
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/lancia');
  await expect(page.locator('a[href="/moder/items/item/41"]').first()).toBeVisible();
  await page.getByRole('button', {name: 'More', exact: true}).click();
  await page.getByRole('button', {name: 'Sign out', exact: true}).click();
  await expect(page.getByRole('button', {name: 'Sign in', exact: true})).toBeVisible({timeout: 20000});
  await expect(page.locator('a[href="/moder/items/item/41"]')).toHaveCount(0);
  await signInWithForm(page, request, '/account/email');
  await expect(page.getByRole('link', {name: 'ui-reader@example.test'})).toBeVisible();
  await openPage(page, '/lancia');
  await expect(page.getByRole('link', {name: 'Personal messages'})).toBeVisible();
  await expect(page.getByRole('heading', {name: 'Lancia', exact: true})).toBeVisible();
  await expect(page.locator('a[href="/moder/items/item/41"]')).toHaveCount(0);
});

test('a photographer without a public alias can open their portfolio from the account and return to their profile', async ({
  page,
  request,
}) => {
  test.setTimeout(60000);
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const photographer = {
    id: '41',
    name: 'Turin photographer',
    identity: '',
    picturesAdded: 9,
    picturesAcceptedCount: 8,
    contacts: [],
  };
  await page.route('**/api/v3/users/me', async (r) => {
    expect(await r.request().headerValue('authorization')).toBeTruthy();
    return r.fulfill({json: photographer});
  });
  await page.route(/\/api\/v3\/users\/41(?:\?|$)/u, (r) => {
    return r.fulfill({json: photographer});
  });
  await page.route('**/api/v3/items/search', (r) => {
    const {options} = r.request().postDataJSON();
    if (options.descendant?.pictureItemsByItemId?.pictures?.ownerId !== '41') return r.fallback();
    return r.fulfill({json: {items: [{id: '51', catname: 'fiat', nameOnly: 'Fiat', descendantPicturesCount: 8}]}});
  });
  // The retry control makes the signed-in navigation taller than a single row.
  await page.route('**/api/v3/messaging/messages-new-count', (route) => route.fulfill({status: 503, json: {}}));
  await reloadPage(page);
  const portfolio = page.getByRole('link', {name: /My pictures/});
  await expect(portfolio).toHaveAttribute('href', '/users/user41/pictures');
  await portfolio.click();
  await expect(page.getByRole('link', {name: 'Fiat', exact: true}).last()).toHaveAttribute(
    'href',
    '/users/user41/pictures/fiat',
  );
  const profileLink = page.getByRole('navigation', {name: 'breadcrumb'}).getByRole('link', {name: photographer.name});
  await expect(profileLink).toHaveAttribute('href', '/users/user41');
  await expect(page.locator('#main-nav').getByRole('button', {name: 'Refresh'})).toBeVisible();
  await profileLink.click();
  await expect(page.getByRole('heading', {name: photographer.name})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Send personal message'})).toHaveCount(0);
  await expect(page.getByRole('link', {name: "User's pictures"})).toHaveAttribute('href', '/users/user41/pictures');
});

test('a signed-in reader starts the password change for their own account in Keycloak', async ({page, request}) => {
  await signInWithForm(page, request, '/account/access');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const authorization = page.waitForRequest((req) => {
    const url = new URL(req.url());
    return url.origin === 'https://auth.wheelsage.org' && url.searchParams.get('kc_action') === 'UPDATE_PASSWORD';
  });
  await page.getByRole('button', {name: 'Change password', exact: true}).click();
  const url = new URL((await authorization).url());
  expect(url.searchParams.get('redirect_uri')).toBe('https://en.wheelsage.org/account/access');
  expect(url.searchParams.get('ui_locales')).toBe('en');
  await expect(page.locator('#password-new')).toBeVisible();
  await expect(page.locator('#password-confirm')).toBeVisible();
});

for (const [path, entry] of [
  ['/upload?item_id=42', 'the selected upload target'],
  ['/lancia/delta', 'the catalogue header'],
]) {
  test('a photographer signs in from ' + entry + ' and resumes on the same page', async ({page, request}) => {
    const upload = path.startsWith('/upload');
    await signInWithForm(page, request, path, 'ui-reader', async () => {
      await openPage(page, path);
      await page.getByRole('button', {name: 'Reject non-essential'}).click();
      const entryPoint = upload
        ? page.getByText('Only registered users can upload pictures').locator('..')
        : page.locator('#main-nav');
      await entryPoint.getByRole('button', {name: 'Sign in'}).click();
    });
    await expect(page.getByRole('link', {name: 'Personal messages'})).toBeVisible();
    if (upload) {
      await expect(page.getByLabel('Image file')).toBeVisible();
      await expect(page.getByText('Lancia Delta', {exact: true}).first()).toBeVisible();
    } else {
      await expect(page.getByRole('heading', {name: 'Lancia Delta', level: 1})).toBeVisible();
    }
  });
}
