import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';

test('achievement descriptions survive an unavailable counter and Refresh restores the count', async ({page}) => {
  await openPage(page, '/achievements');
  const award = page.locator('#picture-inspector-bronze');
  await expect(award.getByRole('heading', {name: 'Bronze Picture Inspector'})).toBeVisible();
  await expect(award).not.toContainText('users earned');
  await page.route('**/api/v3/achievements/statistics', (route) =>
    route.fulfill({json: {items: [{code: 'picture-inspector-bronze', usersCount: '17'}]}}),
  );
  await page.getByRole('button', {name: 'Refresh'}).click();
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

test('map mode switches preserve the coordinates in a shared link', async ({page}) => {
  await openPage(page, '/map?lat=52&lng=12&zoom=6');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const map = page.locator('app-map');
  const pictures = map.getByRole('link', {name: 'Pictures', exact: true});
  await pictures.click();
  await expect(page).toHaveURL(/mode=pictures/);
  await expect(pictures).toHaveClass(/active/);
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
