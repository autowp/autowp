import {expect} from '@playwright/test';

import {gotoPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test.describe.configure({timeout: 75000});

async function openModerator(page, request, path) {
  await signIn(page, request, path, 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
}

test('a picture moderator can inspect catalogue links, descendants and empty pictures without catalogue edit rights', async ({
  page,
  request,
}) => {
  const item = {id: '41', itemTypeId: 'ITEM_TYPE_BRAND', nameHtml: 'Lancia', body: 'Test designation'};
  await page.route('**/api/v3/items/41?**', (route) => route.fulfill({json: item}));
  await page.route('**/api/v3/catalogue/links?**', (route) =>
    route.fulfill({json: {items: [{id: '3', name: 'Archive', url: 'https://example.test/archive', type: 'club'}]}}),
  );
  await page.route('**/api/v3/items/41/tree?**', (route) =>
    route.fulfill({json: {...item, childs: [{id: '42', nameHtml: 'Delta', childs: []}]}}),
  );
  await page.route('**/api/v3/pictures/search', (route) => route.fulfill({json: {items: []}}));
  await openModerator(page, request, '/moder/items/item/41');
  await expect(page.getByText('Test designation')).toBeVisible();
  const tabs = page.locator('.nav-pills').filter({has: page.getByRole('link', {name: 'Meta', exact: true})});
  await tabs.getByRole('link', {name: 'Links', exact: true}).click();
  await expect(page.getByRole('row').filter({hasText: 'Archive'})).toContainText('https://example.test/archive');
  await expect(page.getByRole('textbox', {name: 'Address'})).toHaveCount(0);
  await tabs.getByRole('link', {name: 'Tree'}).click();
  await expect(page.getByRole('link', {name: 'Delta', exact: true})).toHaveAttribute('href', '/moder/items/item/42');
  await tabs.getByRole('link', {name: 'Pictures'}).click();
  await expect(page.getByRole('heading', {name: 'No pictures'})).toBeVisible();
});

test('a moderator creates and deletes a reusable photo vote reason', async ({page, request}) => {
  let creates = 0,
    deletes = 0;
  await page.route('**/api/v3/moderation/vote-templates', (route) => {
    if (route.request().method() === 'GET') return route.fulfill({json: {items: []}});
    expect(route.request().postDataJSON()).toEqual({message: 'Image has a watermark', vote: -1});
    if (++creates === 1) return route.fulfill({status: 503, json: {}});
    return route.fulfill({json: {id: '73', message: 'Image has a watermark', vote: -1}});
  });
  await page.route('**/api/v3/moderation/vote-templates/73', (route) => {
    expect(route.request().method()).toBe('DELETE');
    if (++deletes === 1) return route.fulfill({status: 502, json: {}});
    return route.fulfill({json: {}});
  });
  await openModerator(page, request, '/moder/picture-vote-templates');
  const submit = page.getByRole('button', {name: 'Submit'});
  await expect(submit).toBeDisabled();
  await page.getByLabel('Reason').fill('Image has a watermark');
  await submit.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(page.getByLabel('Reason')).toHaveValue('Image has a watermark');
  await submit.click();
  await expect(page.getByText('Image has a watermark', {exact: true})).toBeVisible();
  await page.getByRole('button', {name: 'Delete', exact: true}).click();
  await expect(page.getByRole('alert').filter({hasText: '502'})).toBeVisible();
  await expect(page.getByText('Image has a watermark', {exact: true})).toBeVisible();
  await page.getByRole('button', {name: 'Delete', exact: true}).click();
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
});

test('changing complaint and suppression filters resets pagination', async ({page, request}) => {
  await openModerator(page, request, '/moder/content-reports?page=3');
  await page.getByLabel('Status', {exact: true}).selectOption({label: 'Accepted'});
  await expect(page).toHaveURL(/status=CONTENT_REPORT_STATUS_ACCEPTED/);
  expect(new URL(page.url()).searchParams.has('page')).toBe(false);
  await page.getByLabel('Content type').selectOption({label: 'Comment'});
  await expect(page).toHaveURL(/entity_type=CONTENT_REPORT_ENTITY_TYPE_COMMENT/);
  await gotoPage(page, '/moder/gdpr-objections?page=3');
  await page.getByLabel('Only show entries hit again').check();
  await expect(page).toHaveURL(/hits_only=1/);
  expect(new URL(page.url()).searchParams.has('page')).toBe(false);
});

test('editing a traffic source can be cancelled before saving', async ({page, request}) => {
  const sources = '/api/v3/traffic/sources';
  const saves = [];
  await page.route('**' + sources, (route) => {
    if (route.request().method() !== 'GET') saves.push(route.request().method());
    return route.fulfill({json: {items: []}});
  });
  await openModerator(page, request, '/moder/traffic?view=sources');
  await page.getByRole('button', {name: 'Add source'}).click();
  await page.getByLabel('Identifier').fill('archive-crawler');
  await page.getByLabel('Name', {exact: true}).fill('Archive crawler');
  await page.getByRole('button', {name: 'Cancel', exact: true}).click();
  await expect(page.getByLabel('Identifier')).toHaveCount(0);
  await page.getByRole('button', {name: 'Add source'}).click();
  await expect(page.getByLabel('Identifier')).toBeEmpty();
  expect(saves).toEqual([]);
});

test('catalogue filtering keeps the unassigned vehicle type while switching list layout', async ({page, request}) => {
  const item = {
    id: '42',
    nameHtml: 'Unclassified bus',
    itemTypeId: 'ITEM_TYPE_VEHICLE',
    route: [],
    specsRoute: [],
    childsCounts: [],
  };
  await page.route('**/api/v3/items/search', (route) => {
    const {options} = route.request().postDataJSON();
    return route.fulfill({json: {items: options.noVehicleType ? [item] : []}});
  });
  await openModerator(page, request, '/moder/items');
  await page.locator('a[href*="vehicle_type_id=empty"]').first().click();
  await expect(page).toHaveURL(/vehicle_type_id=empty/);
  await page.getByRole('link', {name: 'List view'}).click();
  await expect(page.getByRole('link', {name: 'Unclassified bus'})).toHaveAttribute('href', '/moder/items/item/42');
  const params = new URL(page.url()).searchParams;
  expect(params.get('vehicle_type_id')).toBe('empty');
  expect(params.get('list')).toBe('1');
});

test('creating a person requires a nonblank name and opens the new catalogue entry', async ({page, request}) => {
  const name = 'Test illustrator';
  await page.route('**/api/v3/items', (route) => {
    expect(route.request().postDataJSON().item).toMatchObject({name, itemTypeId: 'ITEM_TYPE_PERSON'});
    return route.fulfill({json: {id: '73'}});
  });
  await page.route('**/api/v3/items/73?**', (route) =>
    route.fulfill({json: {id: '73', itemTypeId: 'ITEM_TYPE_PERSON', nameHtml: name, nameText: name}}),
  );
  await openModerator(page, request, '/moder/items/new?item_type_id=ITEM_TYPE_PERSON');
  const submit = page.getByRole('button', {name: 'Submit'});
  await page.getByLabel('Name', {exact: true}).fill('   ');
  await expect(submit).toBeDisabled();
  await page.getByLabel('Name', {exact: true}).fill(name);
  await submit.click();
  await expect(page.getByRole('heading', {name: new RegExp(name)})).toBeVisible();
  await expect(page).toHaveURL(/moder\/items\/item\/73$/);
});

test('the coordinate editor distinguishes zero longitude from a missing coordinate', async ({page, request}) => {
  const picture = {id: '77', nameHtml: 'Greenwich', point: {latitude: 51, longitude: 1}};
  let saved;
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/77', (route) => {
    if (route.request().method() === 'GET') return route.fulfill({json: picture});
    saved = route.request().postDataJSON();
    return route.fulfill({json: {}});
  });
  await openModerator(page, request, '/moder/pictures/77/place');
  const longitude = page.getByLabel('Longitude');
  const submit = page.getByRole('button', {name: 'Submit'});
  await longitude.fill('');
  await expect(submit).toBeDisabled();
  await longitude.fill('0');
  await submit.click();
  await expect.poll(() => saved).toEqual({point: {latitude: 51, longitude: 0}});
});

test('rejecting a duplicate suggestion removes the pair from the worklist', async ({page, request}) => {
  let rejected = false;
  const destination = {id: '75', identity: 'other', nameHtml: 'Different prototype'};
  const source = {
    id: '73',
    identity: 'original',
    nameHtml: 'Original design',
    dfDistances: {items: [{dstPictureId: '75', dstPicture: destination, distance: 19}]},
  };
  await page.route('**/api/v3/pictures/search', (route) => route.fulfill({json: {items: rejected ? [] : [source]}}));
  await page.route('**/api/v3/pictures/73/similar/75', (route) => {
    expect(route.request().method()).toBe('DELETE');
    rejected = true;
    return route.fulfill({json: {}});
  });
  await openModerator(page, request, '/moder/pictures/similar');
  await expect(page.getByRole('link', {name: 'Different prototype'})).toHaveAttribute('href', '/picture/other');
  await page.getByRole('button', {name: 'Not a duplicate'}).click();
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  expect(rejected).toBe(true);
});

test('searching for an author to attach to a photo resets its previous page', async ({page, request}) => {
  await page.route('**/api/v3/items/search', (route) => route.fulfill({json: {items: []}}));
  await openModerator(page, request, '/moder/pictures/73/move?show_authors=1&page=3');
  await page.getByPlaceholder('Type to search …').fill('Giugiaro');
  await expect(page).toHaveURL(/author_search=Giugiaro/);
  const params = new URL(page.url()).searchParams;
  expect(params.get('show_authors')).toBe('1');
  expect(params.has('page')).toBe(false);
});

test('a moderator creates, renames and removes a traffic source with its network rules', async ({page, request}) => {
  let source;
  let deletes = 0;
  await page.route('**/api/v3/traffic/sources', (route) => {
    if (route.request().method() === 'POST') {
      const body = route.request().postDataJSON();
      expect(body.networks).toEqual(['192.0.2.0/24', '198.51.100.0/24']);
      source = {...body, count: 0, addresses: 0, bans: []};
    }
    return route.fulfill({json: {items: source ? [source] : []}});
  });
  await page.route('**/api/v3/traffic/sources/archive', (route) => {
    if (route.request().method() === 'DELETE') {
      if (++deletes === 1) return route.fulfill({status: 503, json: {}});
      source = undefined;
    } else {
      expect(route.request().method()).toBe('PATCH');
      source = {...source, ...route.request().postDataJSON()};
    }
    return route.fulfill({json: {}});
  });
  await openModerator(page, request, '/moder/traffic?view=sources');
  await page.getByRole('button', {name: 'Add source'}).click();
  await page.getByLabel('Identifier').fill('archive');
  await page.getByLabel('Name', {exact: true}).fill('Archive reader');
  await page.getByLabel(/CIDR networks/).fill('192.0.2.0/24\n\n198.51.100.0/24');
  await page.getByRole('button', {name: 'Save', exact: true}).click();
  const row = page.getByRole('row').filter({hasText: 'Archive reader'});
  await row.getByRole('button', {name: 'Edit'}).click();
  await page.getByLabel('Name', {exact: true}).fill('Historical archive');
  await page.getByRole('button', {name: 'Save', exact: true}).click();
  const renamed = page.getByRole('row').filter({hasText: 'Historical archive'});
  await renamed.getByRole('button', {name: 'Delete', exact: true}).click();
  await renamed.getByRole('button', {name: 'Confirm deletion'}).click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(renamed).toBeVisible();
  await renamed.getByRole('button', {name: 'Confirm deletion'}).click();
  await expect(renamed).toHaveCount(0);
});

test('resolving a reported comment retains its direct link and shows the saved resolution', async ({page, request}) => {
  let report = {
    id: '51',
    entityId: '91',
    entityType: 'CONTENT_REPORT_ENTITY_TYPE_COMMENT',
    status: 'CONTENT_REPORT_STATUS_OPEN',
    reporterId: '0',
    resolvedBy: '0',
    message: 'Please review this reply',
  };
  await page.route('**/api/v3/content-reports?**', (route) => route.fulfill({json: {items: [report]}}));
  await page.route('**/api/v3/comments?**', (route) =>
    route.fulfill({json: {items: [{id: '91', preview: 'Prototype history', route: ['/forums/topic', '57']}]}}),
  );
  await page.route('**/content-reports/51/resolution', (route) => {
    const body = route.request().postDataJSON();
    expect(body).toEqual({accepted: true, resolution: 'Corrected'});
    report = {...report, status: 'CONTENT_REPORT_STATUS_ACCEPTED', resolution: body.resolution};
    return route.fulfill({json: {}});
  });
  await openModerator(page, request, '/moder/content-reports');
  const row = page.locator('li.list-group-item').filter({hasText: 'Please review this reply'});
  await expect(row.getByRole('link', {name: 'Prototype history'})).toHaveAttribute('href', '/forums/topic/57#msg91');
  await row.getByLabel('Resolution note').fill('Corrected');
  await row.getByRole('button', {name: 'Accept', exact: true}).click();
  await expect(row.getByText('Accepted', {exact: true})).toBeVisible();
  await expect(row).toContainText('Corrected');
  await expect(row.getByLabel('Resolution note')).toHaveCount(0);
});

test('the duplicate finder narrows matches to a selected brand and clears the previous page', async ({
  page,
  request,
}) => {
  const scopes = [];
  await page.route('**/api/v3/items/search', (route) =>
    route.fulfill({json: {items: [{id: '41', nameText: 'Lancia', nameHtml: 'Lancia'}]}}),
  );
  await page.route('**/api/v3/pictures/search', (route) => {
    scopes.push(route.request().postDataJSON().options.pictureItem?.itemParentCacheAncestor?.parentId);
    return route.fulfill({json: {items: []}});
  });
  await openModerator(page, request, '/moder/pictures/similar?brand_id=31&page=3');
  const brand = page.getByRole('combobox', {name: 'Brand'});
  await expect(brand).toHaveValue('#31');
  await brand.fill('Lan');
  await page.getByRole('option', {name: 'Lancia'}).click();
  await expect(page).toHaveURL(/brand_id=41/);
  expect(new URL(page.url()).searchParams.has('page')).toBe(false);
  await expect.poll(() => scopes.at(-1)).toBe('41');
  await page.locator('.similarity-filter').getByRole('button').click();
  await expect(page).toHaveURL(/\/moder\/pictures\/similar$/);
  await expect(brand).toBeEmpty();
  await expect.poll(() => scopes.at(-1)).toBeUndefined();
});

test('an engine moderator retries its vehicle list and opens the correct metadata editor', async ({page, request}) => {
  await page.route('**/api/v3/items/74?**', (r) =>
    r.fulfill({json: {id: '74', nameHtml: 'Fire 1.2', itemTypeId: 'ITEM_TYPE_ENGINE', engineVehiclesCount: 1}}),
  );
  let reads = 0;
  await page.route('**/api/v3/items/search', (r) => {
    if (r.request().postDataJSON().options?.engineId !== '74') return r.fallback();
    return ++reads === 1
      ? r.fulfill({status: 503, json: {}})
      : r.fulfill({json: {items: [{id: '42', nameHtml: 'Delta'}]}});
  });
  await openModerator(page, request, '/moder/items/item/74?tab=vehicles');
  const list = page.locator('app-moder-items-item-vehicles');
  await list.getByRole('button', {name: 'Refresh'}).click();
  await expect(list.getByRole('link', {name: 'Delta'})).toHaveAttribute('href', '/moder/items/item/42?tab=meta');
  expect(reads).toBe(2);
});

test('after dismissing a duplicate the reviewer sees the next nearest photo and keeps the remaining candidates', async ({
  page,
  request,
}) => {
  const photo = (id) => ({id, identity: 'prototype-' + id, nameHtml: 'Prototype ' + id, nameText: 'Prototype ' + id});
  const candidates = ['75', '76', '77', '78', '79', '80'];
  let dismissed = false;
  const fetched = [];
  await page.route('**/api/v3/pictures/search', (route) => {
    const {options, fields} = route.request().postDataJSON();
    if (options.ids?.length) {
      fetched.push(...options.ids);
      return route.fulfill({json: {items: options.ids.map(photo)}});
    }
    const ids = candidates.slice(dismissed ? 1 : 0, dismissed ? 6 : 5);
    return route.fulfill({
      json: {
        items: [
          {
            ...photo('83'),
            dfDistances: {
              items: ids.map((id, index) => ({
                dstPictureId: id,
                distance: index + 10,
                ...(fields.dfDistance.fields?.dstPicture && {dstPicture: photo(id)}),
              })),
            },
          },
        ],
      },
    });
  });
  await page.route('**/api/v3/pictures/83/similar/75', (route) => {
    expect(route.request().method()).toBe('DELETE');
    dismissed = true;
    return route.fulfill({json: {}});
  });
  await openModerator(page, request, '/moder/pictures/similar');
  const match = page.locator('.col-md-4').filter({has: page.getByRole('link', {name: 'Prototype 75', exact: true})});
  await match.getByRole('button', {name: 'Not a duplicate'}).click();
  await expect(page.getByRole('link', {name: 'Prototype 80', exact: true})).toHaveAttribute(
    'href',
    '/picture/prototype-80',
  );
  await expect(page.getByRole('link', {name: 'Prototype 75', exact: true})).toHaveCount(0);
  await expect(page.getByRole('link', {name: 'Prototype 76', exact: true})).toBeVisible();
  expect(fetched).toEqual(['80']);
});

test('a moderator can keep positive and negative variants of a reason and delete only the intended template', async ({
  page,
  request,
}) => {
  const message = 'Archive review';
  const existing = [
    {id: '9', message, vote: -1},
    {id: '4', message: 'Watermark', vote: -1},
  ];
  await page.route('**/api/v3/moderation/vote-templates', (r) => {
    if (r.request().method() === 'GET') return r.fulfill({json: {items: existing}});
    expect(r.request().postDataJSON()).toEqual({message, vote: 1});
    return r.fulfill({json: {id: '12', message, vote: 1}});
  });
  let removed;
  await page.route('**/api/v3/moderation/vote-templates/*', (r) => {
    expect(r.request().method()).toBe('DELETE');
    removed = new URL(r.request().url()).pathname.split('/').pop();
    return r.fulfill({json: {}});
  });
  await openModerator(page, request, '/moder/picture-vote-templates');
  const panel = page.locator('app-moder-picture-vote-templates');
  const names = panel.locator('p > span.mx-2');
  await expect(names).toHaveText([message, 'Watermark']);
  await panel.getByLabel('Reason').fill(message);
  await panel.getByLabel('Vote', {exact: true}).selectOption('1');
  await panel.getByRole('button', {name: 'Submit'}).click();
  await expect(names).toHaveText([message, message, 'Watermark']);
  const positive = panel.locator('p').filter({has: page.locator('.bi-hand-thumbs-up-fill')});
  await expect(positive).toContainText(message);
  await positive.getByRole('button', {name: 'Delete'}).click();
  await expect(names).toHaveText([message, 'Watermark']);
  expect(removed).toBe('12');
});
