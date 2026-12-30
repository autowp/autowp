import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';

for (const [path, title] of [
  ['/cutaway', 'Cutaway illustration'],
  ['/top-view', 'Overhead prototype'],
]) {
  test(path + ' links visitors to published photos of the requested perspective', async ({page}) => {
    await openPage(page, path);
    await expect(page.getByRole('link', {name: title, exact: true})).toHaveAttribute('href', '/picture/tx7abc');
  });
}

test('the daily photo list separates alternative names and links to the previous publication day', async ({page}) => {
  await openPage(page, '/new/2026-12-26');
  await expect(page.getByRole('heading', {name: 'Lancia Delta', exact: true})).toBeVisible();
  await expect(page.getByRole('heading', {name: 'Saab-Lancia 600', exact: true})).toBeVisible();
  await expect(page.locator('a[href="/new/2026-12-24"]')).toBeVisible();
  await expect(page.getByRole('link', {name: 'Prototype 1', exact: true})).toHaveAttribute('href', '/picture/tx7abc');
});

test('user rankings replace picture totals with comment likes', async ({page}) => {
  await openPage(page, '/users/rating/pictures');
  await expect(page.getByRole('cell', {name: '137', exact: true})).toBeVisible();
  await page.getByRole('link', {name: 'Likes', exact: true}).click();
  await expect(page.getByRole('cell', {name: '42', exact: true})).toBeVisible();
  await expect(page.getByRole('cell', {name: '137', exact: true})).toHaveCount(0);
});

test('the event log keeps the article link when the author profile is unavailable', async ({page}) => {
  await openPage(page, '/log?article_id=13');
  const row = page.getByRole('row').filter({hasText: 'Updated road test'});
  await expect(row).toContainText('#84');
  await row.getByRole('link', {name: 'Road test'}).click();
  await expect(page.getByRole('heading', {name: 'Road test'})).toBeVisible();
});

test('vehicle-of-the-day selection carries the date and anonymous choice to the vehicle picker', async ({page}) => {
  await openPage(page, '/donate/vod');
  await page.locator('a[href*="date=2027-01-03"]').click();
  await expect(page.getByText('(busy)', {exact: false}).first()).toBeVisible();
  await page.getByRole('link', {name: 'Anonymously', exact: true}).click();
  const choose = page.getByRole('link', {name: 'Choose …'});
  await choose.click();
  await expect(page.getByRole('heading', {name: 'Select'})).toBeVisible();
  const params = new URL(page.url()).searchParams;
  expect(params.get('date')).toBe('2027-01-03');
  expect(params.get('anonymous')).toBe('1');
});

test('sorting a profile’s comments retains the user and resets the page', async ({page}) => {
  await openPage(page, '/users/test-photographer/comments?page=3');
  await page.route('**/api/v3/comments?**', (route) => {
    const params = new URL(route.request().url()).searchParams;
    if (params.get('order') !== 'VOTE_DESC') return route.fulfill({json: {items: []}});
    expect(params.get('userId')).toBe('84');
    return route.fulfill({
      json: {items: [{id: '55', preview: 'Annotated prototype', route: ['/picture', 'tx7abc'], vote: 8}]},
    });
  });
  await page.getByRole('link', {name: 'Positive', exact: true}).click();
  await expect(page.getByRole('link', {name: 'Annotated prototype'})).toHaveAttribute('href', '/picture/tx7abc#msg55');
  expect(new URL(page.url()).searchParams.has('page')).toBe(false);
});

test('factory products identify both the originating plant and the vehicle', async ({page}) => {
  await openPage(page, '/factories/61');
  await expect(page.getByRole('link', {name: 'Lancia Delta'})).toHaveAttribute('href', '/lancia/delta');
  await page.getByRole('link', {name: 'Products', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Products'})).toBeVisible();
  await expect(
    page.getByRole('navigation', {name: 'breadcrumb'}).getByRole('link', {name: 'Turin plant'}),
  ).toHaveAttribute('href', '/factories/61');
});

test('museum description remains visible while its photos are retried', async ({page}) => {
  const endpoint = '**/api/v3/pictures/search';
  await page.route(endpoint, (route) =>
    route.fulfill({status: 503, json: {message: 'Museum pictures temporarily unavailable'}}),
  );
  await openPage(page, '/museums/62');
  const failure = page.getByRole('alert').filter({hasText: 'Museum pictures temporarily unavailable'});
  await expect(failure).toBeVisible();
  const description = page.getByText('Historic prototypes on display', {exact: true});
  await expect(description).toBeVisible();
  await page.route(endpoint, (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: '73',
            identity: 'tx7abc',
            nameHtml: 'Museum exhibit',
            nameText: 'Museum exhibit',
            thumbMedium: {src: '/favicons/favicon-32x32.png', width: 32, height: 32},
          },
        ],
      },
    }),
  );
  await failure.getByRole('button', {name: 'Refresh'}).click();
  await expect(page.getByRole('img', {name: 'Museum exhibit'})).toBeVisible();
  await expect(description).toBeVisible();
});

test('category links keep the selected category when opening its photo list', async ({page}) => {
  await openPage(page, '/category');
  await page.getByRole('link', {name: 'European hatchbacks'}).click();
  await expect(page.getByRole('heading', {name: 'European hatchbacks'})).toBeVisible();
  await page.getByRole('link', {name: 'all pictures', exact: true}).click();
  await expect(page).toHaveURL(/category\/hatchbacks\/pictures$/);
  await expect(page.getByRole('link', {name: 'details', exact: true})).toHaveAttribute('href', '/category/hatchbacks');
});

test('changing chart parameters replaces a plotted series with its empty state', async ({page}) => {
  await page.route('**/api/v3/specification-charts', (route) =>
    route.fulfill({
      json: {
        parameters: [
          {id: '1', name: 'Power output'},
          {id: '2', name: 'Brake diameter'},
        ],
      },
    }),
  );
  await page.route('**/api/v3/specification-charts/1', (route) =>
    route.fulfill({
      json: {
        datasets: [{name: 'Prototype', values: {'2020': {type: 'FLOAT', floatValue: 28.5}}}],
      },
    }),
  );
  await page.route('**/api/v3/specification-charts/2', (route) => route.fulfill({json: {datasets: []}}));
  await openPage(page, '/chart');
  await expect(page.locator('canvas')).toBeVisible();
  await page.getByRole('button', {name: 'Brake diameter'}).click();
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  await expect(page.locator('canvas')).toHaveCount(0);
});

test('vehicle-of-the-day payment rechecks the price and date before handing off to the payment provider', async ({
  page,
}) => {
  let free = true,
    paid = false,
    price = 500;
  await page.route('**/api/v3/donations/vehicle-of-the-day', (route) =>
    route.fulfill({json: {sum: price, dates: [{date: '2027-01-03T12:00:00Z', free}]}}),
  );
  await page.route('https://yoomoney.ru/quickpay/confirm', (route) => {
    paid = true;
    return route.fulfill({body: 'Test provider'});
  });
  await page.route('**/api/v3/items/search', (route) =>
    route.fulfill({json: {items: [{id: '41', nameOnly: 'Lancia'}]}}),
  );
  await page.route('**/api/v3/item-parents/search', (route) => {
    const group = route.request().postDataJSON().options.parentId === '41';
    return route.fulfill({
      json: {
        items: group
          ? [{itemId: '42', item: {nameHtml: 'Delta family', childsCount: 1}}]
          : [{itemId: '683', item: {nameHtml: 'Lancia Delta', isCompilesItemOfDay: true}}],
      },
    });
  });
  await openPage(page, '/donate/vod');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('a[href*="date=2027-01-03"]').click();
  await page.getByRole('link', {name: 'Choose …'}).click();
  await page.getByRole('link', {name: 'Lancia', exact: true}).click();
  await page.getByRole('link', {name: 'Delta family'}).click();
  await page.getByRole('link', {name: 'Lancia Delta', exact: true}).click();
  const pay = page.getByRole('button', {name: 'Pay', exact: true});
  await expect(pay).toBeEnabled();
  await expect(page.locator('input[name=label]')).toHaveValue('vod/2027-01-03/683/0');
  price = 600;
  await pay.click();
  await expect(page.locator('input[name=sum]')).toHaveValue('600');
  free = false;
  await pay.click();
  await expect(pay).toHaveCount(0);
  await expect(page.getByRole('button', {name: 'Credit card'})).toBeDisabled();
  expect(paid).toBe(false);
});
