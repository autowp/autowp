import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test('a curator finds a nested parent by brand and removes the saved catalogue relationship', async ({
  page,
  request,
}) => {
  const subject = {id: '42', name: 'Delta', nameHtml: 'Delta', itemTypeId: 'ITEM_TYPE_VEHICLE', isGroup: false};
  const brand = {id: '41', nameHtml: 'Lancia', itemTypeId: 'ITEM_TYPE_BRAND'};
  const family = {id: '60', nameHtml: 'Family', childsCount: 1};
  const generation = {id: '61', nameHtml: 'Second generation', childsCount: 0};
  let linked = false;
  await page.route('**/api/v3/items/42?**', (route) => route.fulfill({json: subject}));
  await page.route('**/api/v3/items/search', (route) => route.fulfill({json: {items: [brand]}}));
  await page.route('**/api/v3/item-parents/search', (route) => {
    const {options} = route.request().postDataJSON();
    let items = [];
    if (options.parentId === '41') items = [{itemId: '60', item: family}];
    if (options.parentId === '60') items = [{itemId: '61', item: generation}];
    if (options.itemId === '42' && linked) items = [{itemId: '42', parentId: '61', parent: generation}];
    return route.fulfill({json: {items}});
  });
  await page.route('**/api/v3/items/42/parents', (route) => {
    expect(route.request().postDataJSON()).toEqual({parentId: '61'});
    linked = true;
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/items/42/parents/61', (route) => {
    expect(route.request().method()).toBe('DELETE');
    linked = false;
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/items/item/42/select-parent', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('app-moder-items-item-select-parent-catalogue').getByRole('link', {name: 'Lancia'}).click();
  const familyButton = page.getByRole('button', {name: 'Family'});
  await familyButton.click();
  await expect(familyButton).toHaveAttribute('aria-expanded', 'true');
  await page.getByRole('button', {name: 'Second generation'}).click();
  await expect(page).toHaveURL(/\/moder\/items\/item\/42\?tab=catalogue/);
  const row = page.getByRole('row').filter({has: page.getByRole('link', {name: 'Second generation'})});
  await row.getByRole('button', {name: 'Remove'}).click();
  await expect(row).toHaveCount(0);
  expect(linked).toBe(false);
});
