import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';
import {inboxPicture} from './photo-fixtures.mjs';

test('a blocked visitor sees the private ban reason only after hydration', async ({page}) => {
  await page.route('**/api/v3/traffic/ip?**', (route) =>
    route.fulfill({json: {blacklist: {reason: 'Temporary test restriction', until: '2027-01-03T00:00:00Z'}}}),
  );
  const response = await openPage(page, '/error-403');
  expect(response.status()).toBe(403);
  expect(await response.text()).not.toContain('Temporary test restriction');
  await expect(page.getByRole('heading', {name: 'Access denied'})).toBeVisible();
  await expect(page.getByText('Reason: Temporary test restriction')).toBeVisible();
  await expect(page.getByText(/Blocked until/)).toContainText('2027');
});

test('the mascots gallery links to approved mascot photographs', async ({page}) => {
  const picture = inboxPicture('701');
  await page.route('**/api/v3/pictures/search', (route) => {
    const {options} = route.request().postDataJSON();
    expect(options.status).toBe('PICTURE_STATUS_ACCEPTED');
    expect(options.pictureItem.perspectiveId).toBe(23);
    return route.fulfill({json: {items: [{...picture, status: options.status}]}});
  });
  await openPage(page, '/mascots');
  await expect(page.getByRole('heading', {name: 'Mascots'})).toBeVisible();
  await expect(page.locator('app-thumbnail a[href="/picture/test-701"]').first()).toBeVisible();
});

test('the twins index keeps both logo and brand name linked to the brand collection', async ({page}) => {
  await page.route('**/api/v3/twins/brands?**', (route) =>
    route.fulfill({json: {items: [{id: '41', name: 'Lancia', catname: 'lancia', count: 12, newCount: 2}]}}),
  );
  await page.route('**/api/v3/brands/icons', (route) =>
    route.fulfill({json: {image: '/favicons/favicon-32x32.png', css: '/test-brands.css'}}),
  );
  await page.route('**/test-brands.css', (route) => route.fulfill({contentType: 'text/css', body: ''}));
  await openPage(page, '/twins');
  const collection = page.locator('app-twins-index');
  await expect(collection.getByRole('link', {name: 'Lancia', exact: true})).toHaveCount(2);
  await expect(collection.locator('h4')).toContainText('10');
  await expect(collection.locator('h4')).toContainText('+2');
  await expect(collection.locator('.brandicon')).toHaveAttribute('href', '/twins/lancia');
  await expect(page.locator('link#brands-css')).toHaveCount(1);
});

test('a brand ranking keeps its brand when switching the measured characteristic', async ({page}) => {
  await openPage(page, '/lancia/mosts/fastest');
  const ranking = page.locator('app-catalogue-mosts');
  await expect(ranking).toContainText('215');
  await ranking.locator('.mosts-header .dropdown-toggle').first().click();
  await ranking.getByRole('link', {name: /slowest/i}).click();
  await expect(page).toHaveURL(/\/lancia\/mosts\/slowest/);
  await expect(ranking).toContainText('155');
});

test('online visitors can be refreshed without reopening the directory dialog', async ({page}) => {
  let count = 0;
  await page.route('**/api/v3/users?**', (route) => {
    if (new URL(route.request().url()).searchParams.get('isOnline') !== 'true') return route.fallback();
    return route.fulfill({
      json: {items: ++count === 1 ? [{id: '81', identity: 'ada', name: 'Ada', route: ['/users', 'ada']}] : []},
    });
  });
  await openPage(page, '/rules');
  await expect(page.getByRole('heading', {name: 'Rules'})).toBeVisible();
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'More', exact: true}).click();
  await page.getByRole('button', {name: 'Who is online?'}).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('link', {name: 'Ada'})).toHaveAttribute('href', '/users/ada');
  await dialog.getByRole('button', {name: 'Refresh'}).click();
  await expect(dialog).toContainText('Nothing found');
  await dialog.getByRole('button', {name: 'Close', exact: true}).last().click();
  await expect(dialog).toHaveCount(0);
});
