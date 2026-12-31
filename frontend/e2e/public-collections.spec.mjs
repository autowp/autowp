import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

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
            specsContributors: [{userId: '154'}, {userId: '155'}],
            hasText: true,
            childsCounts: [],
          },
        ],
      },
    }),
  );
  await page.route('**/api/v3/users?**', (r) =>
    r.fulfill({
      json: {
        items: [
          {id: '154', name: 'Archive reader', identity: 'archivereader'},
          {id: '155', name: 'Technical editor', identity: 'specseditor'},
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
  await expect(section.getByRole('link', {name: 'Archive reader'})).toHaveAttribute('href', '/users/archivereader');
  await expect(section.getByRole('link', {name: 'Technical editor'})).toHaveAttribute('href', '/users/specseditor');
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
  await page.locator('app-thumbnail a[href="/picture/tx7abc"]').first().click();
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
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
    await page.locator('app-catalogue-list-item a[href="/lancia/delta"]').first().click();
    await expect(page.getByRole('heading', {name: 'Lancia Delta', exact: true, level: 1})).toBeVisible();
    await page.getByRole('link', {name: 'specifications', exact: true}).click();
    await expect(page.getByText('Wheelbase 2475 mm')).toBeVisible();
  });
}

for (const [section, title, perspective, excluded] of [
  ['mixed', 'Miscellaneous', 25, []],
  ['logotypes', 'Logotypes', 22, []],
  ['other', 'Unsorted', 0, [22, 25]],
]) {
  test(title + ' keeps the brand and perspective from thumbnails through the gallery and back', async ({page}) => {
    const path = '/lancia/' + section;
    const checkScope = (item) => {
      expect(item).toMatchObject({itemId: '41', typeId: 'PICTURE_ITEM_CONTENT'});
      expect(item.perspectiveId ?? 0).toBe(perspective);
      expect(item.excludePerspectiveId ?? []).toEqual(excluded);
    };
    await page.route('**/api/v3/pictures/search', (route) => {
      const {options} = route.request().postDataJSON();
      checkScope(options.pictureItem);
      expect(options.status).toBe('PICTURE_STATUS_ACCEPTED');
      return route.fulfill({
        json: {
          items: [
            {
              id: '701',
              identity: 'tx7abc',
              nameHtml: title,
              nameText: title,
              thumbMedium: {src: '/favicons/favicon-32x32.png'},
            },
          ],
        },
      });
    });
    await page.route('**/api/v3/pictures/lookup', (route) => {
      const {options, fields} = route.request().postDataJSON();
      checkScope(options.pictureItem);
      checkScope(fields.paginator.options.pictureItem);
      return route.fallback();
    });
    await page.route('**/api/v3/pictures/gallery', (route) => {
      checkScope(route.request().postDataJSON().request.options.pictureItem);
      return route.fallback();
    });
    await openPage(page, path);
    await expect(page.getByRole('heading', {name: title, exact: true})).toBeVisible();
    const thumbnail = page.locator('app-thumbnail').getByRole('link', {name: title, exact: true}).first();
    await thumbnail.click();
    await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
    await page.getByRole('button', {name: 'Open gallery'}).click();
    await expect(page).toHaveURL(new URL(path + '/gallery/tx7abc', page.url()).href);
    const slide = page.locator('.carousel-item.active');
    await expect(slide).toContainText('Prototype 1');
    await slide.getByRole('link', {name: 'Details'}).click();
    await page.getByRole('navigation', {name: 'breadcrumb'}).getByRole('link', {name: title, exact: true}).click();
    await expect(page).toHaveURL(new URL(path, page.url()).href);
    await expect(thumbnail).toBeVisible();
  });
}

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

for (const [section, type, name] of [
  ['concepts', 'ITEM_TYPE_VEHICLE', 'Delta prototype'],
  ['cars', 'ITEM_TYPE_VEHICLE', 'Delta production model'],
  ['engines', 'ITEM_TYPE_ENGINE', 'Turin test engine'],
]) {
  test('a contributor opens the specifications editor from the brand ' + section + ' list', async ({page, request}) => {
    const item = {
      id: '42',
      nameHtml: name,
      nameText: name,
      itemTypeId: type,
      route: ['/lancia', 'delta'],
      canEditSpecs: true,
      childsCounts: [],
      attrZoneId: '1',
    };
    await page.route('**/api/v3/items/search', (r) => {
      const {options, fields} = r.request().postDataJSON();
      return (options.isConcept || options.dateful) && fields.canEditSpecs
        ? r.fulfill({json: {items: [item]}})
        : r.fallback();
    });
    await page.route('**/api/v3/item-parents/search', (r) =>
      r.fulfill({json: {items: [{itemId: '42', catname: 'delta', item}]}}),
    );
    await page.route('**/api/v3/items/42?**', (r) => r.fulfill({json: item}));
    await signIn(page, request, '/account/email');
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    await openPage(page, '/lancia/' + section);
    const card = page.locator('app-catalogue-list-item').filter({hasText: name});
    await card.getByRole('link', {name: 'edit specs', exact: true}).click();
    await expect(page).toHaveURL(
      (url) => url.pathname === '/cars/specifications-editor' && url.searchParams.get('item_id') === '42',
    );
    await expect(page.getByRole('heading', {name: 'Specs editor of ' + name, exact: true})).toBeVisible();
  });
}

test('a curator follows a factory from the brand that lists its product groups and historical sources', async ({
  page,
  request,
}) => {
  const factory = {
    id: '61',
    nameHtml: 'Chivasso plant',
    nameText: 'Chivasso plant',
    itemTypeId: 'ITEM_TYPE_FACTORY',
    pictureItems: {items: [{picture: {thumbMedium: {src: '/favicons/favicon-32x32.png'}}}]},
  };
  await page.route('**/api/v3/items/search', (r) =>
    r.request().postDataJSON().options.typeId === 'ITEM_TYPE_FACTORY'
      ? r.fulfill({json: {items: [factory]}})
      : r.fallback(),
  );
  await page.route('**/api/v3/items/61?**', (r) => r.fulfill({json: factory}));
  await page.route('**/api/v3/brands/41/sections?**', (r) =>
    r.fulfill({
      json: {
        sections: [
          {
            name: 'catalogue/section/engines',
            routerLink: ['/lancia', 'engines'],
            groups: [{name: 'Engine families', count: 3, routerLink: ['/lancia', 'engines']}],
          },
          {
            name: 'Passenger vehicles',
            routerLink: [],
            groups: [{name: 'Delta', count: 1, routerLink: ['/lancia', 'delta']}],
          },
        ],
      },
    }),
  );
  const sources = [
    ['official', 'Official archive'],
    ['club', 'Delta owners club'],
    ['other', 'Period photographs'],
  ];
  await page.route('**/api/v3/catalogue/links?**', (r) =>
    r.fulfill({
      json: {
        items: sources.map(([type, name], i) => ({
          id: String(i + 1),
          type,
          name,
          url: 'https://archive.example/' + type,
        })),
      },
    }),
  );
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/brands');
  await page
    .getByRole('heading', {name: /Lancia/})
    .getByRole('link', {name: 'Lancia'})
    .click();
  await expect(page.getByRole('heading', {name: 'Engines', exact: true})).toBeVisible();
  await expect(page.getByRole('link', {name: /Engine families.*3/})).toHaveAttribute('href', '/lancia/engines');
  await expect(page.getByRole('heading', {name: 'Passenger vehicles'})).toBeVisible();
  for (const [type, name] of sources)
    await expect(page.getByRole('link', {name, exact: true})).toHaveAttribute(
      'href',
      'https://archive.example/' + type,
    );
  const plants = page.locator('section').filter({has: page.getByRole('heading', {name: 'Factories'})});
  await plants.getByRole('link', {name: 'Chivasso plant'}).last().click();
  await expect(page).toHaveURL(new URL('/factories/61', page.url()).href);
  await expect(page.getByRole('heading', {name: 'Chivasso plant'})).toBeVisible();
});
