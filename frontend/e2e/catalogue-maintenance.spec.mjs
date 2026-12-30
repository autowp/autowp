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
  today: null,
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

test('vehicle production limits block invalid edits and preserve an exact count of zero', async ({page, request}) => {
  let vehicle = {
    ...museum,
    id: '42',
    itemTypeId: 'ITEM_TYPE_VEHICLE',
    location: null,
    produced: 18,
    producedExactly: false,
    beginModelYear: 1985,
    endModelYear: 1987,
    specInherit: true,
    isConceptInherit: true,
  };
  const patches = [];
  await page.route(/\/items\/42(?:\?|$)/u, (route) => {
    if (route.request().method() === 'PATCH') {
      const patch = route.request().postDataJSON();
      patches.push(patch);
      vehicle = {...vehicle, ...patch};
      return route.fulfill({json: {}});
    }
    return route.fulfill({json: vehicle});
  });
  await page.route('**/api/v3/items/42/vehicle-types', (route) => route.fulfill({json: {items: []}}));
  await signIn(page, request, '/moder/items/item/42', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const form = page.locator('app-item-meta-form');
  const save = form.getByRole('button', {name: 'Submit'});
  const year = form.getByLabel('Model years', {exact: true});
  const produced = form.getByLabel('Produced', {exact: true});
  await expect(year).toHaveValue('1985');
  await year.fill('1699');
  await expect(save).toBeDisabled();
  await year.fill('1986');
  await produced.fill('100000001');
  await expect(save).toBeDisabled();
  await produced.fill('0');
  await form.getByLabel('Production count accuracy').selectOption('true');
  await save.click();
  await expect.poll(() => patches.length).toBe(1);
  expect(patches[0]).toMatchObject({beginModelYear: 1986, produced: 0, producedExactly: true});
  expect(patches[0]).not.toHaveProperty('isConcept');
  expect(patches[0]).not.toHaveProperty('specId');
  await reloadPage(page);
  await expect(produced).toHaveValue('0');
  await expect(year).toHaveValue('1986');
  await expect(form.getByLabel('Last model year', {exact: true})).toHaveValue('1987');
});

test('clearing both museum coordinates removes the point; partial and out-of-range points cannot be saved', async ({
  page,
  request,
}) => {
  let item = museum;
  const patches = [];
  await page.route(/\/items\/61(?:\?|$)/u, (route) => {
    if (route.request().method() === 'PATCH') {
      const patch = route.request().postDataJSON();
      patches.push(patch);
      item = {...item, ...patch};
      return route.fulfill({json: {}});
    }
    return route.fulfill({json: item});
  });
  await signIn(page, request, '/moder/items/item/61', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const lat = page.getByLabel('Latitude');
  const lng = page.getByLabel('Longitude');
  const save = page.getByRole('button', {name: 'Submit', exact: true});
  await expect(lat).toHaveValue('51');
  for (const [field, invalid] of [
    [lat, '90.01'],
    [lat, 'bad'],
    [lng, '-180.01'],
  ]) {
    const previous = await field.inputValue();
    await field.fill(invalid);
    await expect(save).toBeDisabled();
    await expect(page.locator('app-map-point .leaflet-marker-icon')).toHaveCount(0);
    await field.fill(previous);
    await expect(save).toBeEnabled();
  }
  await lat.fill('');
  await expect(save).toBeDisabled();
  await lng.fill('');
  await save.click();
  await expect.poll(() => patches).toEqual([{location: null}]);
  await reloadPage(page);
  await expect(lat).toHaveValue('');
  await expect(lng).toHaveValue('');
  await expect(page.locator('app-map-point .leaflet-marker-icon')).toHaveCount(0);
});

test('a moderator can retry an older text revision without showing stale text under its URL', async ({
  page,
  request,
}) => {
  const first = {revision: '1', userId: '0', text: 'Originally assembled in Turin'};
  const second = {revision: '2', userId: '0', text: 'Built in Grugliasco'};
  let attempts = 0;
  await page.route('**/api/v3/texts/77?**', (route) => {
    if (new URL(route.request().url()).searchParams.get('revision') === '1') {
      if (++attempts === 1) return route.fulfill({status: 503, json: {message: 'History unavailable'}});
      return route.fulfill({json: {current: first, next: second}});
    }
    return route.fulfill({json: {current: second, prev: first}});
  });
  await signIn(page, request, '/account/email', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/info/text/77');
  await expect(page.getByRole('heading', {name: 'Revision 2'})).toBeVisible();
  await page.getByRole('link', {name: 'Previous revision'}).click();
  await expect(page.getByRole('alert')).toContainText('History unavailable');
  await expect(page.getByRole('heading', {name: 'Revision 2'})).toHaveCount(0);
  await page.locator('app-info-text').getByRole('alert').getByRole('button', {name: 'Refresh'}).click();
  await expect(page.locator('.revision-text')).toHaveText(first.text);
  await page.getByRole('link', {name: 'Next revision'}).click();
  await expect(page.getByRole('heading', {name: 'Revision 2'})).toBeVisible();
});

test('public text history displays only the current revision', async ({page}) => {
  await page.route('**/api/v3/texts/77?**', (route) =>
    route.fulfill({json: {current: {revision: '2', userId: '0', text: 'Public catalogue description'}}}),
  );
  await gotoPage(page, '/info/text/77');
  await expect(page.locator('.revision-text')).toHaveText('Public catalogue description');
  await expect(page.getByRole('link', {name: 'Previous revision'})).toHaveCount(0);
});

for (const [type, name, yearsVisible] of [
  ['ITEM_TYPE_COPYRIGHT', 'Museum archive', false],
  ['ITEM_TYPE_PERSON', 'Elena Rossi', true],
  ['ITEM_TYPE_TWINS', 'Prototype family', true],
]) {
  test('renaming ' + type + ' preserves unrelated vehicle metadata', async ({page, request}) => {
    let item = {...museum, location: null, itemTypeId: type, name};
    const patches = [];
    await page.route(/\/items\/61(?:\?|$)/u, (route) => {
      if (route.request().method() === 'PATCH') {
        const patch = route.request().postDataJSON();
        patches.push(patch);
        item = {...item, ...patch};
        return route.fulfill({json: {}});
      }
      return route.fulfill({json: item});
    });
    await page.route('**/api/v3/items/61/vehicle-types', (route) => route.fulfill({json: {items: []}}));
    await signIn(page, request, '/moder/items/item/61', 'ui-curator');
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    const form = page.locator('app-item-meta-form');
    await expect(form.getByLabel('Begin', {exact: true})).toHaveCount(yearsVisible ? 1 : 0);
    await expect(form.getByLabel('Produced', {exact: true})).toHaveCount(0);
    const field = form.getByLabel('Name', {exact: true});
    await field.fill(name + ' (revised)');
    await form.getByRole('button', {name: 'Submit'}).click();
    await expect.poll(() => patches).toEqual([{name: name + ' (revised)'}]);
    await reloadPage(page);
    await expect(field).toHaveValue(name + ' (revised)');
  });
}

test('a curator adds the first Italian description while preserving English and leaving German untranslated', async ({
  page,
  request,
}) => {
  const english = {itemId: '61', language: 'en', name: 'Motor museum'};
  let rows = [english];
  const description = 'Collezione di vetture storiche.';
  await page.route('**/api/v3/items/61?**', (route) => route.fulfill({json: museum}));
  await page.route('**/api/v3/catalogue/languages', (route) => route.fulfill({json: {languages: ['en', 'it', 'de']}}));
  await page.route('**/api/v3/items/61/translations', (route) => {
    if (route.request().method() === 'PATCH') {
      const changes = route.request().postDataJSON();
      expect(changes).toHaveLength(1);
      expect(changes[0]).toMatchObject({
        previous: {language: 'it', fullText: ''},
        value: {language: 'it', name: 'Museo', fullText: description},
      });
      rows = [english, {...changes[0].value, fullTextId: 78}];
    }
    return route.fulfill({json: {items: rows}});
  });
  await signIn(page, request, '/moder/items/item/61?tab=name', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('tab', {name: 'IT', exact: true}).click();
  const name = page.getByRole('textbox', {name: 'Name', exact: true});
  await name.fill('Museo');
  await page.locator('#full_description textarea').fill(description);
  await page.getByRole('button', {name: 'Submit', exact: true}).click();
  await expect(page.getByRole('link', {name: 'History'})).toHaveAttribute('href', '/info/text/78');
  await page.getByRole('tab', {name: 'DE', exact: true}).click();
  await expect(name).toHaveValue('');
  await expect(page.locator('#full_description textarea')).toHaveValue('');
  await page.getByRole('tab', {name: /EN/}).click();
  await expect(name).toHaveValue('Motor museum');
});

test('a curator records both production dates and reopens the vehicle with the saved months', async ({
  page,
  request,
}) => {
  let car = {
    ...museum,
    id: '42',
    name: 'Delta',
    nameHtml: 'Delta',
    nameText: 'Delta',
    beginModelYear: 0,
    endModelYear: 0,
    produced: null,
    producedExactly: false,
    isConcept: false,
    isConceptInherit: false,
    specId: 0,
    specInherit: false,
    itemTypeId: 'ITEM_TYPE_VEHICLE',
    location: null,
  };
  await page.route('**/api/v3/items/42/vehicle-types', (r) => r.fulfill({json: {items: []}}));
  let patch;
  await page.route(/\/items\/42(?:\?|$)/u, (r) => {
    if (r.request().method() === 'PATCH') {
      patch = r.request().postDataJSON();
      car = {...car, ...patch};
      return r.fulfill({json: {}});
    }
    return r.fulfill({json: car});
  });
  await signIn(page, request, '/moder/items/item/42', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const form = page.locator('app-item-meta-form');
  const begin = form.getByLabel('Begin', {exact: true}),
    end = form.getByLabel('End', {exact: true});
  await begin.fill('1979');
  await form.getByLabel('Start month').selectOption('9');
  await end.fill('1994');
  await form.getByLabel('End month').selectOption('1');
  await form.getByRole('button', {name: 'Submit'}).click();
  await expect.poll(() => patch).toEqual({beginYear: 1979, beginMonth: 9, endYear: 1994, endMonth: 1});
  await reloadPage(page);
  await expect(begin).toHaveValue('1979');
  await expect(end).toHaveValue('1994');
  await expect(form.getByLabel('Start month')).toHaveValue('9');
  await expect(form.getByLabel('End month')).toHaveValue('1');
});
