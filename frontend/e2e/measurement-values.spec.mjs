import {expect} from '@playwright/test';

import {gotoPage, reloadPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test('typed measurements and hierarchical options survive a rejected save and reload', async ({page, request}) => {
  const definitions = [
    ['1', 'BOOLEAN', 'Hybrid powertrain'],
    ['2', 'INTEGER', 'Number of doors'],
    ['3', 'TEXT', 'Production note'],
    ['4', 'TREE', 'Body designs'],
    ['5', 'LIST', 'Drive layout'],
    ['6', 'STRING', 'Transmission note'],
  ].map(([id, typeId, name]) => ({id, typeId, name, parentId: '0', unitId: '0', isMultiple: id === '4'}));
  let rows = [];
  let attempts = 0;
  await page.route('**/api/v3/attrs/attributes?**', (route) => route.fulfill({json: {items: definitions}}));
  await page.route('**/api/v3/attrs/list-options*', (route) =>
    route.fulfill({
      json: {
        items: [
          {attributeId: '4', id: '20', parentId: '0', name: 'Touring'},
          {attributeId: '4', id: '21', parentId: '20', name: 'Estate'},
          {attributeId: '5', id: '30', parentId: '0', name: 'Rear drive'},
        ],
      },
    }),
  );
  await page.route('**/api/v3/attrs/values?**', (route) => route.fulfill({json: {items: []}}));
  await page.route('**/api/v3/attrs/user-values*', (route) => {
    if (route.request().method() === 'PUT') {
      attempts++;
      if (attempts === 1) return route.fulfill({status: 503, json: {message: 'Try saving again'}});
      rows = route.request().postDataJSON().items;
    }
    return route.fulfill({json: {items: rows}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/cars/specifications-editor?item_id=42&tab=spec');
  await page.getByLabel('Hybrid powertrain').selectOption('true');
  await page.getByLabel('Number of doors').fill('5');
  await page.getByLabel('Production note').fill('Built in Turin');
  await page.getByLabel('Body designs').selectOption(['20', '21']);
  await page.getByLabel('Drive layout').selectOption('30');
  await page
    .getByRole('row')
    .filter({hasText: 'Transmission note'})
    .getByRole('button', {name: 'not applicable'})
    .click();
  const save = page.getByRole('button', {name: 'Save', exact: true});
  await save.click();
  await expect(page.getByLabel('Number of doors')).toHaveValue('5');
  await save.click();
  await expect.poll(() => rows.length).toBe(6);
  expect(rows.map((row) => row.value)).toEqual([
    expect.objectContaining({boolValue: true}),
    expect.objectContaining({intValue: 5}),
    expect.objectContaining({stringValue: 'Built in Turin'}),
    expect.objectContaining({listValue: ['20', '21']}),
    expect.objectContaining({listValue: ['30']}),
    expect.objectContaining({valid: true, isEmpty: true}),
  ]);
  await reloadPage(page);
  await expect(page.getByLabel('Body designs')).toHaveValues(['20', '21']);
  await expect(page.getByLabel('Production note')).toHaveValue('Built in Turin');
  await expect(page.getByLabel('Hybrid powertrain')).toHaveValue('true');
});
