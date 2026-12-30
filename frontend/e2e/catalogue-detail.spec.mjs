import {expect} from '@playwright/test';

import {gotoPage, openPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test.describe.configure({timeout: 75000});

test('a vehicle retains its alternative name and opens the specifications for this model', async ({page}) => {
  await openPage(page, '/lancia/delta');
  await expect(page.getByRole('heading', {name: 'Lancia Delta', level: 1, exact: true})).toBeVisible();
  await expect(page.getByText('Saab-Lancia 600', {exact: true})).toBeVisible();
  await page.getByRole('link', {name: 'specifications', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Specifications of Lancia Delta'})).toBeVisible();
  await expect(page.getByText('Wheelbase 2475 mm')).toBeVisible();
});

test('photo gallery distinguishes the active slide and links to the photograph', async ({page}) => {
  await openPage(page, '/gallery/tx7abc');
  await expect(page.locator('.carousel-item.active')).toContainText('Prototype 1');
  await expect(page.locator('.carousel-item.active').getByRole('link', {name: 'Details'})).toHaveAttribute(
    'href',
    '/picture/tx7abc',
  );
  await expect(page.getByRole('button', {name: '1 of 2'})).toHaveAttribute('aria-current', 'true');
  await expect(page.locator('.carousel-item.active').getByRole('button', {name: /^Like /})).toBeDisabled();
});

test('the specifications editor saves decimal acceleration and displays the result tab', async ({page, request}) => {
  let stored;
  const attr = {id: '72', parentId: '0', typeId: 'FLOAT', unitId: '0', name: 'Acceleration to 60'};
  await page.route('**/api/v3/attrs/attributes?**', (route) => route.fulfill({json: {items: [attr]}}));
  await page.route('**/api/v3/attrs/values?**', (route) => route.fulfill({json: {items: []}}));
  await page.route('**/api/v3/attrs/user-values*', (route) => {
    if (route.request().method() === 'PUT') {
      [stored] = route.request().postDataJSON().items;
      return route.fulfill({json: {}});
    }
    return route.fulfill({json: {items: stored ? [stored] : []}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/cars/specifications-editor?item_id=42&tab=spec');
  const input = page.getByLabel('Acceleration to 60');
  await input.fill('6.75');
  await page.getByRole('button', {name: 'Save', exact: true}).click();
  await expect.poll(() => stored?.value?.floatValue).toBe(6.75);
  await expect(input).toHaveValue('6.75');
  await page.getByRole('link', {name: 'Result', exact: true}).click();
  await expect(page.getByText('Wheelbase 2475 mm')).toBeVisible();
});

test('a closed forum topic remains readable and points back to its section', async ({page}) => {
  await openPage(page, '/forums');
  await page.getByRole('link', {name: 'Vehicle identification'}).click();
  await page.getByRole('link', {name: 'Identify this prototype'}).click();
  await expect(page.getByText('Topic is closed by site administration')).toBeVisible();
  await expect(page.getByRole('link', {name: 'Vehicle identification'})).toHaveAttribute('href', '/forums/14');
  await expect(page.locator('app-comments').getByRole('textbox')).toHaveCount(0);
});

test('poll results allow paging voters when a profile is unavailable', async ({page}) => {
  await openPage(page, '/voting/37');
  await page.getByRole('button', {name: 'Who voted?'}).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('#84', {exact: true})).toBeVisible();
  await dialog.getByRole('button', {name: 'Next'}).click();
  await expect(dialog.getByText('#85', {exact: true})).toBeVisible();
  await expect(dialog.getByRole('button', {name: 'Next'})).toHaveCount(0);
  await dialog.getByRole('button', {name: 'Previous'}).click();
  await expect(dialog.getByText('#84', {exact: true})).toBeVisible();
});

test('a public profile links to the award in the achievement directory', async ({page}) => {
  await openPage(page, '/users/test-photographer');
  await expect(page.getByRole('heading', {name: 'Test Photographer'})).toBeVisible();
  const award = page.locator('#achievements a[href$="#picture-inspector-bronze"]');
  await award.click();
  await expect(page.getByRole('heading', {name: 'Bronze Picture Inspector'})).toBeVisible();
  await expect(page).toHaveURL(/achievements#picture-inspector-bronze$/);
});

test('brand chronology filters vehicles by type and identifies an empty category', async ({page}) => {
  await openPage(page, '/lancia/cars/cars');
  await expect(page.getByRole('heading', {name: 'Lancia Delta', exact: true})).toBeVisible();
  await expect(page.locator('app-catalogue-list-item a[href="/lancia/delta/specifications"]')).toBeVisible();
  await page.getByRole('link', {name: /Trucks 0/}).click();
  await expect(page).toHaveURL(/\/lancia\/cars\/trucks/);
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  await expect(page.locator('app-catalogue-list-item')).toHaveCount(0);
});

test('recent brand photos without a catalogue path still open the individual picture', async ({page}) => {
  await openPage(page, '/lancia/recent');
  await expect(page.getByRole('heading', {name: 'Latest pictures of Lancia'})).toBeVisible();
  const link = page.locator('app-thumbnail a[href="/picture/tx7abc"]').first();
  await link.click();
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
});

for (const scope of ['/lancia/delta/pictures', '/lancia/delta/exact/pictures']) {
  test(scope + ' preserves the vehicle scope on thumbnail links', async ({page}) => {
    await openPage(page, scope);
    await expect(page.getByRole('heading', {name: /All pictures of Lancia Delta/})).toBeVisible();
    await expect(page.locator('app-thumbnail a').first()).toHaveAttribute('href', scope + '/tx7abc');
  });
}

test('the last page of a model group links to its direct photographs and child models', async ({page}) => {
  const group = {
    id: '42',
    nameHtml: 'Delta family',
    itemTypeId: 'ITEM_TYPE_VEHICLE',
    isGroup: true,
    childsCounts: ['ITEM_TYPE_DEFAULT', 'ITEM_TYPE_SPORT', 'ITEM_TYPE_TUNING'].map((type) => ({type, count: 1})),
  };
  await page.route('**/api/v3/catalogue/paths/resolve', (route) =>
    route.fulfill({
      json: {
        brand: {id: '41', catname: 'lancia', nameHtml: 'Lancia'},
        path: [{catname: 'delta', itemId: '42', item: group}],
      },
    }),
  );
  await page.route('**/api/v3/item-parents/search', (route) => {
    const {options, page: requestedPage} = route.request().postDataJSON();
    expect(options.parentId).toBe('42');
    return route.fulfill({
      json: {
        items: [
          {
            itemId: '43',
            catname: 'integrale',
            item: {id: '43', nameHtml: 'Delta Integrale', itemTypeId: 'ITEM_TYPE_VEHICLE', hasSpecs: true},
          },
        ],
        paginator: {current: requestedPage, pageCount: 2, totalItemCount: 8},
      },
    });
  });
  const requested = [];
  await page.route('**/api/v3/pictures/search', (route) => {
    const {options} = route.request().postDataJSON();
    requested.push(options);
    return route.fulfill({
      json: {
        items: [
          {
            id: '781',
            identity: 'group-shot',
            nameText: 'Delta family photo',
            thumbMedium: {src: '/favicons/favicon-32x32.png'},
          },
        ],
        paginator: {totalItemCount: 3},
      },
    });
  });
  await openPage(page, '/lancia/delta?page=2');
  await expect(page.getByRole('heading', {name: 'Other pictures of Delta family'})).toBeVisible();
  await expect(page.locator('a[href="/lancia/delta/exact/pictures/group-shot"]')).toBeVisible();
  await expect(page.getByRole('link', {name: /all pictures.*3/i})).toHaveAttribute(
    'href',
    '/lancia/delta/exact/pictures',
  );
  await expect(page.locator('app-catalogue-list-item a[href="/lancia/delta/integrale/specifications"]')).toBeVisible();
  expect(requested).toContainEqual(
    expect.objectContaining({status: 'PICTURE_STATUS_ACCEPTED', pictureItem: expect.objectContaining({itemId: '42'})}),
  );
});

test('category vehicle photographs retain their vehicle path in the gallery and adjacent-photo links', async ({
  page,
  request,
}) => {
  const base = '/category/hatchbacks/delta';
  let views = 0;
  await page.route('**/api/v3/pictures/701/views', (r) => {
    views++;
    return r.fulfill({status: 503, json: {message: 'View counter unavailable'}});
  });
  await page.route('**/subscription', (r) => r.fulfill({json: {}}));
  const picture = {
    id: '701',
    identity: 'front',
    nameText: 'Delta front',
    nameHtml: 'Delta front',
    status: 'PICTURE_STATUS_ACCEPTED',
    thumbMedium: {src: '/favicons/favicon-32x32.png'},
    previewLarge: {src: '/favicons/favicon-32x32.png'},
  };
  const category = {id: '51', catname: 'hatchbacks', nameHtml: 'Hatchbacks', itemTypeId: 'ITEM_TYPE_CATEGORY'};
  const model = {id: '42', catname: 'delta', nameHtml: 'Delta family', itemTypeId: 'ITEM_TYPE_VEHICLE', childsCount: 2};
  await page.route('**/api/v3/categories/paths/resolve', (route) =>
    route.fulfill({
      json: {
        path: [
          {catname: 'hatchbacks', itemId: '51', parentId: '0', item: category},
          {catname: 'delta', itemId: '42', parentId: '51', item: model},
        ],
      },
    }),
  );
  await page.route('**/api/v3/item-parents/search', (r) => r.fulfill({json: {items: []}}));
  await page.route('**/api/v3/pictures/search', (r) => r.fulfill({json: {items: [picture]}}));
  await page.route('**/api/v3/pictures/lookup', (r) =>
    r.fulfill({
      json: {
        ...picture,
        paginator: {
          pageCount: 105,
          current: 'front',
          next: 'rear',
          pagesInRange: [
            {page: 1, identity: 'front'},
            {page: 2, identity: 'rear'},
          ],
        },
      },
    }),
  );
  await page.route('**/api/v3/pictures/gallery', (r) =>
    r.fulfill({json: {items: [picture], count: 1, page: 1, status: 'PICTURE_STATUS_ACCEPTED'}}),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, base);
  await expect(page.locator('a[href="' + base + '/pictures/front"] img')).toBeVisible();
  await gotoPage(page, base + '/pictures');
  await page
    .locator('app-thumbnail a[href="' + base + '/pictures/front"]')
    .first()
    .click();
  await expect.poll(() => views).toBe(1);
  const pager = page.locator('app-picture-paginator');
  await expect(pager.locator('strong')).toHaveText('001');
  await expect(pager.getByRole('link', {name: '002'})).toHaveAttribute('href', base + '/pictures/rear');
  await page.getByRole('button', {name: 'Open gallery'}).click();
  await expect(page).toHaveURL(new URL(base + '/gallery/front', page.url()).href);
});
