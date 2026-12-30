import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

for (const [tab, type, name] of [
  ['brands', 'ITEM_TYPE_BRAND', 'Lancia'],
  ['categories', 'ITEM_TYPE_CATEGORY', 'Italian hatchbacks'],
  ['twins', 'ITEM_TYPE_TWINS', 'Delta and 600'],
  ['factories', 'ITEM_TYPE_FACTORY', 'Chivasso'],
]) {
  test('a curator chooses an existing parent from ' + tab, async ({page, request}) => {
    const car = {id: '42', nameHtml: 'Delta', itemTypeId: 'ITEM_TYPE_VEHICLE'};
    const parent = {id: '90', nameHtml: name, itemTypeId: type};
    await page.route('**/api/v3/items/42?**', (route) => route.fulfill({json: car}));
    await page.route('**/api/v3/items/search', (route) => {
      const {options} = route.request().postDataJSON();
      const items =
        options.typeId === type ? [parent] : [{id: '41', nameHtml: 'Lancia', itemTypeId: 'ITEM_TYPE_BRAND'}];
      return route.fulfill({json: {items}});
    });
    let linked = false;
    await page.route('**/api/v3/items/42/parents', (route) => {
      expect(route.request().postDataJSON()).toEqual({parentId: '90'});
      linked = true;
      return route.fulfill({json: {}});
    });
    await page.route('**/api/v3/item-parents/search', (route) =>
      route.fulfill({json: {items: linked ? [{itemId: '42', parentId: '90', parent}] : []}}),
    );
    await signIn(page, request, '/moder/items/item/42/select-parent?tab=' + tab, 'ui-curator');
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    const picker = page.locator('app-moder-items-item-select-parent-' + tab);
    if (tab === 'twins') await picker.getByRole('link', {name: 'Lancia'}).click();
    if (tab === 'brands') {
      await picker.getByRole('textbox', {name: 'Brand'}).fill('Lan');
      await expect(page).toHaveURL(/Lan/);
    }
    await picker.getByRole('button', {name, exact: true}).click();
    await expect(page).toHaveURL(/item\/42\?tab=catalogue/);
    await expect(page.getByRole('row').filter({hasText: name})).toBeVisible();
  });
}

test('invalid logo uploads show the file error and allow a corrected PNG', async ({page, request}) => {
  let logo;
  await page.route('**/api/v3/items/41?**', (route) =>
    route.fulfill({json: {id: '41', nameHtml: 'Lancia', itemTypeId: 'ITEM_TYPE_BRAND', logo}}),
  );
  await page.route('**/api/item/41/logo', (route) => {
    if (route.request().postDataBuffer().includes(Buffer.from('invalid.png')))
      return route.fulfill({status: 400, json: {invalid_params: {file: ['Invalid PNG file']}}});
    logo = {src: '/favicons/favicon-32x32.png'};
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/items/item/41?tab=logo', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const editor = page.locator('app-moder-items-item-logo');
  const input = editor.getByLabel('Logotype');
  await input.setInputFiles({name: 'invalid.png', mimeType: 'image/png', buffer: Buffer.from('bad')});
  await expect(editor).toContainText('Invalid PNG file');
  await input.setInputFiles({name: 'updated.png', mimeType: 'image/png', buffer: Buffer.from('logo')});
  await expect(editor.locator('img')).toHaveAttribute('src', '/favicons/favicon-32x32.png');
});
