import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';

test('achievement descriptions survive an unavailable counter and Refresh restores the count', async ({page}) => {
  let available = false;
  await page.route('**/api/v3/achievements/statistics', (route) =>
    available
      ? route.fulfill({json: {items: [{code: 'picture-inspector-bronze', usersCount: '17'}]}})
      : route.fulfill({status: 503, json: {message: 'Statistics unavailable'}}),
  );
  await openPage(page, '/achievements');
  const award = page.locator('#picture-inspector-bronze');
  await expect(award.getByRole('heading', {name: 'Bronze Picture Inspector'})).toBeVisible();
  await expect(award).not.toContainText('users earned');
  const refresh = page.getByRole('button', {name: 'Refresh'});
  await expect(refresh).toBeVisible();
  available = true;
  await refresh.click();
  await expect(award).toContainText('17 users earned this');
});

test('donation history retries locally and shows the sum and purpose', async ({page}) => {
  let available = false;
  await page.route('**/api/v3/donations/transactions*', (route) => {
    if (!available) return route.fulfill({status: 503, json: {message: 'Donations unavailable'}});
    return route.fulfill({json: {items: [{sum: 12345, currency: 'EUR', purpose: 'Storage disks', userId: '0'}]}});
  });
  await Promise.all([page.waitForResponse('**/api/v3/donations/transactions*'), openPage(page, '/donate/log')]);
  const refresh = page.getByRole('button', {name: 'Refresh'});
  await expect(refresh).toBeVisible();
  available = true;
  await refresh.click();
  await expect(page.getByRole('row').filter({hasText: 'Storage disks'})).toContainText('123.45');
});

test('switching the pulse period replaces the empty state with monthly activity', async ({page}) => {
  await page.route('**/api/v3/statistics/pulse*', (route) => {
    if (new URL(route.request().url()).searchParams.get('period') !== 'MONTH') {
      return route.fulfill({json: {labels: [], grid: []}});
    }
    return route.fulfill({json: {labels: ['October'], grid: [{userId: '0', color: '#334455', line: [19]}]}});
  });
  await openPage(page, '/pulse');
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  const month = page.getByRole('button', {name: 'Month', exact: true});
  await month.click();
  await expect(month).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('table')).toContainText('Other participants');
  await expect(page.getByRole('table')).toContainText('19');
});

test('a guest can switch copyright forms without losing the unfinished notice', async ({page}) => {
  await openPage(page, '/copyright');
  await page.locator('#copyright-name').fill('Test photographer');
  await page.getByRole('button', {name: 'Appeal a takedown'}).click();
  await expect(page.locator('#copyright-appeal-name')).toBeEmpty();
  await page.locator('#copyright-appeal-name').fill('Appeal author');
  await page.getByRole('button', {name: 'Submit a notice'}).click();
  await expect(page.locator('#copyright-name')).toHaveValue('Test photographer');
  await expect(page.locator('button[type=submit]').last()).toBeDisabled();
});

test('switching map modes keeps the current view in the shared link and language menu', async ({page}) => {
  await openPage(page, '/map?lat=52&lng=12&zoom=6');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const map = page.locator('app-map');
  const pictures = map.getByRole('link', {name: 'Pictures', exact: true});
  await pictures.click();
  await expect(page).toHaveURL(/mode=pictures/);
  await expect(pictures).toHaveClass(/active/);
  const language = page.getByRole('button', {name: 'Language English'});
  const russianMap = page.getByRole('link', {name: 'Русский', exact: true});
  await language.click();
  await expect(russianMap).toBeVisible();
  await expect(russianMap).toHaveJSProperty('href', 'https://www.autowp.ru/map' + new URL(page.url()).search);
  await language.click();
  await map.getByRole('link', {name: 'Objects'}).click();
  await expect(page).not.toHaveURL(/mode=pictures/);
  const view = new URL(page.url()).searchParams;
  expect(Number(view.get('lat'))).toBeCloseTo(52, 0);
  expect(Number(view.get('lng'))).toBeCloseTo(12, 0);
  expect(view.get('zoom')).toBe('6');
});

for (const [resource, path] of [
  ['poll', '/voting/2abc'],
  ['forum section', '/forums/999'],
  ['factory', '/factories/999'],
  ['museum', '/museums/999'],
  ['twin group', '/twins/group/999'],
  ['cutaway brand', '/cutaway/brands/absent'],
]) {
  test('a direct link to a missing ' + resource + ' returns a readable 404', async ({page}) => {
    const response = await openPage(page, path);
    expect(response.status()).toBe(404);
    await expect(page.getByRole('heading', {name: 'Page not found'})).toBeVisible();
  });
}

for (const path of ['/forums/message/0', '/info/text/0']) {
  test('an invalid ID shows a readable not-found screen at ' + path, async ({page}) => {
    await openPage(page, path);
    await expect(page.getByRole('heading', {name: 'Page not found'})).toBeVisible();
  });
}

test('the fundraiser distinguishes donations and hosting charges and omits unsupported currencies', async ({page}) => {
  await page.route('**/api/v3/donations/transactions*', (r) =>
    r.fulfill({
      json: {
        items: [
          {currency: 'EUR', sum: 50000, purpose: 'New disks', contributor: 'Archive club'},
          {currency: 'EUR', sum: -4200, purpose: 'Hosting charge'},
          {currency: 'XYZ', sum: 99999, purpose: 'Unknown currency'},
        ],
      },
    }),
  );
  await openPage(page, '/');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const panel = page.locator('app-index-donate');
  const donation = panel.locator('.donations .progress-bar');
  await expect(donation).toHaveCount(1);
  await donation.hover();
  await expect(page.getByRole('tooltip')).toContainText('Archive club');
  await panel.locator('.monthly-goal .bg-danger').hover();
  await expect(page.getByRole('tooltip').filter({hasText: 'Hosting charge'})).toContainText('42');
});

test('the theme-of-the-day donation confirmation links back to the theme choice', async ({page}) => {
  await openPage(page, '/donate/vod/success');
  await expect(page.getByRole('heading', {name: 'Donate success'})).toBeVisible();
  await expect(page.getByText('Thank you for your support.')).toBeVisible();
  await expect(page.getByRole('link', {name: 'Theme of the day', exact: true})).toHaveAttribute('href', '/donate/vod');
});

test('the navigation retries its category menu on reopening after an API outage', async ({page}) => {
  let reads = 0;
  await page.route('**/api/v3/items/search', (r) => {
    if (r.request().postDataJSON().options?.typeId !== 'ITEM_TYPE_CATEGORY') return r.fallback();
    return ++reads === 1
      ? r.fulfill({status: 503, json: {message: 'Categories unavailable'}})
      : r.fulfill({
          json: {items: [{id: '51', catname: 'hatchbacks', nameText: 'European hatchbacks', descendantsCount: 15}]},
        });
  });
  await openPage(page, '/rules');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const menu = page.getByRole('button', {name: 'Categories', exact: true});
  await menu.click();
  await expect(page.getByRole('alert').filter({hasText: 'Categories unavailable'})).toBeVisible();
  await menu.click();
  await menu.click();
  await expect(page.getByRole('link', {name: /European hatchbacks.*15/})).toHaveAttribute(
    'href',
    '/category/hatchbacks',
  );
  expect(reads).toBe(2);
});

const photographer = {id: '84', identity: 'test-photographer', name: 'Test Photographer'};
const translator = {id: '86', identity: 'archive-translator', name: 'Archive Translator'};

async function serveCommunityProfiles(page) {
  await page.route('**/api/v3/users?**', (route) => {
    const ids = new URL(route.request().url()).searchParams.getAll('id');
    if (!ids.length) return route.fallback();
    return route.fulfill({json: {items: [photographer, translator].filter((user) => ids.includes(user.id))}});
  });
}

test('a reader opens the credited donor from a transaction while an anonymous donation stays unattributed', async ({
  page,
}) => {
  await serveCommunityProfiles(page);
  await page.route('**/api/v3/donations/transactions*', (route) =>
    route.fulfill({
      json: {
        items: [
          {userId: '0', currency: 'USD', sum: 750, purpose: 'Hosting'},
          {userId: photographer.id, currency: 'EUR', sum: 4205, purpose: 'Archive scans'},
        ],
      },
    }),
  );
  await openPage(page, '/donate/log');
  const anonymous = page.getByRole('row').filter({hasText: 'Hosting'});
  await expect(anonymous.getByRole('cell')).toHaveText(['', '', 'US$7.50', 'Hosting']);
  const credited = page.getByRole('row').filter({hasText: 'Archive scans'});
  await expect(credited.getByRole('cell', {name: '€42.05', exact: true})).toBeVisible();
  await credited.getByRole('link', {name: photographer.name}).click();
  await expect(page.getByRole('heading', {name: photographer.name, exact: true})).toBeVisible();
});

test('the yearly pulse associates activity with each participant and links the chart legend to their profile', async ({
  page,
}) => {
  await serveCommunityProfiles(page);
  await page.route('**/api/v3/statistics/pulse*', (route) => {
    const year = new URL(route.request().url()).searchParams.get('period') === 'YEAR';
    return route.fulfill({
      json: year
        ? {
            labels: ['January', 'February'],
            grid: [
              {userId: translator.id, color: '#334455', line: [7, 0]},
              {userId: photographer.id, color: '#998877', line: [2, 11]},
            ],
          }
        : {labels: [], grid: []},
    });
  });
  await openPage(page, '/pulse');
  await page.getByRole('button', {name: 'Year', exact: true}).click();
  const table = page.getByRole('table');
  await expect(table.getByRole('columnheader')).toHaveText(['User', 'January', 'February']);
  for (const [user, values] of [
    [translator, ['7', '0']],
    [photographer, ['2', '11']],
  ]) {
    await expect(table.getByRole('row').filter({hasText: user.name}).getByRole('cell')).toHaveText(values);
  }
  await page.locator('app-pulse').getByRole('link', {name: photographer.name}).click();
  await expect(page.getByRole('heading', {name: photographer.name, exact: true})).toBeVisible();
});

test('a reader finds the credited translator and opens a contributor from the project page', async ({page}) => {
  await serveCommunityProfiles(page);
  await page.route('**/api/v3/project', (route) =>
    route.fulfill({
      json: {contributors: [photographer.id], frTranslator: translator.id, totalItems: 40, picturesSize: 128},
    }),
  );
  await openPage(page, '/about');
  const credits = page.locator('app-about remark');
  const translation = credits.getByRole('paragraph').filter({hasText: 'French site translation'});
  await expect(translation.getByRole('link', {name: translator.name})).toHaveAttribute(
    'href',
    '/users/' + translator.identity,
  );
  await expect(credits.getByRole('link', {name: translator.name})).toHaveCount(1);
  await credits.getByRole('link', {name: photographer.name}).click();
  await expect(page.getByRole('heading', {name: photographer.name, exact: true})).toBeVisible();
});
