import {expect} from '@playwright/test';

import {gotoPage, test} from './browser.mjs';
import {inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

test('an uploader searches for a brand, expands a vehicle family and selects a specific modification', async ({
  page,
  request,
}) => {
  const brand = {id: '41', nameOnly: 'Lancia', itemTypeId: 'ITEM_TYPE_BRAND'};
  const child = (itemId, nameHtml, childsCount = 0) => ({itemId, item: {id: itemId, nameHtml, childsCount}});
  await page.route('**/api/v3/items/search', (route) => {
    const {options, page: number} = route.request().postDataJSON();
    if (options.name) expect(number).toBe(1);
    return route.fulfill({json: {items: options.name === '%Lancia%' ? [brand] : []}});
  });
  await page.route('**/api/v3/items/41?**', (route) => route.fulfill({json: brand}));
  await page.route('**/api/v3/item-parents/search', (route) => {
    const {options} = route.request().postDataJSON();
    let items = [];
    if (options.parentId === '42') items = [child('43', 'Integrale')];
    else if (options.item?.isConcept) items = [child('44', 'Prototype')];
    else if (options.item?.typeId === 'ITEM_TYPE_VEHICLE') items = [child('42', 'Delta', 1)];
    return route.fulfill({json: {items}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload/select?page=3');
  await page.getByLabel('Brand', {exact: true}).fill('Lancia');
  await page.getByRole('link', {name: 'Lancia', exact: true}).click();
  await expect(page.getByRole('link', {name: 'logotype'})).toHaveAttribute(
    'href',
    '/upload?item_id=41&perspective_id=22',
  );
  const concepts = page.getByRole('button', {name: 'Concepts & prototypes'});
  await expect(concepts).toHaveAttribute('aria-expanded', 'false');
  await concepts.click();
  await expect(page.getByRole('link', {name: 'Prototype', exact: true})).toHaveAttribute('href', '/upload?item_id=44');
  await page.getByRole('button', {name: 'Delta', exact: true}).click();
  await expect(page.getByRole('link', {name: 'Integrale'})).toHaveAttribute('href', '/upload?item_id=43');
  await expect(page.getByRole('link', {name: 'other modification'})).toHaveAttribute('href', '/upload?item_id=42');
  await page.route('**/api/v3/items/43?**', (route) =>
    route.fulfill({json: {id: '43', nameHtml: 'Delta Integrale', itemTypeId: 'ITEM_TYPE_VEHICLE'}}),
  );
  await page.route('**/api/picture', async (route) => {
    const upload = route.request();
    const form = await new Response(upload.postDataBuffer(), {headers: upload.headers()}).formData();
    expect(form.get('item_id')).toBe('43');
    return route.fulfill({status: 201, json: {id: '731'}});
  });
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: inboxPicture('731')}));
  await page.getByRole('link', {name: 'Integrale'}).click();
  await expect(page.getByText('Delta Integrale', {exact: true})).toBeVisible();
  await page.getByLabel('Image file').setInputFiles('src/favicons/apple-touch-startup-image-640x920.png');
  await page.getByRole('button', {name: 'send', exact: true}).click();
  await expect(page.locator('app-inbox-pictures-grid')).toContainText('Test photo 731');
});

for (const [label, perspective] of [
  ['logotype', 22],
  ['mixed (few vehicles on one picture)', 25],
  ['unsorted (not existent vehicle or engine)', null],
]) {
  test('an uploader submits a brand photograph as ' + label, async ({page, request}) => {
    const brand = {id: '41', nameHtml: 'Lancia', nameOnly: 'Lancia', itemTypeId: 'ITEM_TYPE_BRAND'};
    await page.route('**/api/v3/items/41?**', (r) => r.fulfill({json: brand}));
    await page.route('**/api/v3/pictures/lookup', (r) => r.fulfill({json: inboxPicture('731')}));
    let fields;
    await page.route('**/api/picture', (r) => {
      fields = r.request().postData();
      return r.fulfill({status: 201, json: {id: '731'}});
    });
    await signIn(page, request, '/account/email');
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    await gotoPage(page, '/upload/select?brand_id=41');
    await page.getByRole('link', {name: label, exact: true}).click();
    await page
      .getByLabel('Image file')
      .setInputFiles({name: 'brand.jpg', mimeType: 'image/jpeg', buffer: Buffer.from('scan')});
    await page.getByRole('button', {name: 'send', exact: true}).click();
    await expect(page.locator('app-inbox-pictures-grid')).toContainText('Test photo 731');
    expect(fields).toContain('name="item_id"\r\n\r\n41\r\n');
    if (perspective) expect(fields).toContain('name="perspective_id"\r\n\r\n' + perspective + '\r\n');
    else expect(fields).not.toContain('name="perspective_id"');
  });
}
