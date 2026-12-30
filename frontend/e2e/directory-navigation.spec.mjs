import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';
import {inboxPicture} from './photo-fixtures.mjs';

const portrait = {
  ...inboxPicture('701'),
  identity: 'portrait',
  nameText: 'Studio portrait',
  nameHtml: 'Studio portrait',
};
const person = {
  id: '85',
  nameHtml: 'Studio photographer',
  nameText: 'Studio photographer',
  itemTypeId: 'ITEM_TYPE_PERSON',
};

test('a person’s portfolio distinguishes their photographs from portraits of them', async ({page}) => {
  await page.route('**/api/v3/pictures/search', (route) => {
    const {pictureItem} = route.request().postDataJSON().options;
    const photo = pictureItem?.typeId === 'PICTURE_ITEM_AUTHOR' ? {...portrait, identity: 'portfolio'} : portrait;
    return route.fulfill({json: {items: [photo]}});
  });
  await openPage(page, '/persons/85');
  await expect(page.getByRole('heading', {name: 'Photos by this person'})).toBeVisible();
  await expect(page.locator('a[href="/persons/85/author/portfolio"]').first()).toBeVisible();
  await expect(page.getByRole('heading', {name: 'Photos of this person'})).toBeVisible();
  await expect(page.locator('a[href="/persons/85/portrait"]').first()).toBeVisible();
});

test('filtering authors by their initial keeps author and subject directories distinct', async ({page}) => {
  await page.route('**/api/v3/catalogue/initials?**', (route) =>
    route.fulfill({json: {latin: ['S', 'Z'], cyrillic: [], han: [], numbers: [], other: []}}),
  );
  await page.route('**/api/v3/items/search', (route) => {
    const {nameFirstChar, descendant} = route.request().postDataJSON().options;
    const author = descendant?.pictureItemsByItemId?.typeId === 'PICTURE_ITEM_AUTHOR';
    return route.fulfill({json: {items: author && nameFirstChar === 'S' ? [person] : []}});
  });
  await openPage(page, '/persons');
  await page.getByRole('link', {name: 'Authors', exact: true}).click();
  await page.getByRole('link', {name: 'S', exact: true}).click();
  await expect(page.getByRole('heading', {name: person.nameHtml})).toBeVisible();
  await page.getByRole('link', {name: 'Z', exact: true}).click();
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  await expect(page).toHaveURL(/authors\?char=Z/);
});

test('cutaway authors and brands lead to their own illustration collections', async ({page}) => {
  await page.route('**/api/v3/items/search', (route) => {
    const {typeId} = route.request().postDataJSON().options;
    return route.fulfill({
      json: {
        items:
          typeId === 'ITEM_TYPE_PERSON'
            ? [person]
            : [
                {
                  id: '41',
                  catname: 'lancia',
                  nameHtml: 'Lancia',
                  itemTypeId: 'ITEM_TYPE_BRAND',
                  descendantPicturesCount: 2,
                },
              ],
      },
    });
  });
  await openPage(page, '/cutaway');
  const nav = page.locator('app-cutaway-nav');
  await nav.getByRole('link', {name: 'Authors'}).click();
  await expect(page.locator('app-catalogue-list-item a[href="/persons/85"]').first()).toBeVisible();
  await nav.getByRole('link', {name: 'Brands'}).click();
  await expect(page.locator('app-catalogue-list-item a[href="/cutaway/brands/lancia"]').first()).toBeVisible();
});

test('a daily vehicle collection requests published photos for the date in its breadcrumb', async ({page}) => {
  await page.route('**/api/v3/pictures/search', (route) => {
    const {options} = route.request().postDataJSON();
    return route.fulfill({
      json: {items: options.acceptDate?.day === 26 && options.pictureItem?.itemId === '42' ? [portrait] : []},
    });
  });
  await openPage(page, '/new/2026-12-26/item/42');
  await expect(page.getByRole('heading', {name: 'Lancia Delta'})).toBeVisible();
  await expect(page.locator('app-thumbnail a[href="/picture/portrait"]').first()).toBeVisible();
  await expect(page.locator('nav[aria-label="breadcrumb"] a[href="/new/2026-12-26"]')).toBeVisible();
});

test('the twins group exposes its combined specifications and a scoped photo gallery', async ({page}) => {
  await page.route('**/api/v3/items/52?**', (route) =>
    route.fulfill({
      json: {
        id: '52',
        nameHtml: 'Delta and 600',
        nameText: 'Delta and 600',
        itemTypeId: 'ITEM_TYPE_TWINS',
        acceptedPicturesCount: 1,
        hasChildSpecs: true,
        description: 'Shared family',
      },
    }),
  );
  await page.route('**/api/v3/items/52/child-specifications*', (route) =>
    route.fulfill({json: {html: '<p>Wheelbase 2475 mm</p>'}}),
  );
  await page.route('**/api/v3/pictures/search', (route) => route.fulfill({json: {items: [portrait]}}));
  let retryNeeded = true;
  await page.route('**/api/v3/items/search', (route) => {
    if (route.request().postDataJSON().options?.parent?.parentId !== '52') return route.fallback();
    if (retryNeeded) {
      retryNeeded = false;
      return route.fulfill({status: 503, json: {message: 'Catalogue temporarily offline'}});
    }
    return route.fulfill({json: {items: [{id: '42', nameHtml: 'Lancia Delta', itemTypeId: 'ITEM_TYPE_VEHICLE'}]}});
  });
  await openPage(page, '/twins/group/52/specifications');
  await expect(page.getByText('Wheelbase 2475 mm')).toBeVisible();
  await page.getByRole('link', {name: 'group', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Delta and 600', exact: true})).toBeVisible();
  const members = page.locator('app-twins-group-items');
  await expect(members.getByRole('alert').getByText('Catalogue temporarily offline')).toBeVisible();
  await members.getByRole('button', {name: 'Refresh'}).click();
  await expect(members.getByRole('heading', {name: 'Lancia Delta'})).toBeVisible();
  await expect(members.getByRole('link', {name: 'Add photo'})).toHaveAttribute('href', '/upload?item_id=42');
  await openPage(page, '/twins/group/52/pictures');
  await expect(page.locator('app-thumbnail a[href="/twins/group/52/pictures/portrait"]').first()).toBeVisible();
});
