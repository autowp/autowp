import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

for (const pictures of [false, true]) {
  const operation = pictures ? 'organize-pictures' : 'organize';
  test(
    'catalogue grouping submits only selected ' +
      (pictures ? 'pictures' : 'vehicles') +
      ' after correcting a rejected name',
    async ({page, request}) => {
      const car = {id: '42', name: 'Delta', nameHtml: 'Delta', itemTypeId: 'ITEM_TYPE_VEHICLE', engineItemId: '0'};
      await page.route('**/api/v3/items/42?**', (r) => r.fulfill({json: car}));
      await page.route('**/api/v3/items/42/vehicle-types*', (r) => r.fulfill({json: {items: []}}));
      await page.route('**/api/v3/item-parents/search', (r) =>
        r.fulfill({json: {items: ['71', '72'].map((id) => ({itemId: id, item: {id, nameHtml: 'Prototype ' + id}}))}}),
      );
      await page.route('**/api/v3/picture-items/search', (r) =>
        r.fulfill({
          json: {
            items: ['71', '72'].map((id) => ({
              pictureId: id,
              picture: {id, nameText: 'Prototype ' + id, thumbMedium: {src: '/favicons/favicon-32x32.png'}},
            })),
          },
        }),
      );
      const bodies = [];
      await page.route('**/api/v3/items', (r) => {
        bodies.push(r.request().postDataJSON());
        return bodies.length === 1
          ? r.fulfill({
              status: 400,
              json: {
                code: 3,
                details: [
                  {
                    '@type': 'type.googleapis.com/google.rpc.BadRequest',
                    fieldViolations: [{field: 'name', description: 'Reserved group name'}],
                  },
                ],
              },
            })
          : r.fulfill({json: {id: '73'}});
      });
      await signIn(
        page,
        request,
        '/moder/items/item/42/' + operation + '?item_type_id=ITEM_TYPE_VEHICLE',
        'ui-curator',
      );
      await page.getByRole('button', {name: 'Reject non-essential'}).click();
      const name = page.getByRole('textbox', {name: 'Name', exact: true});
      await name.fill('Prototype');
      const chosen = page.getByRole(pictures ? 'button' : 'checkbox', {name: /Prototype 71/});
      if (pictures) await chosen.click();
      else await chosen.check();
      const save = page.getByRole('button', {name: 'Submit', exact: true});
      await save.click();
      await expect(page.getByRole('alert')).toContainText('Reserved group name');
      await name.fill('Rally prototypes');
      await save.click();
      await expect.poll(() => bodies.length).toBe(2);
      expect(bodies[1]).toMatchObject({
        mode: pictures ? 'MODE_GROUP_PICTURES' : 'MODE_GROUP_CHILDREN',
        [pictures ? 'pictureIds' : 'childIds']: ['71'],
      });
    },
  );
}

for (const [id, type, name, childType] of [
  ['41', 'ITEM_TYPE_BRAND', 'Lancia', 'ITEM_TYPE_VEHICLE'],
  ['42', 'ITEM_TYPE_ENGINE', 'FIRE family', 'ITEM_TYPE_ENGINE'],
]) {
  test('a curator starts a group of the appropriate type from ' + name, async ({page, request}) => {
    const parent = {id, itemTypeId: type, name, nameHtml: name, isGroup: true, childsCount: 2};
    await page.route('**/api/v3/items/' + id + '?**', (route) => route.fulfill({json: parent}));
    await page.route('**/api/v3/item-parents/search', (route) => {
      const {options} = route.request().postDataJSON();
      return route.fulfill({
        json: {
          items:
            options.parentId === id
              ? [{itemId: '71', parentId: id, item: {id: '71', nameHtml: 'Series one', itemTypeId: childType}}]
              : [],
        },
      });
    });
    await signIn(page, request, '/moder/items/item/' + id + '?tab=catalogue', 'ui-curator');
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    await page.getByRole('link', {name: 'Turbo group creator'}).click();
    await expect(page).toHaveURL(
      new URL('/moder/items/item/' + id + '/organize?item_type_id=' + childType, page.url()).href,
    );
    await page.getByRole('checkbox', {name: /Series one/}).check();
    await expect(page.getByRole('checkbox', {name: /Series one/})).toBeChecked();
  });
}
