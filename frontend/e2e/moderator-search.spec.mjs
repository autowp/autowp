import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test('catalogue search combines a parent, empty vehicle type and a nested specification', async ({page, request}) => {
  const subject = {id: '42', nameHtml: 'Delta', nameText: 'Delta'};
  let last;
  await page.route('**/api/v3/items/search', (route) => {
    const params = route.request().postDataJSON();
    if (params.skipPaginator && params.limit === 10) return route.fulfill({json: {items: [subject]}});
    last = params;
    return route.fulfill({json: {items: []}});
  });
  await page.route('**/api/v3/items/specs', (route) =>
    route.fulfill({
      json: {items: [{id: '4', shortName: 'European', childs: [{id: '5', shortName: 'Italian', childs: []}]}]},
    }),
  );
  await page.route('**/api/v3/items/vehicle-types', (route) =>
    route.fulfill({json: {items: [{id: '1', name: 'Cars', childs: [{id: '2', name: 'Passenger', childs: []}]}]}}),
  );
  await signIn(page, request, '/moder/items?page=3', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByLabel('Vehicle type', {exact: true}).selectOption('empty');
  await expect.poll(() => last?.options.noVehicleType).toBe(true);
  await page.getByLabel('Have children with type').selectOption('2');
  await page.getByLabel('Spec', {exact: true}).selectOption('5');
  await page.getByLabel('Name (exclude)').fill('Rally');
  await expect.poll(() => last?.options.nameExclude).toBe('Rally%');
  await page.getByLabel('Parent', {exact: true}).fill('#42');
  await page.getByRole('option', {name: 'Delta'}).click();
  await expect.poll(() => last?.options.ancestor?.parentId).toBe('42');
  await expect(page.getByLabel('Parent', {exact: true})).toHaveValue('Delta');
  await page.getByRole('button', {name: 'Remove Parent'}).click();
  await page.getByLabel('Without parents').check();
  await page.getByLabel('Order', {exact: true}).selectOption({label: 'children count'});
  await expect.poll(() => last?.order).toBe('CHILDS_COUNT');
  expect(last.options.noParent).toBe(true);
  expect(last.options.ancestor?.parentId).toBeUndefined();
  expect(new URL(page.url()).searchParams.get('page')).not.toBe('3');
});

test('retrying a network ban and removing it affects only the selected subnet', async ({page, request}) => {
  const subnet = '192.0.2.0/24';
  let attempts = 0,
    blocked = false,
    removals = 0;
  await page.route('**/api/v3/traffic/networks', (route) =>
    route.fulfill({
      json: {
        items: [
          {
            network: subnet,
            count: 55,
            bans: blocked ? [{network: subnet, ban: {reason: 'Temporary restriction'}}] : [],
            ban: blocked ? {reason: 'Temporary restriction'} : null,
          },
        ],
      },
    }),
  );
  await page.route(/\/api\/v3\/traffic\/network-bans(?:\?|$)/u, (route) => {
    if (route.request().method() === 'POST') {
      expect(route.request().postDataJSON()).toEqual({network: subnet, periodHours: 24});
      if (++attempts === 1) return route.fulfill({status: 503, json: {message: 'Cannot save network ban'}});
      blocked = true;
    } else {
      expect(new URL(route.request().url()).searchParams.get('network')).toBe(subnet);
      if (++removals === 1) return route.fulfill({status: 409, json: {message: 'Network ban changed'}});
      blocked = false;
    }
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/traffic?view=networks', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const row = page.getByRole('row').filter({hasText: subnet});
  const ban = row.getByRole('button', {name: 'Ban for 24 hours'});
  await ban.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await ban.click();
  await expect(row).toContainText('Temporary restriction');
  const unban = row.getByRole('button', {name: 'unban'});
  await unban.click();
  await expect(page.getByRole('alert').filter({hasText: '409'})).toBeVisible();
  await expect(row).toContainText('Temporary restriction');
  await unban.click();
  await expect(ban).toBeEnabled();
});

test('user directory distinguishes relative visit times and links to the right account', async ({page, request}) => {
  const now = Date.now();
  const ago = (seconds) => new Date(now - seconds * 1000).toISOString();
  const samples = [
    [10, 'seconds'],
    [180, 'minutes'],
    [7200, 'hours'],
    [172800, 'days'],
    [1209600, 'weeks'],
    [7776000, 'months'],
    [63072000, 'years'],
  ];
  await page.route('**/api/v3/users?**', (route) => {
    const q = new URL(route.request().url()).searchParams;
    if (q.get('fields.login') !== 'true') return route.fallback();
    return route.fulfill({
      json: {
        items: samples.map(([seconds, unit], i) => ({
          id: String(80 + i),
          identity: unit,
          name: unit,
          login: 'user-' + unit,
          email: unit + '@example.test',
          route: ['/users', unit],
          lastOnline: ago(seconds),
          createTime: ago(63072000),
        })),
      },
    });
  });
  await signIn(page, request, '/moder/users', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  for (const [, unit] of samples) {
    const row = page.getByRole('row').filter({hasText: 'user-' + unit});
    await expect(row.getByRole('cell').nth(6)).toContainText(unit + ' ago');
    await expect(row.getByRole('link')).toHaveAttribute('href', '/users/' + unit);
  }
});

test('the moderator dashboard links to the grouped perspective dictionary', async ({page, request}) => {
  await page.route('**/api/v3/pictures/perspective-pages', (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: '4',
            name: 'Exterior',
            groups: [{id: '6', name: 'Front angles', perspectives: [{id: '9', name: 'Front study'}]}],
          },
        ],
      },
    }),
  );
  await signIn(page, request, '/moder', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'Perspectives', exact: true}).last().click();
  const dictionary = page.locator('app-moder-perspectives');
  await expect(dictionary.getByRole('heading', {name: 'Perspectives'})).toBeVisible();
  await expect(dictionary.locator('li').filter({hasText: 'Exterior'})).toContainText('Front angles');
  await expect(dictionary.getByText('[9] Front study')).toBeVisible();
});

test('a curator locates a passenger car by name and switches its catalogue card to the editor list', async ({
  page,
  request,
}) => {
  const model = {
    id: '42',
    nameHtml: 'Delta Integrale',
    nameText: 'Delta Integrale',
    itemTypeId: 'ITEM_TYPE_VEHICLE',
    route: ['/lancia', 'delta'],
    specsRoute: ['/lancia', 'delta', 'specifications'],
    childsCounts: [],
  };
  await page.route('**/api/v3/items/vehicle-types', (route) =>
    route.fulfill({
      json: {
        items: [{id: '1', name: 'Road vehicles', childs: [{id: '2', name: 'Passenger car', childs: []}]}],
      },
    }),
  );
  await page.route('**/api/v3/items/search', (route) => {
    const {options} = route.request().postDataJSON();
    const matches =
      options.typeId === model.itemTypeId &&
      options.itemVehicleType?.vehicleTypeId === '2' &&
      options.name === 'Delta%';
    return route.fulfill({json: {items: matches ? [model] : []}});
  });
  await signIn(page, request, '/moder/items', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByLabel('Item type', {exact: true}).selectOption({label: 'Vehicle'});
  await page.getByLabel('Vehicle type', {exact: true}).selectOption('2');
  await page.getByLabel('Name', {exact: true}).fill('Delta');
  const card = page.locator('app-catalogue-list-item');
  await expect(card).toContainText('Delta Integrale');
  await expect(card.getByRole('link', {name: 'specifications', exact: true})).toBeVisible();
  await page.getByRole('link', {name: 'List view'}).click();
  await expect(page.getByRole('link', {name: 'Delta Integrale', exact: true})).toHaveAttribute(
    'href',
    '/moder/items/item/42',
  );
  await page.getByRole('link', {name: 'Grid view'}).click();
  await expect(card).toContainText('Delta Integrale');
});
