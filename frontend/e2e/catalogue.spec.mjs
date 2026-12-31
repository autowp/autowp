import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';

test('the alphabetical brand index scrolls to the chosen letter and opens its brand', async ({page}) => {
  await page.setViewportSize({width: 1024, height: 320});
  await openPage(page, '/brands');
  await expect(page.getByRole('button', {name: 'Language English'})).toBeVisible();
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const heading = page.getByRole('heading', {name: '→ L', exact: true});
  await expect(heading).not.toBeInViewport();
  await page.getByRole('button', {name: 'L', exact: true}).click();
  await expect(heading).toBeInViewport({ratio: 1});
  await page
    .getByRole('heading', {name: /Lancia/})
    .getByRole('link', {name: 'Lancia'})
    .click();
  await expect(page).toHaveURL(/\/lancia$/);
  await expect(page.getByRole('heading', {name: 'Lancia', exact: true})).toBeVisible();
  await expect(page.getByRole('link', {name: /New pictures.*7/})).toHaveAttribute('href', '/lancia/recent');
});

test('direct picture link renders its title, preview and original dimensions', async ({page}) => {
  const document = await openPage(page, '/picture/tx7abc');
  expect(document.status()).toBe(200);
  expect(await document.text()).toContain('Lancia Delta at Turin');
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
  const preview = page.getByRole('button', {name: 'Open gallery'}).locator('img');
  await expect(preview).toBeVisible();
  await expect.poll(() => preview.evaluate((img) => img.naturalWidth)).toBe(32);
  await expect(page.getByText('1600×900', {exact: true})).toBeVisible();
});

test('twins group shows both cars and links to their shared specifications', async ({page}) => {
  await openPage(page, '/twins/all');
  await expect(page.getByRole('heading', {name: 'Delta and 600'})).toBeVisible();
  await expect(page.getByText('Lancia Delta', {exact: true})).toBeVisible();
  await expect(page.getByText('Saab 600', {exact: true})).toBeVisible();
  await expect(page.getByRole('link', {name: 'specifications', exact: true})).toHaveAttribute(
    'href',
    '/twins/group/52/specifications',
  );
});

test('category directory displays the vehicle count beside the category link', async ({page}) => {
  await openPage(page, '/category');
  const card = page.locator('app-categories-index-item').filter({hasText: 'European hatchbacks'});
  await expect(card.getByRole('link', {name: 'European hatchbacks'})).toHaveAttribute('href', '/category/hatchbacks');
  await expect(card.getByText('2 vehicles', {exact: true})).toBeVisible();
});

test('switching a vehicle ranking replaces the model and its measured value', async ({page}) => {
  await openPage(page, '/mosts/fastest');
  await expect(page.getByRole('link', {name: 'Lancia Delta'})).toHaveAttribute('href', '/lancia/delta');
  await expect(page.getByRole('heading', {name: /^215\s*km\/h$/})).toBeVisible();
  const header = page.locator('.mosts-header');
  await header.getByText('fastest', {exact: true}).filter({visible: true}).click();
  await header.getByRole('link', {name: 'slowest', exact: true}).click();
  await expect(page).toHaveURL(/\/mosts\/slowest$/);
  await expect(page.getByRole('link', {name: 'Saab 600'})).toHaveAttribute('href', '/saab/600');
  await expect(page.getByRole('heading', {name: '155', exact: true})).toBeVisible();
  await expect(page.getByRole('link', {name: 'Lancia Delta'})).toHaveCount(0);
});

test('category cards use the correct preview sizes and offer uploads only for vehicles lacking photos', async ({
  page,
}) => {
  const image = {src: '/favicons/favicon-32x32.png', width: 32, height: 32};
  const category = {
    id: '51',
    catname: 'hatchbacks',
    itemTypeId: 'ITEM_TYPE_CATEGORY',
    nameHtml: 'European hatchbacks',
    nameText: 'European hatchbacks',
    childsCount: 2,
  };
  await page.route('**/api/v3/categories/paths/resolve', (route) =>
    route.fulfill({json: {path: [{catname: 'hatchbacks', itemId: '51', parentId: '0', item: category}]}}),
  );
  await page.route('**/api/v3/item-parents/search', (route) =>
    route.fulfill({
      json: {
        items: [
          {
            catname: 'delta',
            item: {
              id: '42',
              nameHtml: 'Delta',
              itemTypeId: 'ITEM_TYPE_VEHICLE',
              previewPictures: {
                largeFormat: true,
                pictures: [
                  {picture: {identity: 'front', nameText: 'Front', thumbLarge: image}},
                  {},
                  {picture: {identity: 'rear', nameText: 'Rear', thumbMedium: image}},
                ],
              },
            },
          },
          {
            catname: 'prisma',
            item: {id: '43', nameHtml: 'Prisma', itemTypeId: 'ITEM_TYPE_VEHICLE', previewPictures: {pictures: [{}]}},
          },
        ],
      },
    }),
  );
  await openPage(page, '/category');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'European hatchbacks', exact: true}).click();
  const cards = page.locator('app-categories-list-item');
  await expect(cards.first().getByRole('link', {name: 'Front', exact: true})).toHaveAttribute(
    'href',
    '/category/hatchbacks/delta/pictures/front',
  );
  await expect(cards.first().getByRole('link', {name: 'Rear', exact: true})).toHaveAttribute(
    'href',
    '/category/hatchbacks/delta/pictures/rear',
  );
  await expect(cards.first().getByRole('link', {name: 'Add photo'})).toHaveCount(0);
  await expect(cards.last().getByRole('link', {name: 'Add photo'})).toHaveAttribute('href', '/upload?item_id=43');
});

test('popular brand pictures link to logos, mixed photos and nested models in the correct context', async ({page}) => {
  const brand = {catname: 'lancia', itemTypeId: 'ITEM_TYPE_BRAND'};
  const model = {itemTypeId: 'ITEM_TYPE_VEHICLE', parents: [{catname: 'delta', item: brand}]};
  const items = [
    ['logo', {item: brand, perspectiveId: 22}, '/lancia/logotypes/logo'],
    ['mixed', {item: brand, perspectiveId: 25}, '/lancia/mixed/mixed'],
    ['other', {item: brand}, '/lancia/other/other'],
    [
      'evo',
      {item: {itemTypeId: 'ITEM_TYPE_VEHICLE', parents: [{catname: 'hf', item: model}]}},
      '/lancia/delta/hf/pictures/evo',
    ],
    ['orphan', {item: {itemTypeId: 'ITEM_TYPE_ENGINE', parents: []}}, '/picture/orphan'],
  ];
  await page.route('**/api/v3/pictures/search', (route) => {
    if (route.request().postDataJSON().order !== 'ORDER_LIKES') return route.fallback();
    return route.fulfill({
      json: {
        items: items.map(([identity, path], i) => ({
          id: String(701 + i),
          identity,
          nameHtml: identity,
          nameText: identity,
          thumbMedium: {src: '/favicons/favicon-32x32.png'},
          path: [path],
        })),
      },
    });
  });
  await openPage(page, '/lancia');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('footer').scrollIntoViewIfNeeded();
  const popular = page.locator('app-catalogue-index-pictures');
  await expect(popular.getByRole('heading', {name: 'Popular images'})).toBeVisible();
  for (const [, , path] of items) await expect(popular.locator('a[href="' + path + '"]').first()).toBeVisible();
});
for (const [path, name, map] of [
  ['/museums/680', 'Meridian museum', 'app-museum-map'],
  ['/factories/681', 'Equatorial works', 'app-factory-map'],
]) {
  test(name + ' displays its marker at a zero coordinate', async ({page}) => {
    const response = await openPage(page, path);
    expect(response.status()).toBe(200);
    await expect(page.getByRole('heading', {name, exact: true})).toBeVisible();
    await expect(page.locator(map + ' .leaflet-marker-icon')).toBeVisible();
    await expect(page.getByText('Visit the collection')).toBeVisible();
  });
}

test('brand resources group official websites, clubs and archives and use the URL for an unnamed link', async ({
  page,
}) => {
  const links = [
    {type: 'club', name: 'Lancia owners', url: 'https://club.example.test/'},
    {type: 'official', name: 'Official Lancia', url: 'https://lancia.example.test/'},
    {type: 'other', name: '', url: 'https://archive.example.test/'},
  ];
  await page.route('**/api/v3/catalogue/links?**', (route) =>
    route.fulfill({json: {items: links.map((link, index) => ({...link, id: String(index + 1)}))}}),
  );
  await openPage(page, '/brands');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page
    .getByRole('heading', {name: /Lancia/})
    .getByRole('link', {name: 'Lancia', exact: true})
    .click();
  for (const [index, label] of ['Car clubs', 'Official websites', 'Other'].entries()) {
    const entry = links[index];
    await expect(
      page
        .locator('p')
        .filter({has: page.getByText(label, {exact: true})})
        .getByRole('link', {name: entry.name || entry.url}),
    ).toHaveAttribute('href', entry.url);
  }
});
