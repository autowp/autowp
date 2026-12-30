import {expect} from '@playwright/test';

import {gotoPage, reloadPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

const museum = {
  catname: '',
  fullName: '',
  body: '',
  isGroup: false,
  beginModelYearFraction: '',
  endModelYearFraction: '',
  id: '61',
  name: 'Motor museum',
  nameText: 'Motor museum',
  nameHtml: 'Motor museum',
  itemTypeId: 'ITEM_TYPE_MUSEUM',
  beginYear: 0,
  beginMonth: 0,
  endYear: 0,
  endMonth: 0,
  location: {latitude: 51, longitude: 1},
};

test('a catalogue editor can set a museum on the prime meridian and reopen its coordinates', async ({
  page,
  request,
}) => {
  let record = museum;
  await page.route(/\/api\/v3\/items\/61(?:\?|$)/u, (route) => {
    if (route.request().method() === 'PATCH') {
      const patch = route.request().postDataJSON();
      expect(patch.location).toEqual({latitude: 51, longitude: 0});
      record = {...record, ...patch};
      return route.fulfill({json: {}});
    }
    return route.fulfill({json: record});
  });
  await signIn(page, request, '/moder/items/item/61', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const lng = page.getByRole('textbox', {name: 'Longitude'});
  await expect(lng).toHaveValue('1');
  await page.locator('app-map-point .leaflet-container').click({position: {x: 80, y: 90}});
  await expect(lng).not.toHaveValue('1');
  await page.getByRole('textbox', {name: 'Latitude'}).fill('51');
  await lng.fill('');
  await expect(page.locator('app-map-point .leaflet-marker-icon')).toHaveCount(0);
  await lng.fill('0');
  await expect(page.locator('app-map-point .leaflet-marker-icon')).toHaveCount(1);
  await page.getByRole('button', {name: 'Submit', exact: true}).click();
  await expect.poll(() => record.location.longitude).toBe(0);
  await reloadPage(page);
  await expect(lng).toHaveValue('0');
});

test('saving one catalogue translation retains other languages and links to the first text revision', async ({
  page,
  request,
}) => {
  const en = {itemId: '61', language: 'en', name: 'Motor museum', text: '', fullText: '', textId: 0, fullTextId: 0};
  const it = {...en, language: 'it', name: 'Museo'};
  const fieldErrors = [];
  page.on('console', (message) => {
    if (message.type() === 'error' && message.text().includes('NG01904')) fieldErrors.push(message.text());
  });
  let rows = [en, it];
  await page.route('**/api/v3/items/61?**', (route) => route.fulfill({json: museum}));
  await page.route('**/api/v3/catalogue/languages', (route) => route.fulfill({json: {languages: ['en', 'it']}}));
  await page.route('**/api/v3/items/61/translations', (route) => {
    if (route.request().method() === 'PATCH') {
      const changes = route.request().postDataJSON();
      expect(changes).toHaveLength(1);
      expect(changes[0]).toMatchObject({
        previous: {language: 'en', text: ''},
        value: {language: 'en', text: 'Founded in Turin'},
      });
      rows = [{...en, text: 'Founded in Turin', textId: 77}, it];
    }
    return route.fulfill({json: {items: rows}});
  });
  await signIn(page, request, '/moder/items/item/61?tab=name', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('#short_description textarea').fill('Founded in Turin');
  await page.getByRole('button', {name: 'Submit', exact: true}).click();
  await expect(page.getByRole('link', {name: 'History'})).toHaveAttribute('href', '/info/text/77');
  await page.getByRole('tab', {name: /IT/}).click();
  await expect(page.getByRole('textbox', {name: 'Name', exact: true})).toHaveValue('Museo');
  expect(fieldErrors).toEqual([]);
});

test('editing a vehicle type preserves a nested selection and removes a deselected type', async ({page, request}) => {
  let ids = ['2'];
  const item = {
    ...museum,
    id: '42',
    location: null,
    itemTypeId: 'ITEM_TYPE_VEHICLE',
    name: 'Delta',
    nameText: 'Delta',
    nameHtml: 'Delta',
  };
  await page.route('**/api/v3/items/vehicle-types', (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: '1',
            name: 'Road vehicles',
            childs: [{id: '2', name: 'Passenger vehicles', childs: [{id: '3', name: 'Family saloon', childs: []}]}],
          },
        ],
      },
    }),
  );
  await page.route('**/api/v3/items/42/vehicle-types', (route) =>
    route.fulfill({json: {items: ids.map((vehicleTypeId) => ({vehicleTypeId}))}}),
  );
  await page.route(/\/items\/42(?:\?|$)/u, (route) => {
    if (route.request().method() === 'PATCH') {
      ids = route.request().postDataJSON().vehicleTypeIds;
      return route.fulfill({json: {}});
    }
    return route.fulfill({json: item});
  });
  await signIn(page, request, '/moder/items/item/42', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'Passenger vehicles', exact: true}).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', {name: 'Passenger vehicles'}).click();
  await dialog.getByRole('button', {name: 'Family saloon'}).click();
  await dialog.getByRole('button', {name: 'Close', exact: true}).last().click();
  await expect(page.getByRole('button', {name: 'Family saloon'})).toBeVisible();
  await page.getByRole('button', {name: 'Submit', exact: true}).click();
  await expect.poll(() => ids).toEqual(['3']);
});

test('a catalogue relation with a conflicting path can be corrected without losing the selected modification type', async ({
  page,
  request,
}) => {
  let parent = {
    itemId: '42',
    parentId: '41',
    catname: 'delta',
    type: 'ITEM_TYPE_DEFAULT',
    item: {id: '42', nameHtml: 'Delta'},
    parent: {id: '41', nameHtml: 'Lancia'},
    translations: [],
  };
  const attempts = [];
  await page.route('**/api/v3/catalogue/languages', (route) => route.fulfill({json: {languages: ['en']}}));
  await page.route('**/api/v3/items/42/parents/41?**', (route) => {
    if (route.request().method() === 'PATCH') {
      const patch = route.request().postDataJSON();
      attempts.push(patch);
      if (attempts.length === 1)
        return route.fulfill({
          status: 400,
          json: {
            code: 3,
            details: [
              {
                '@type': 'type.googleapis.com/google.rpc.BadRequest',
                fieldViolations: [{field: 'catname', description: 'Already assigned'}],
              },
            ],
          },
        });
      parent = {...parent, ...patch};
      return route.fulfill({json: {itemParent: parent}});
    }
    return route.fulfill({json: parent});
  });
  await signIn(page, request, '/moder/item-parent/42/41', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const path = page.getByLabel('Catname');
  await path.fill('integrale');
  await page.getByLabel('Type', {exact: true}).selectOption('ITEM_TYPE_SPORT');
  const save = page.getByRole('button', {name: 'Submit'});
  await save.click();
  await expect(page.getByText('Already assigned')).toBeVisible();
  await path.fill('hf-integrale');
  await save.click();
  await expect(save).toBeDisabled();
  await expect
    .poll(() => attempts)
    .toEqual([
      {type: 'ITEM_TYPE_SPORT', catname: 'integrale'},
      {type: 'ITEM_TYPE_SPORT', catname: 'hf-integrale'},
    ]);
});

test('correcting a duplicate brand address preserves the edited full name', async ({page, request}) => {
  let brand = {
    body: '',
    isGroup: false,
    beginModelYearFraction: '',
    endModelYearFraction: '',
    beginYear: 0,
    endYear: 0,
    beginMonth: 0,
    endMonth: 0,
    today: false,
    id: '41',
    itemTypeId: 'ITEM_TYPE_BRAND',
    name: 'Lancia',
    nameHtml: 'Lancia',
    nameText: 'Lancia',
    fullName: 'Lancia',
    catname: 'lancia',
  };
  const changes = [];
  await page.route(/\/api\/v3\/items\/41(?:\?|$)/u, (route) => {
    if (route.request().method() !== 'PATCH') return route.fulfill({json: brand});
    const patch = route.request().postDataJSON();
    changes.push(patch);
    if (patch.catname === 'fiat')
      return route.fulfill({
        status: 400,
        json: {
          code: 3,
          details: [
            {
              '@type': 'type.googleapis.com/google.rpc.BadRequest',
              fieldViolations: [{field: 'catname', description: 'Address belongs to another brand'}],
            },
          ],
        },
      });
    brand = {...brand, ...patch};
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/items/item/41', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const fullName = page.getByRole('textbox', {name: 'Full name'});
  const address = page.getByRole('textbox', {name: 'Catname'});
  await fullName.fill('Lancia Automobiles');
  await address.fill('fiat');
  const save = page.getByRole('button', {name: 'Submit', exact: true});
  await save.click();
  await expect(page.getByRole('paragraph').filter({hasText: 'Address belongs to another brand'})).toBeVisible();
  await expect(fullName).toHaveValue('Lancia Automobiles');
  await address.fill('lancia-automobiles');
  await save.click();
  await expect.poll(() => brand.catname).toBe('lancia-automobiles');
  expect(changes.map(({catname, fullName}) => [catname, fullName])).toEqual([
    ['fiat', 'Lancia Automobiles'],
    ['lancia-automobiles', 'Lancia Automobiles'],
  ]);
});

test('renaming different catalogue record types sends only their edited name', async ({page, request}) => {
  const records = ['CATEGORY', 'COPYRIGHT', 'PERSON', 'TWINS'].map((type, i) => ({
    ...museum,
    id: String(610 + i),
    location: undefined,
    itemTypeId: 'ITEM_TYPE_' + type,
    catname: 'record-' + i,
    name: 'Archive ' + i,
    nameHtml: 'Archive ' + i,
    today: false,
  }));
  const writes = [];
  await page.route('**/api/v3/items/613/vehicle-types*', (r) => r.fulfill({json: {items: []}}));
  await page.route(/\/items\/61[0-3](?:\?|$)/u, (r) => {
    const id = new URL(r.request().url()).pathname.split('/').pop();
    const item = records.find((record) => record.id === id);
    if (r.request().method() === 'PATCH') {
      const patch = r.request().postDataJSON();
      writes.push({id, patch});
      Object.assign(item, patch);
      return r.fulfill({json: {}});
    }
    return r.fulfill({json: item});
  });
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  for (const [index, item] of records.entries()) {
    await gotoPage(page, '/moder/items/item/' + item.id + '?tab=meta');
    const name = page.getByRole('textbox', {name: 'Name', exact: true});
    await name.fill('Reviewed ' + index);
    await page.getByRole('button', {name: 'Submit', exact: true}).click();
    await expect.poll(() => writes.length).toBe(index + 1);
    expect(writes[index]).toEqual({id: item.id, patch: {name: 'Reviewed ' + index}});
  }
});
