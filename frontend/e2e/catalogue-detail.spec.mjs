import {expect} from '@playwright/test';

import {gotoPage, openPage, reloadPage, test} from './browser.mjs';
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
  await reloadPage(page);
  await expect(input).toHaveValue('6.75');
  await page.getByRole('link', {name: 'Result', exact: true}).click();
  await expect(page.getByText('Wheelbase 2475 mm')).toBeVisible();
});

test('a mobile visitor opens a closed forum topic from the main menu and returns to its section', async ({page}) => {
  await page.setViewportSize({width: 390, height: 844});
  await openPage(page, '/rules');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const toggle = page.getByRole('button', {name: 'Toggle navigation'});
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await page.locator('#main-nav').getByRole('link', {name: 'Forums', exact: true}).click();
  await page.getByRole('link', {name: 'Vehicle identification'}).click();
  await page.getByRole('link', {name: 'Identify this prototype'}).click();
  await expect(page.getByText('Topic is closed by site administration')).toBeVisible();
  await expect(page.getByRole('link', {name: 'Vehicle identification'})).toHaveAttribute('href', '/forums/14');
  await expect(page.locator('app-comments').getByRole('textbox')).toHaveCount(0);
  await page.getByRole('link', {name: 'Vehicle identification'}).click();
  await expect(page.getByRole('link', {name: 'Identify this prototype'})).toBeVisible();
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
  await openPage(page, '/lancia');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'Chronological', exact: true}).click();
  await page.getByRole('link', {name: /Passenger cars/i}).click();
  await expect(page.getByRole('heading', {name: 'Lancia Delta', exact: true})).toBeVisible();
  await expect(page.locator('app-catalogue-list-item a[href="/lancia/delta/specifications"]')).toBeVisible();
  await page.getByRole('link', {name: /Trucks 0/}).click();
  await expect(page).toHaveURL(/\/lancia\/cars\/trucks/);
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  await expect(page.locator('app-catalogue-list-item')).toHaveCount(0);
  await page.getByRole('navigation', {name: 'breadcrumb'}).getByRole('link', {name: 'In chronological order'}).click();
  await expect(page.getByRole('heading', {name: 'Lancia in chronological order'})).toBeVisible();
  await page.locator('app-catalogue-list-item').getByRole('link', {name: 'specifications', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Specifications of Lancia Delta'})).toBeVisible();
});

test('a reader follows a model from the brand chronology to its twins group and its vehicle category', async ({
  page,
}) => {
  await openPage(page, '/lancia');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'Chronological', exact: true}).click();
  const model = page
    .locator('app-catalogue-list-item')
    .filter({has: page.getByRole('heading', {name: 'Lancia Delta'})});
  await model.getByRole('link', {name: 'twins', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Delta and 600', exact: true})).toBeVisible();
  await page.goBack();
  await model.getByRole('link', {name: 'European hatchbacks'}).click();
  await expect(page.getByRole('heading', {name: 'European hatchbacks', exact: true})).toBeVisible();
  await expect(page).toHaveURL(/\/category\/hatchbacks$/);
});

test('recent brand photos without a catalogue path still open the individual picture', async ({page}) => {
  const response = await openPage(page, '/lancia/recent');
  expect(await response.text()).toContain('href="/picture/tx7abc"');
  await expect(page.getByRole('heading', {name: 'Latest pictures of Lancia'})).toBeVisible();
  const link = page.locator('app-thumbnail a[href="/picture/tx7abc"]').first();
  await link.click();
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
});

for (const scope of ['/lancia/delta/pictures', '/lancia/delta/exact/pictures']) {
  test(scope + ' preserves the vehicle scope on thumbnail links', async ({page}) => {
    const response = await openPage(page, scope);
    const html = await response.text();
    const href = 'href="' + scope + '/tx7abc"';
    if (scope.includes('/exact/')) expect(html).toContain(href);
    else expect(html).not.toContain(href);
    await expect(page.getByRole('heading', {name: /All pictures of Lancia Delta/})).toBeVisible();
    await expect(page.locator('app-thumbnail a').first()).toHaveAttribute('href', scope + '/tx7abc');
  });
}

test('a direct model photograph renders its heading and records a view in the browser', async ({page}) => {
  const view = page.waitForRequest(
    (req) => req.method() === 'POST' && req.url().endsWith('/pictures/9007199254740997/views'),
  );
  const response = await openPage(page, '/lancia/delta/exact/pictures/tx7abc');
  expect(response.status()).toBe(200);
  expect(await response.text()).toContain('>Lancia Delta at Turin</span>');
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
  await view;
});

test('recent brand photos redirect out-of-range requests to the last page during SSR', async ({request}) => {
  const response = await request.get('http://127.0.0.1:8080/lancia/recent?page=9&from=gallery', {maxRedirects: 0});
  expect(response.status()).toBe(301);
  expect(response.headers().location).toBe('/lancia/recent?page=1&from=gallery');
});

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

test('the curator follows the vehicle inbox counter into the correctly scoped moderation queue', async ({
  page,
  request,
}) => {
  const vehicle = {
    id: '42',
    nameText: 'Lancia Delta',
    nameHtml: 'Lancia Delta',
    itemTypeId: 'ITEM_TYPE_VEHICLE',
    isGroup: true,
    childsCounts: [],
  };
  const brand = {id: '41', catname: 'lancia', nameHtml: 'Lancia'};
  await page.route('**/api/v3/catalogue/paths/resolve', (r) => {
    const {fields} = r.request().postDataJSON();
    return r.fulfill({
      json: {
        brand,
        path: [
          {catname: 'delta', itemId: '42', item: {...vehicle, inboxPicturesCount: fields.inboxPicturesCount ? 2 : 0}},
        ],
      },
    });
  });
  await page.route('**/api/v3/pictures/search', (r) => {
    const {options} = r.request().postDataJSON();
    const inbox =
      options.statuses?.includes('PICTURE_STATUS_INBOX') &&
      options.pictureItem?.itemParentCacheAncestor?.parentId === '42';
    return r.fulfill({
      json: {
        items: inbox
          ? ['731', '732'].map((id) => ({
              id,
              nameHtml: 'Delta submission ' + id,
              nameText: 'Delta submission ' + id,
              status: 'PICTURE_STATUS_INBOX',
            }))
          : [],
      },
    });
  });
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/lancia/delta');
  await page.getByRole('link', {name: /inbox\s*\(2\)/i}).click();
  await expect(page.locator('app-thumbnail')).toHaveText([/Delta submission 731/, /Delta submission 732/]);
  expect(new URL(page.url()).searchParams.get('item_id')).toBe('42');
});

test('recently published photographs link the signed-in contributor to each photo in its catalogue section', async ({
  page,
  request,
}) => {
  const brand = {itemTypeId: 'ITEM_TYPE_BRAND', catname: 'lancia'};
  const family = {itemTypeId: 'ITEM_TYPE_VEHICLE', parents: [{catname: 'delta', item: brand}]};
  const rows = [
    ['badge', 'Factory emblem', [{item: brand, perspectiveId: 22}], '/lancia/logotypes/badge'],
    ['lineup', 'Model lineup', [{item: brand, perspectiveId: 25}], '/lancia/mixed/lineup'],
    ['stand', 'Factory stand', [{item: brand}], '/lancia/other/stand'],
    [
      'motor',
      'Prototype motor',
      [{item: {itemTypeId: 'ITEM_TYPE_ENGINE', parents: [{catname: 'engine', item: family}]}}],
      '/lancia/delta/engine/pictures/motor',
    ],
    ['team', 'Team presentation', [{item: {itemTypeId: 'ITEM_TYPE_PERSON'}}], '/picture/team'],
    [
      'race',
      'Rally edition',
      [
        {
          item: {
            itemTypeId: 'ITEM_TYPE_VEHICLE',
            parents: [{catname: 'museum', item: {itemTypeId: 'ITEM_TYPE_MUSEUM'}}],
          },
        },
        {
          item: {
            itemTypeId: 'ITEM_TYPE_VEHICLE',
            parents: [
              {catname: 'collection', item: {itemTypeId: 'ITEM_TYPE_VEHICLE', parents: []}},
              {catname: 'rally', item: {itemTypeId: 'ITEM_TYPE_ENGINE', parents: [{catname: 'delta', item: brand}]}},
            ],
          },
        },
      ],
      '/lancia/delta/rally/pictures/race',
    ],
  ];
  await page.route('**/api/v3/pictures/search', (r) => {
    const {options} = r.request().postDataJSON();
    if (options.pictureItem?.itemParentCacheAncestor?.parentId !== '41') return r.fallback();
    return r.fulfill({
      json: {
        items: rows.map(([identity, name, path], index) => ({
          id: String(701 + index),
          identity,
          nameHtml: name,
          nameText: name,
          path,
        })),
      },
    });
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/lancia/recent');
  for (const [, name, , href] of rows) {
    await expect(page.locator('app-thumbnail').getByRole('link', {name, exact: true})).toHaveAttribute('href', href);
  }
});

for (const [path, id, title] of [
  ['/persons/85', '85', 'Studio photographer'],
  ['/factories/61/items', '61', 'Turin plant'],
  ['/lancia/delta/pictures', '42', 'Lancia Delta'],
]) {
  test('a curator opens the correct metadata editor from ' + path, async ({page, request}) => {
    await signIn(page, request, '/account/email', 'ui-curator');
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    await gotoPage(page, path);
    await page.getByRole('link', {name: 'edit', exact: true}).click();
    await expect(page).toHaveURL(new URL('/moder/items/item/' + id, page.url()).href);
    await expect(page.getByRole('heading', {level: 1})).toContainText(title);
    await expect(page.getByText('Database id: ' + id, {exact: true})).toBeVisible();
  });
}

test('a curator switches between competition and tuned cars in a model family and finds the right specifications', async ({
  page,
  request,
}) => {
  const variants = {
    ITEM_TYPE_DEFAULT: ['43', 'delta', 'Production Delta'],
    ITEM_TYPE_SPORT: ['44', 'hf', 'Delta HF rally'],
    ITEM_TYPE_TUNING: ['45', 'evo', 'Delta Evo tuning'],
  };
  const group = {
    id: '42',
    nameHtml: 'Delta family',
    itemTypeId: 'ITEM_TYPE_VEHICLE',
    isGroup: true,
    childsCounts: Object.keys(variants).map((type) => ({type, count: 1})),
  };
  await page.route('**/api/v3/catalogue/paths/resolve', (route) => {
    const {path} = route.request().postDataJSON();
    const nodes = [{catname: 'delta', itemId: group.id, item: group}];
    if (path !== 'delta') {
      const variant = Object.values(variants).find(([, slug]) => path === 'delta/' + slug);
      if (!variant) return route.fallback();
      const [id, catname, nameHtml] = variant;
      nodes.push({catname, itemId: id, item: {id, nameHtml, itemTypeId: 'ITEM_TYPE_VEHICLE', hasChildSpecs: true}});
    }
    return route.fulfill({json: {brand: {id: '41', catname: 'lancia', nameHtml: 'Lancia'}, path: nodes}});
  });
  const wheelbases = {'44': '2450 mm', '45': '2490 mm'};
  await page.route('**/api/v3/items/*/child-specifications*', (route) => {
    const id = new URL(route.request().url()).pathname.split('/').at(-2);
    return route.fulfill({json: {html: '<p>Wheelbase ' + wheelbases[id] + '</p>'}});
  });
  await page.route('**/api/v3/item-parents/search', (route) => {
    const {options} = route.request().postDataJSON();
    if (options.parentId !== '42') return route.fallback();
    const [itemId, catname, nameHtml] = variants[options.type ?? 'ITEM_TYPE_DEFAULT'];
    return route.fulfill({
      json: {
        items: [{itemId, catname, item: {id: itemId, nameHtml, itemTypeId: 'ITEM_TYPE_VEHICLE', hasChildSpecs: true}}],
      },
    });
  });
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/lancia/delta');
  for (const [section, type] of [
    ['sport', 'ITEM_TYPE_SPORT'],
    ['tuning', 'ITEM_TYPE_TUNING'],
  ]) {
    await page.locator('a.nav-link[href="/lancia/delta/' + section + '"]').click();
    const [id, slug, name] = variants[type];
    const card = page.locator('app-catalogue-list-item').filter({hasText: name});
    await expect(card).toBeVisible();
    await card.locator('a[href="/lancia/delta/' + slug + '/specifications"]').click();
    await expect(page.getByRole('heading', {name: 'Specifications of ' + name})).toBeVisible();
    await expect(page.getByText('Wheelbase ' + wheelbases[id], {exact: true})).toBeVisible();
    await page.getByRole('navigation', {name: 'breadcrumb'}).getByRole('link', {name: 'Delta family'}).click();
    await expect(page.getByRole('heading', {name: 'Delta family', exact: true, level: 1})).toBeVisible();
  }
});

test('a brand curator follows the flagged comments counter to the reports for that brand', async ({page, request}) => {
  await page.route('**/api/v3/items/search', (route) => {
    const {fields, options} = route.request().postDataJSON();
    if (options.catname !== 'lancia' || options.typeId !== 'ITEM_TYPE_BRAND') return route.fallback();
    return route.fulfill({
      json: {
        items: [
          {
            id: '41',
            catname: 'lancia',
            nameHtml: 'Lancia',
            nameOnly: 'Lancia',
            nameText: 'Lancia',
            logo120: {src: '/favicons/favicon-32x32.png'},
            inboxPicturesCount: fields.inboxPicturesCount ? 8 : 0,
            commentsAttentionsCount: fields.commentsAttentionsCount ? 2 : 0,
          },
        ],
      },
    });
  });
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/lancia');
  await expect(page.getByRole('link', {name: /Brand inbox\s*8/i})).toBeVisible();
  await page.getByRole('link', {name: /comments\s*2/i}).click();
  await expect(page).toHaveURL(
    (url) =>
      url.pathname === '/moder/comments' &&
      url.searchParams.get('pictures_of_item_id') === '41' &&
      url.searchParams.get('moderator_attention') === 'REQUIRED',
  );
});

test('a curator inspects the pictures of a leaf model in its category and opens the model editor', async ({
  page,
  request,
}) => {
  const category = {id: '51', catname: 'hatchbacks', nameHtml: 'Hatchbacks', itemTypeId: 'ITEM_TYPE_CATEGORY'};
  const thumb = {src: '/favicons/favicon-32x32.png'};
  const model = {
    id: '42',
    catname: 'delta',
    nameHtml: 'Lancia Delta',
    itemTypeId: 'ITEM_TYPE_VEHICLE',
    childsCount: 0,
    acceptedPicturesCount: 5,
    canEditSpecs: true,
    previewPictures: {
      largeFormat: true,
      pictures: Array.from({length: 5}, (_, i) => ({
        picture: {identity: 'side-' + i, nameText: 'Studio view ' + i, thumbLarge: thumb, thumbMedium: thumb},
      })),
    },
  };
  await page.route('**/api/v3/categories/paths/resolve', (route) =>
    route.fulfill({
      json: {
        path: [
          {itemId: '51', parentId: '0', catname: 'hatchbacks', item: category},
          {itemId: '42', parentId: '51', catname: 'delta', item: model},
        ],
      },
    }),
  );
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/category/hatchbacks/delta');
  const card = page
    .locator('app-categories-list-item')
    .filter({has: page.getByRole('heading', {name: 'Lancia Delta'})});
  await expect(card.getByRole('link', {name: 'Studio view 4'})).toHaveAttribute(
    'href',
    '/category/hatchbacks/delta/pictures/side-4',
  );
  await expect(card.getByRole('link', {name: /all pictures.*5/i})).toHaveAttribute(
    'href',
    '/category/hatchbacks/delta/pictures',
  );
  await card.getByRole('link', {name: 'edit', exact: true}).click();
  await expect(page.getByText('Database id: 42', {exact: true})).toBeVisible();
});
