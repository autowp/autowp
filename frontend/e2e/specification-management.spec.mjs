import {expect} from '@playwright/test';

import {gotoPage, reloadPage, snapshotPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test.use({actionTimeout: 10000});

const attribute = {id: '72', parentId: '0', typeId: 'FLOAT', unitId: '0', name: 'Prototype wheelbase', precision: 2};
const sourceValue = {
  itemId: '42',
  attributeId: '72',
  userId: '0',
  valueText: '2475',
  updateTime: '2025-03-01T12:00:00Z',
};

test('a moderator can inspect a measurement zone and verify its attribute type and precision', async ({
  page,
  request,
}) => {
  await page.route('**/api/v3/attrs/zones', (route) =>
    route.fulfill({json: {items: [{id: '4', name: 'Prototype measurements'}]}}),
  );
  await page.route('**/api/v3/attrs/zones/4/attributes', (route) =>
    route.fulfill({json: {items: [{attributeId: '72'}]}}),
  );
  await page.route('**/api/v3/attrs/attribute-types', (route) =>
    route.fulfill({json: {items: [{id: 'FLOAT', name: 'Decimal measurement'}]}}),
  );
  await page.route('**/api/v3/attrs/attributes*', (route) => route.fulfill({json: {items: [attribute]}}));
  await page.route('**/api/v3/attrs/list-options?**', (route) => route.fulfill({json: {items: []}}));
  await signIn(page, request, '/moder/attrs', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'Prototype measurements'}).click();
  await expect(page.getByRole('heading', {name: 'Prototype measurements'})).toBeVisible();
  await expect(page.getByText('Prototype wheelbase', {exact: true})).toBeVisible();
  await snapshotPage(page);
  await page.goBack();
  await page.getByRole('link', {name: 'Prototype wheelbase'}).click();
  await expect(page.getByRole('heading', {name: 'Prototype wheelbase'})).toBeVisible();
  await expect(page.getByText('Type', {exact: true}).locator('..')).toContainText('Decimal measurement');
  await expect(page.getByText('Precision (for float attribute)').locator('..')).toContainText('2');
});

test('moving specification values validates the destination and clears the old vehicle’s table', async ({
  page,
  request,
}) => {
  let rows = [sourceValue];
  await page.route('**/api/v3/attrs/attributes', (route) => route.fulfill({json: {items: [attribute]}}));
  await page.route('**/api/v3/attrs/user-values?**', (route) => route.fulfill({json: {items: rows}}));
  await page.route('**/api/v3/attrs/user-value-transfers', (route) => {
    expect(route.request().postDataJSON()).toEqual({srcItemId: '42', destItemId: '43'});
    rows = [];
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await gotoPage(page, '/cars/specs-admin?item_id=42');
  const row = page.getByRole('row').filter({hasText: '2475'});
  await expect(row).toContainText('Prototype wheelbase');
  const id = page.getByRole('textbox', {name: 'Item ID'});
  const move = page.getByRole('button', {name: 'Move'});
  await id.fill('43abc');
  await expect(move).toBeDisabled();
  await id.fill('43');
  await move.click();
  await expect(row).toHaveCount(0);
  expect(rows).toEqual([]);
});

test('engine selection expands a family and assigns the chosen child to the vehicle', async ({page, request}) => {
  let engine;
  await page.route('**/api/v3/item-parents/search', (route) => {
    const family = route.request().postDataJSON().options.parentId === '41';
    return route.fulfill({
      json: {
        items: [
          family
            ? {itemId: '73', item: {nameHtml: 'Fire family', childsCount: 1}}
            : {itemId: '74', item: {nameHtml: 'Fire 1.2', childsCount: 0}},
        ],
      },
    });
  });
  await page.route('**/api/v3/items/42*', async (route) => {
    if (route.request().method() === 'PATCH') {
      engine = route.request().postDataJSON();
      return route.fulfill({json: {}});
    }
    return route.fallback();
  });
  await signIn(page, request, '/account/email');
  await page.route('**/api/v3/items/search', (route) => {
    const {options} = route.request().postDataJSON();
    if (options.descendant?.itemsByItemId?.typeId !== 'ITEM_TYPE_ENGINE') return route.fallback();
    return route.fulfill({json: {items: options.name === '%Fiat%' ? [{id: '41', nameOnly: 'Fiat'}] : []}});
  });
  await gotoPage(page, '/cars/select-engine?item_id=42');
  await page.getByLabel('Brand').fill('Fiat');
  await page.getByRole('link', {name: 'Fiat', exact: true}).click();
  await page.getByRole('button', {name: 'Fire family'}).click();
  await page.getByRole('link', {name: 'Fire 1.2'}).click();
  await expect(page.getByRole('heading', {name: 'Engine from catalogue'})).toBeVisible();
  expect(engine).toEqual({engineInherit: false, engineItemId: '74'});
  expect(new URL(page.url()).searchParams.get('item_id')).toBe('42');
});

test('changing the inbox brand resolves its date and shows that day’s filtered photographs', async ({
  page,
  request,
}) => {
  await page.route('**/api/v3/pictures/inbox*', (route) => {
    const brand = new URL(route.request().url()).searchParams.get('brandId');
    return route.fulfill({
      json: {
        currentDate: {year: 2026, month: 12, day: brand ? 24 : 26},
        currentCount: 1,
        brands: [{id: '41', name: 'Lancia'}],
      },
    });
  });
  await page.route('**/api/v3/pictures/search', (route) => {
    const options = route.request().postDataJSON().options;
    const matches = options.pictureItem?.itemParentCacheAncestor?.parentId === '41' && options.createDate?.day === 24;
    return route.fulfill({
      json: {
        items: matches
          ? [
              {
                id: '73',
                nameText: 'Incoming Delta',
                nameHtml: 'Incoming Delta',
                identity: 'tx7abc',
                thumbMedium: {src: '/favicons/favicon-32x32.png', width: 32, height: 32},
              },
            ]
          : [],
      },
    });
  });
  await signIn(page, request, '/account/email');
  await gotoPage(page, '/inbox/all');
  await expect(page).toHaveURL(/inbox\/all\/2026-12-26$/);
  await page.getByLabel('Brand', {exact: true}).selectOption('41');
  await expect(page).toHaveURL(/inbox\/41\/2026-12-24$/);
  await expect(
    page.getByRole('link').filter({has: page.getByRole('img', {name: 'Incoming Delta', exact: true})}),
  ).toHaveAttribute('href', '/picture/tx7abc');
});

test('deleting a single measurement retries without deleting another contributor’s value', async ({page, request}) => {
  let attempts = 0,
    rows = [sourceValue, {...sourceValue, userId: '84', valueText: '2480'}];
  await page.route('**/api/v3/attrs/attributes', (route) => route.fulfill({json: {items: [attribute]}}));
  await page.route('**/api/v3/attrs/user-values?**', (route) => {
    if (route.request().method() === 'DELETE') {
      const params = new URL(route.request().url()).searchParams;
      expect(Object.fromEntries(params)).toMatchObject({itemId: '42', attributeId: '72', userId: '84'});
      if (++attempts === 1) return route.fulfill({status: 503, json: {}});
      rows = [sourceValue];
      return route.fulfill({json: {}});
    }
    return route.fulfill({json: {items: rows}});
  });
  await page.route('**/api/v3/users?**', (route) =>
    route.fulfill({json: {items: [{id: '84', name: 'Archivist', identity: 'archivist'}]}}),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/cars/specs-admin?item_id=42');
  const row = page.getByRole('row').filter({hasText: '2480'});
  const remove = row.getByRole('button', {name: 'Delete'});
  await remove.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await remove.click();
  await expect(row).toHaveCount(0);
  await expect(page.getByRole('row').filter({hasText: '2475'})).toContainText('Prototype wheelbase');
});

test('specification conflicts separate the signed-in author’s value and preserve units across filters', async ({
  page,
  request,
}) => {
  const filters = [];
  await page.route('**/api/v3/attrs/conflicts?**', (r) => {
    filters.push(new URL(r.request().url()).searchParams.get('filter'));
    return r.fulfill({
      json: {
        items: [
          {
            attributeId: '2',
            itemId: '42',
            itemNameHtml: 'Delta',
            values: [
              {userId: '41', value: '2475'},
              {userId: '84', value: '2480'},
            ],
          },
        ],
      },
    });
  });
  await page.route('**/api/v3/attrs/attributes', (r) =>
    r.fulfill({json: {items: [{id: '2', name: 'Wheelbase', unitId: '1'}]}}),
  );
  await page.route('**/api/v3/users?**', (r) =>
    r.fulfill({json: {items: [{id: '84', name: 'Archivist', identity: 'archivist'}]}}),
  );
  await signIn(page, request, '/account/specs-conflicts');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const row = page.getByRole('row').filter({hasText: 'Wheelbase'});
  await expect(row.getByRole('cell').nth(2)).toContainText(/2475\s*mm/);
  await expect(row.getByRole('cell').nth(3)).toContainText(/2480\s*mm/);
  for (const name of ['Do not agree with me', 'Errors', 'All']) {
    await page.getByRole('link', {name, exact: true}).click();
    await expect(page.getByRole('link', {name, exact: true})).toHaveClass(/active/);
  }
  expect(new Set(filters).size).toBeGreaterThanOrEqual(3);
});

test('a reader filters specification history by contributor, reopens it and clears the filter for the same vehicle', async ({
  page,
  request,
}) => {
  const author = {id: '84', name: 'Test Photographer', identity: 'test-photographer'};
  await page.route('**/api/v3/users?**', (r) => r.fulfill({json: {items: [author]}}));
  await page.route('**/api/v3/users/84?**', (r) => r.fulfill({json: author}));
  await page.route('**/api/v3/attrs/attributes', (route) => route.fulfill({json: {items: [attribute]}}));
  await page.route('**/api/v3/attrs/user-values?**', (route) => {
    const params = new URL(route.request().url()).searchParams;
    return route.fulfill({json: {items: params.has('userId') ? [] : [sourceValue]}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/cars/attrs-change-log?item_id=42');
  const field = page.getByRole('combobox', {name: 'User'});
  await field.fill('Photographer');
  await page.getByRole('option', {name: 'Test Photographer'}).click();
  await expect(page).toHaveURL(/user_id=84/);
  await expect(field).toHaveValue('Test Photographer');
  const params = new URL(page.url()).searchParams;
  expect(params.get('item_id')).toBe('42');
  await reloadPage(page);
  await expect(field).toHaveValue('Test Photographer');
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  await page.getByRole('button', {name: 'Clear user filter'}).click();
  await expect(page).not.toHaveURL(/user_id=/);
  const row = page.getByRole('row').filter({hasText: '2475'});
  await expect(row).toContainText('Prototype wheelbase');
  await expect(row.getByRole('link', {name: 'to editor'})).toHaveAttribute(
    'href',
    '/cars/specifications-editor?item_id=42&tab=spec',
  );
  expect(new URL(page.url()).searchParams.get('item_id')).toBe('42');
});

test('a contributor opens the inbox at the latest date and browses both adjacent days', async ({page, request}) => {
  const date = (day) => ({year: 2026, month: 12, day});
  await page.route('**/api/v3/pictures/inbox*', (r) => {
    const params = new URL(r.request().url()).searchParams;
    const day = Number(params.get('date.day')) || 26;
    return r.fulfill({
      json: {
        brands: [],
        currentDate: date(day),
        currentCount: 1,
        ...(day === 26 ? {prevDate: date(24), prevCount: 1} : {nextDate: date(26), nextCount: 1}),
      },
    });
  });
  await page.route('**/api/v3/pictures/search', (r) => {
    const {options} = r.request().postDataJSON();
    if (options.status !== 'PICTURE_STATUS_INBOX' || !options.createDate) return r.fallback();
    const day = options.createDate.day;
    return r.fulfill({
      json: {
        items: [
          {
            id: String(day),
            identity: 'scan' + day,
            nameText: 'Scan ' + day,
            nameHtml: 'Scan ' + day,
            thumbMedium: {src: '/favicons/favicon-32x32.png', width: 32, height: 32},
          },
        ],
      },
    });
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/inbox');
  await expect(page).toHaveURL(new URL('/inbox/all/2026-12-26', page.url()).href);
  await expect(page.getByRole('img', {name: 'Scan 26'})).toBeVisible();
  for (const day of [24, 26]) {
    await page.locator('a[href="/inbox/all/2026-12-' + day + '"]').click();
    await expect(page).toHaveURL(new URL('/inbox/all/2026-12-' + day, page.url()).href);
    await expect(page.getByRole('img', {name: 'Scan ' + day})).toBeVisible();
  }
});

test('a specifications moderator follows a child measurement and checks its available gearbox options', async ({
  page,
  request,
}) => {
  const definitions = [
    {id: '72', parentId: '0', typeId: 'UNKNOWN', name: 'Transmission data', unitId: '0'},
    {id: '73', parentId: '72', typeId: 'LIST', name: 'Gearbox type', unitId: '0'},
    {id: '74', parentId: '72', typeId: 'FLOAT', name: 'Gearbox length', unitId: '1'},
  ];
  await page.route('**/api/v3/attrs/attributes*', (r) => r.fulfill({json: {items: definitions}}));
  await page.route('**/api/v3/attrs/attribute-types', (r) =>
    r.fulfill({
      json: {
        items: [
          {id: 'LIST', name: 'Selection'},
          {id: 'FLOAT', name: 'Decimal'},
        ],
      },
    }),
  );
  await page.route('**/api/v3/attrs/list-options?**', (r) =>
    r.fulfill({
      json: {
        items:
          new URL(r.request().url()).searchParams.get('attributeId') === '73'
            ? [
                {id: '1', name: 'Manual'},
                {id: '2', name: 'Automatic'},
              ]
            : [],
      },
    }),
  );
  await signIn(page, request, '/moder/attrs/attribute/72', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await expect(page.getByRole('heading', {name: 'Transmission data'})).toBeVisible();
  await expect(page.getByRole('row').filter({hasText: 'Gearbox length'})).toContainText('Decimal');
  const row = page.getByRole('row').filter({hasText: 'Gearbox type'});
  await expect(row).toContainText('Selection');
  await row.getByRole('link', {name: 'Gearbox type'}).click();
  await expect(page.getByRole('heading', {name: 'Gearbox type'})).toBeVisible();
  await expect(page.getByText('Manual', {exact: true})).toBeVisible();
  await expect(page.getByText('Automatic', {exact: true})).toBeVisible();
});

test('a curator finds a contributor by account number and follows their measured wheelbase to the vehicle editor', async ({
  page,
  request,
}) => {
  const author = {
    id: '84',
    identity: 'test-photographer',
    name: 'Test Photographer',
    route: ['/users', 'test-photographer'],
  };
  await page.route('**/api/v3/users?**', (r) => {
    if (!new URL(r.request().url()).searchParams.getAll('id').includes('84')) return r.fallback();
    return r.fulfill({json: {items: [author]}});
  });
  await page.route('**/api/v3/attrs/attributes', (r) => r.fulfill({json: {items: [{...attribute, unitId: '1'}]}}));
  await page.route('**/api/v3/attrs/user-values?**', (r) =>
    r.fulfill({
      json: {
        items:
          new URL(r.request().url()).searchParams.get('userId') === '84'
            ? [{...sourceValue, userId: '84', value: {valid: true, type: 'FLOAT', floatValue: 2475}}]
            : [],
      },
    }),
  );
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/cars/attrs-change-log?item_id=42');
  const authorFilter = page.getByRole('combobox', {name: 'User'});
  await authorFilter.fill('#84');
  await page.getByRole('option', {name: 'Test Photographer'}).click();
  const row = page.getByRole('row').filter({hasText: 'Prototype wheelbase'});
  await expect(row.getByRole('cell').nth(4)).toHaveText(/2475\s*mm/);
  await expect(row.getByRole('link', {name: 'Lancia Delta'})).toHaveAttribute('href', '/moder/items/item/42');
  await row.getByRole('link', {name: 'to editor'}).click();
  await expect(page).toHaveURL(/\/cars\/specifications-editor\?item_id=42&tab=spec$/);
});
