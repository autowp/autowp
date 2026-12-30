import {expect} from '@playwright/test';

import {gotoPage, test} from './browser.mjs';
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
});
