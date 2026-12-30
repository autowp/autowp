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

test('a contributor corrects an existing specification sheet without changing the inapplicable values', async ({
  page,
  request,
}) => {
  const attrs = [
    ['1', 'BOOLEAN', 'Hybrid powertrain', {boolValue: true}],
    ['2', 'FLOAT', 'Acceleration', {floatValue: 6.5}],
    ['3', 'STRING', 'Service note', {stringValue: 'Obsolete note'}],
    ['4', 'LIST', 'Body designs', {listValue: ['20']}],
    ['5', 'INTEGER', 'Number of gears', {isEmpty: true}],
  ];
  const definitions = attrs.map(([id, typeId, name]) => ({
    id,
    typeId,
    name,
    parentId: '0',
    unitId: '0',
    isMultiple: id === '4',
  }));
  const rows = new Map(
    attrs.map(([attributeId, type, , value]) => [
      attributeId,
      {attributeId, itemId: '42', userId: '41', value: {valid: true, type, ...value}},
    ]),
  );
  let saved;
  await page.route('**/api/v3/attrs/attributes?**', (route) => route.fulfill({json: {items: definitions}}));
  await page.route('**/api/v3/attrs/list-options*', (route) =>
    route.fulfill({
      json: {
        items: [
          {attributeId: '4', id: '20', parentId: '0', name: 'Saloon'},
          {attributeId: '4', id: '21', parentId: '0', name: 'Estate'},
        ],
      },
    }),
  );
  await page.route('**/api/v3/attrs/values?**', (route) => route.fulfill({json: {items: []}}));
  await page.route('**/api/v3/attrs/user-values*', (route) => {
    if (route.request().method() === 'PUT') {
      saved = route.request().postDataJSON().items;
      for (const row of saved) rows.set(row.attributeId, {...row, userId: '41'});
    }
    return route.fulfill({json: {items: [...rows.values()]}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/cars/specifications-editor?item_id=42&tab=spec');
  const acceleration = page.getByLabel('Acceleration', {exact: true});
  await expect(acceleration).toHaveValue('6.5');
  await acceleration.fill('5.8');
  await page.getByLabel('Hybrid powertrain').selectOption('false');
  await page.getByLabel('Service note').fill('');
  await page.getByLabel('Body designs').selectOption(['21']);
  await page.getByRole('button', {name: 'Save', exact: true}).click();
  await expect.poll(() => saved?.map((row) => row.attributeId)).toEqual(['1', '2', '3', '4']);
  expect(saved.map((row) => row.value)).toEqual([
    expect.objectContaining({valid: true, boolValue: false}),
    expect.objectContaining({valid: true, floatValue: 5.8}),
    expect.objectContaining({valid: false, stringValue: ''}),
    expect.objectContaining({valid: true, listValue: ['21']}),
  ]);
  await reloadPage(page);
  await expect(acceleration).toHaveValue('5.8');
  await expect(page.getByLabel('Body designs')).toHaveValues(['21']);
  await expect(page.getByLabel('Number of gears')).toBeDisabled();
});
