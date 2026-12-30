import {expect} from '@playwright/test';

import {test} from './browser.mjs';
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
  await lng.fill('');
  await expect(page.locator('app-map-point .leaflet-marker-icon')).toHaveCount(0);
  await lng.fill('0');
  await expect(page.locator('app-map-point .leaflet-marker-icon')).toHaveCount(1);
  await page.getByRole('button', {name: 'Submit', exact: true}).click();
  await expect.poll(() => record.location.longitude).toBe(0);
  await page.reload();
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
