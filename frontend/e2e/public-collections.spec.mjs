import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';

test('front page specifications lead to the ranked model and the contributor rankings', async ({page}) => {
  await page.route('**/api/v3/catalogue/top-specification-contributions*', (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: '42',
            nameHtml: 'Lancia Delta',
            itemTypeId: 'ITEM_TYPE_VEHICLE',
            route: ['/lancia', 'delta'],
            specsRoute: ['/lancia', 'delta', 'specifications'],
            previewPictures: {
              totalPictures: 1,
              pictures: [
                {},
                {
                  picture: {
                    id: '701',
                    identity: 'tx7abc',
                    nameText: 'Published prototype',
                    thumbMedium: {src: '/favicons/favicon-32x32.png', width: 32, height: 32},
                  },
                },
              ],
            },
            specsContributors: [],
            hasText: true,
            childsCounts: [],
          },
        ],
      },
    }),
  );
  await openPage(page, '/');
  const section = page.locator('app-index-specs-cars');
  await expect(section.locator('a[href="/lancia/delta"]').first()).toBeVisible();
  await expect(section.getByRole('link', {name: 'Published prototype'})).toHaveAttribute(
    'href',
    '/lancia/delta/pictures/tx7abc',
  );
  await expect(section.locator('a img')).toHaveCount(1);
  await section.getByRole('link', {name: 'Statistics'}).click();
  await expect(page).toHaveURL(/\/users\/rating$/);
});

test('a photographer portfolio preserves its owner when drilling down to a brand', async ({page}) => {
  await page.route('**/api/v3/pictures/search', (route) => {
    const {options} = route.request().postDataJSON();
    if (options.ownerId !== '84' || options.pictureItem?.itemParentCacheAncestor?.parentId !== '41')
      return route.fallback();
    return route.fulfill({
      json: {
        items: [
          {
            id: '701',
            identity: 'tx7abc',
            nameText: 'At Turin',
            nameHtml: 'At Turin',
            thumbMedium: {src: '/favicons/favicon-32x32.png', width: 32, height: 32},
          },
        ],
      },
    });
  });
  await openPage(page, '/users/test-photographer/pictures');
  await page.getByRole('link', {name: 'Lancia', exact: true}).last().click();
  await expect(page.getByRole('heading', {name: 'Lancia pictures'})).toBeVisible();
  await expect(page.locator('app-thumbnail a[href="/picture/tx7abc"]').first()).toBeVisible();
  await expect(page.getByRole('link', {name: "User's pictures"})).toHaveAttribute(
    'href',
    '/users/test-photographer/pictures',
  );
});

for (const [section, title] of [
  ['engines', 'Lancia Engines'],
  ['concepts', 'Lancia concepts & prototypes'],
]) {
  test('Lancia ' + section + ' links to the catalogue model within the selected brand', async ({page}) => {
    const car = {
      id: '42',
      nameHtml: 'Delta prototype',
      itemTypeId: section === 'engines' ? 'ITEM_TYPE_ENGINE' : 'ITEM_TYPE_VEHICLE',
      route: ['/lancia', 'delta'],
      hasText: true,
      childsCounts: [],
    };
    await page.route('**/api/v3/item-parents/search', (route) =>
      route.fulfill({json: {items: [{item: car, itemId: '42', catname: 'delta'}]}}),
    );
    await page.route('**/api/v3/items/search', (route) =>
      route.request().postDataJSON().options.isConcept ? route.fulfill({json: {items: [car]}}) : route.fallback(),
    );
    await openPage(page, '/lancia/' + section);
    await expect(page.getByRole('heading', {name: title})).toBeVisible();
    await expect(page.locator('app-catalogue-list-item a[href="/lancia/delta"]').first()).toBeVisible();
  });
}

test('miscellaneous brand thumbnails retain the selected section on their detail link', async ({page}) => {
  await page.route('**/api/v3/pictures/search', (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: '701',
            identity: 'tx7abc',
            nameHtml: 'Mixed scene',
            nameText: 'Mixed scene',
            thumbMedium: {src: '/favicons/favicon-32x32.png', width: 32, height: 32},
          },
        ],
      },
    }),
  );
  await openPage(page, '/lancia/mixed');
  await expect(page.getByRole('heading', {name: 'Miscellaneous'})).toBeVisible();
  await expect(page.locator('app-thumbnail a[href="/lancia/mixed/tx7abc"]').first()).toBeVisible();
});

test('project statistics remain readable with a missing contributor profile', async ({page}) => {
  await page.route('**/api/v3/project', (route) =>
    route.fulfill({
      json: {
        contributors: ['890'],
        totalItems: 27351,
        totalPictures: 1250,
        totalUsers: 350,
        totalComments: 200,
        picturesSize: 128,
      },
    }),
  );
  await openPage(page, '/about');
  await expect(page.locator('app-about remark')).toContainText('27351');
  await expect(page.locator('app-about remark')).toContainText('#890');
  await expect(page.getByRole('link', {name: 'https://github.com/autowp/autowp'})).toHaveAttribute(
    'href',
    'https://github.com/autowp/autowp',
  );
});
