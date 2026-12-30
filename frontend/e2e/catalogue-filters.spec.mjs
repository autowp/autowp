import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test('a vehicle ranking retains the transport subtype and period and explains its speed units', async ({page}) => {
  await openPage(page, '/mosts/fastest');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const header = page.locator('.mosts-header');
  await header.getByRole('link', {name: 'Vehicle', exact: true}).click();
  await header.getByRole('link', {name: '2-floor buses'}).click();
  await expect(page).toHaveURL(/fastest\/double-deckers/);
  await header.locator('.dropdown-toggle').last().click();
  await header.getByRole('link', {name: '2020–2025'}).click();
  await expect(page).toHaveURL(/fastest\/double-deckers\/2020-25/);
  await page.locator('.unit').filter({hasText: 'km/h'}).hover();
  await expect(page.getByRole('tooltip')).toContainText('kilometers per hour');
});

test('a curator can retry a subscription change and attach a parent chosen by name', async ({page, request}) => {
  const item = {id: '42', name: 'Delta', nameHtml: 'Delta', itemTypeId: 'ITEM_TYPE_VEHICLE'};
  const parent = {id: '76', nameHtml: 'Historic models', nameText: 'Historic models', itemTypeId: 'ITEM_TYPE_CATEGORY'};
  let linked = false,
    subscriptions = 0;
  await page.route('**/api/v3/items/42?**', (r) => r.fulfill({json: item}));
  await page.route('**/api/v3/items/42/subscription', (r) => {
    if (++subscriptions === 1) return r.fulfill({status: 503, json: {}});
    item.subscription = r.request().postDataJSON().subscribed;
    return r.fulfill({json: {}});
  });
  await page.route('**/api/v3/items/search', (r) =>
    r.fulfill({json: {items: r.request().postDataJSON().options?.autocomplete ? [parent] : []}}),
  );
  await page.route('**/api/v3/items/42/parents', (r) => {
    linked = r.request().postDataJSON().parentId === parent.id;
    return r.fulfill({json: {}});
  });
  await page.route('**/api/v3/item-parents/search', (r) =>
    r.fulfill({
      json: {
        items:
          linked && r.request().postDataJSON().options?.itemId === '42' ? [{parentId: '76', itemId: '42', parent}] : [],
      },
    }),
  );
  await signIn(page, request, '/moder/items/item/42?tab=catalogue', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const subscription = page.getByRole('button', {name: 'Not subscribed', exact: true});
  await subscription.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await subscription.click();
  await expect(page.getByRole('button', {name: 'Subscribed', exact: true})).toBeVisible();
  await page.getByRole('combobox', {name: /Add parent/}).fill('Historic');
  await page.getByRole('option', {name: 'Historic models'}).click();
  await expect(page.getByRole('row').filter({hasText: 'Historic models'})).toBeVisible();
});

test('photo moderation combines ownership, an excluded model and Creative Commons licensing', async ({
  page,
  request,
}) => {
  const requests = [];
  await page.route('**/api/v3/pictures/search', (r) => {
    requests.push(r.request().postDataJSON().options);
    return r.fulfill({json: {items: []}});
  });
  await page.route('**/api/v3/users?**', (r) => r.fulfill({json: {items: [{id: '83', name: 'Studio Delta'}]}}));
  await signIn(
    page,
    request,
    '/moder/pictures?exclude_item_id=42&license=all-rights-reserved&copyrights=0',
    'ui-moder',
  );
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await expect(page.getByLabel('Exclude item')).toHaveValue('#42');
  const license = page.getByRole('button', {name: /License:/});
  await license.click();
  await page.getByRole('link', {name: 'CC', exact: true}).click();
  await page.getByLabel('Uploaded by').fill('Studio');
  await page.getByRole('option', {name: 'Studio Delta'}).click();
  await expect(page).toHaveURL(/owner_id=83/);
  expect(new URL(page.url()).searchParams.get('license')).toBe('cc');
  await page.getByRole('button', {name: /Remove.*Exclude item/i}).click();
  await page.getByRole('button', {name: 'Clear user filter'}).click();
  await expect.poll(() => new URL(page.url()).searchParams.has('owner_id')).toBe(false);
  expect(new URL(page.url()).searchParams.has('exclude_item_id')).toBe(false);
  expect(requests.some((r) => r.ownerId === '83')).toBe(true);
});

test('home counters load the recent additions for their own category and factory on demand', async ({page}) => {
  const requested = [];
  await page.route('**/api/v3/items/*/new-items?**', (r) => {
    const id = new URL(r.request().url()).pathname.split('/').at(-2);
    requested.push(id);
    return r.fulfill({json: {items: [{id: '42', nameHtml: id === '51' ? 'New hatchback' : 'Factory prototype'}]}});
  });
  await openPage(page, '/');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  for (const [selector, name, count, expected] of [
    ['app-index-categories-category', 'European hatchbacks', '+2', 'New hatchback'],
    ['app-index-factories-factory', 'Equatorial works', '+3', 'Factory prototype'],
  ]) {
    const row = page.locator(selector).filter({hasText: name});
    const counter = row.getByRole('button');
    await expect(counter).toContainText(count);
    await counter.focus();
    await expect(page.locator('ngb-popover-window')).toContainText(expected);
    await counter.press('Tab');
    await expect(page.locator('ngb-popover-window')).toHaveCount(0);
  }
  expect(requested).toEqual(['51', '681']);
});

test('category breadcrumbs retry a failed lookup and reuse the list when reopened', async ({page}) => {
  const root = {id: '51', catname: 'hatchbacks', nameHtml: 'European hatchbacks', itemTypeId: 'ITEM_TYPE_CATEGORY'};
  const child = {id: '72', catname: 'sport', nameHtml: 'Sport models', itemTypeId: 'ITEM_TYPE_CATEGORY'};
  await page.route('**/api/v3/categories/paths/resolve', (r) =>
    r.fulfill({
      json: {
        path: [
          {catname: 'hatchbacks', itemId: '51', parentId: '0', item: root},
          {catname: 'sport', itemId: '72', parentId: '51', item: child},
        ],
      },
    }),
  );
  let attempts = 0;
  await page.route('**/api/v3/items/search', (r) => {
    const options = r.request().postDataJSON().options;
    if (options.noParent && options.typeId === 'ITEM_TYPE_CATEGORY') {
      if (++attempts === 1) return r.fulfill({status: 503, json: {}});
      return r.fulfill({
        json: {items: [root, {...child, id: '53', catname: 'roadsters', nameHtml: 'European roadsters'}]},
      });
    }
    return r.fallback();
  });
  await openPage(page, '/category');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  attempts = 0;
  await page.getByRole('link', {name: 'European hatchbacks', exact: true}).click();
  const menu = page.getByRole('button', {name: 'Show subcategories'});
  await menu.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await menu.click();
  await menu.click();
  const link = page.getByRole('link', {name: 'European roadsters'});
  await expect(link).toHaveAttribute('href', '/category/roadsters');
  await menu.click();
  await menu.click();
  await expect(link).toBeVisible();
  expect(attempts).toBe(2);
});

test('moderator photo filters preserve the selected vehicle subtype and exclude pictures with copyrights', async ({
  page,
  request,
}) => {
  const searches = [];
  await page.route('**/api/v3/items/vehicle-types', (r) =>
    r.fulfill({json: {items: [{id: '12', name: 'Bus', childs: [{id: '13', name: 'Minibus', childs: []}]}]}}),
  );
  await page.route('**/api/v3/pictures/search', (r) => {
    searches.push(r.request().postDataJSON().options);
    return r.fulfill({json: {items: []}});
  });
  await signIn(page, request, '/moder/pictures?status=removing', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: /Vehicle type:/}).click();
  await page.getByRole('link', {name: /Minibus/i}).click();
  await page.getByRole('button', {name: /Has copyrights:/}).click();
  await page.locator('a.dropdown-item[href*="copyrights=false"]').click();
  await expect(page).toHaveURL(/copyrights=false/);
  await expect
    .poll(() => searches.at(-1))
    .toMatchObject({statuses: ['PICTURE_STATUS_REMOVING'], hasNoCopyrights: true});
  expect(new URL(page.url()).searchParams.get('vehicle_type_id')).toBe('13');
});

test('a contributor compares two rankings within a single brand and historical period across all vehicle types', async ({
  page,
  request,
}) => {
  const queries = [];
  await page.route('**/api/v3/vehicle-rankings/items?**', (r) => {
    const params = new URL(r.request().url()).searchParams;
    queries.push(Object.fromEntries(params));
    return r.fulfill({
      json: {
        items: [
          {
            item: {id: '42', nameHtml: 'Historic Delta', route: ['/lancia', 'delta']},
            valueHtml: params.get('ratingCatname') === 'slowest' ? '128' : '215',
            unitId: '8',
          },
        ],
      },
    });
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/lancia/mosts');
  const header = page.locator('.mosts-header');
  await header.locator('.dropdown-toggle').last().click();
  await header.getByRole('link', {name: '2020–2025'}).click();
  await expect(page).toHaveURL(/\/lancia\/mosts\/fastest\?yearsCatname=2020-25$/);
  await header.locator('.dropdown-toggle').first().click();
  await header.getByRole('link', {name: 'slowest', exact: true}).click();
  await expect(page).toHaveURL(/\/lancia\/mosts\/slowest\?yearsCatname=2020-25$/);
  await expect(page.getByRole('link', {name: 'Historic Delta'})).toHaveAttribute('href', '/lancia/delta');
  await expect(header).toContainText('2020–2025');
  await expect
    .poll(() => queries.at(-1))
    .toMatchObject({ratingCatname: 'slowest', brandId: '41', yearsCatname: '2020-25'});
});

for (const [period, caption] of [
  ['2020-20', '2020'],
  ['2020-23', '2020–2023'],
]) {
  test(
    'a contributor reopens a bookmarked brand ranking for ' + caption + ' after the period leaves the menu',
    async ({page, request}) => {
      await signIn(page, request, '/account/email');
      await page.getByRole('button', {name: 'Reject non-essential'}).click();
      await openPage(page, '/lancia/mosts/fastest/double-deckers/' + period);
      const header = page.locator('.mosts-header');
      await expect(header.locator('.dropdown-toggle').last()).toHaveText(caption);
      await header.locator('.dropdown-toggle').first().click();
      await header.getByRole('link', {name: 'slowest', exact: true}).click();
      await expect(page).toHaveURL(new URL('/lancia/mosts/slowest/double-deckers/' + period, page.url()).href);
      await expect(header.locator('.dropdown-toggle').last()).toHaveText(caption);
      await expect(page.getByRole('link', {name: 'Saab 600'})).toBeVisible();
    },
  );
}
