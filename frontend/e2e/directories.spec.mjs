import {expect} from '@playwright/test';

import {gotoPage, openPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

for (const [path, title] of [
  ['/cutaway', 'Cutaway illustration'],
  ['/top-view', 'Overhead prototype'],
]) {
  test(path + ' links visitors to published photos of the requested perspective', async ({page}) => {
    await openPage(page, path);
    const photograph = page.getByRole('link', {name: title, exact: true});
    await expect(photograph).toHaveAttribute('href', '/picture/tx7abc');
    await photograph.click();
    await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
  });
}

test('the daily photo list separates alternative names and links to the previous publication day', async ({page}) => {
  await openPage(page, '/new/2026-12-26');
  await expect(page.getByRole('heading', {name: 'Lancia Delta', exact: true})).toBeVisible();
  await expect(page.getByRole('heading', {name: 'Saab-Lancia 600', exact: true})).toBeVisible();
  const previousDay = page.locator('a[href="/new/2026-12-24"]').first();
  const photograph = page.getByRole('link', {name: 'Prototype 1', exact: true});
  await expect(photograph).toHaveAttribute('href', '/picture/tx7abc');
  await previousDay.click();
  await expect(page).toHaveURL(/\/new\/2026-12-24$/);
  await expect(
    page.getByRole('link', {name: 'Prototype 2', exact: true}).filter({hasText: 'Prototype 2'}),
  ).toBeVisible();
  await page.locator('a[href="/new/2026-12-26"]').first().click();
  await photograph.click();
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
});

test('user rankings replace picture totals with comment likes', async ({page}) => {
  await openPage(page, '/users/rating/pictures');
  await expect(page.getByRole('cell', {name: '137', exact: true})).toBeVisible();
  await page.getByRole('link', {name: 'Likes', exact: true}).click();
  await expect(page.getByRole('cell', {name: '42', exact: true})).toBeVisible();
  await expect(page.getByRole('cell', {name: '137', exact: true})).toHaveCount(0);
});

test('the event log keeps the article link when the author profile is unavailable', async ({page}) => {
  await openPage(page, '/log?article_id=13');
  const row = page.getByRole('row').filter({hasText: 'Updated road test'});
  await expect(row).toContainText('#84');
  await row.getByRole('link', {name: 'Road test'}).click();
  await expect(page.getByRole('heading', {name: 'Road test'})).toBeVisible();
});

test('vehicle-of-the-day selection carries the date and anonymous choice to the vehicle picker', async ({page}) => {
  await openPage(page, '/donate/vod');
  await page.locator('a[href*="date=2027-01-03"]').click();
  await expect(page.getByText('(busy)', {exact: false}).first()).toBeVisible();
  await page.getByRole('link', {name: 'Anonymously', exact: true}).click();
  const choose = page.getByRole('link', {name: 'Choose …'});
  await choose.click();
  await expect(page.getByRole('heading', {name: 'Select'})).toBeVisible();
  const params = new URL(page.url()).searchParams;
  expect(params.get('date')).toBe('2027-01-03');
  expect(params.get('anonymous')).toBe('1');
});

test('sorting a profile’s comments retains the user and resets the page', async ({page}) => {
  await openPage(page, '/users/test-photographer/comments?page=3');
  await page.route('**/api/v3/comments?**', (route) => {
    const params = new URL(route.request().url()).searchParams;
    if (params.get('order') !== 'VOTE_DESC') return route.fulfill({json: {items: []}});
    expect(params.get('userId')).toBe('84');
    return route.fulfill({
      json: {items: [{id: '55', preview: 'Annotated prototype', route: ['/picture', 'tx7abc'], vote: 8}]},
    });
  });
  await page.getByRole('link', {name: 'Positive', exact: true}).click();
  await expect(page.getByRole('link', {name: 'Annotated prototype'})).toHaveAttribute('href', '/picture/tx7abc#msg55');
  expect(new URL(page.url()).searchParams.has('page')).toBe(false);
});

test('factory products identify both the originating plant and the vehicle', async ({page}) => {
  await openPage(page, '/factories/61');
  await expect(page.getByRole('link', {name: 'Lancia Delta'})).toHaveAttribute('href', '/lancia/delta');
  await page.getByRole('link', {name: 'Products', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Products'})).toBeVisible();
  await expect(
    page.getByRole('navigation', {name: 'breadcrumb'}).getByRole('link', {name: 'Turin plant'}),
  ).toHaveAttribute('href', '/factories/61');
});

test('museum description remains visible while its photos are retried', async ({page}) => {
  const endpoint = '**/api/v3/pictures/search';
  await page.route(endpoint, (route) =>
    route.fulfill({status: 503, json: {message: 'Museum pictures temporarily unavailable'}}),
  );
  await openPage(page, '/museums/62');
  const failure = page.getByRole('alert').filter({hasText: 'Museum pictures temporarily unavailable'});
  await expect(failure).toBeVisible();
  const description = page.getByText('Historic prototypes on display', {exact: true});
  await expect(description).toBeVisible();
  await page.route(endpoint, (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: '73',
            identity: 'tx7abc',
            nameHtml: 'Museum exhibit',
            nameText: 'Museum exhibit',
            thumbMedium: {src: '/favicons/favicon-32x32.png', width: 32, height: 32},
          },
        ],
      },
    }),
  );
  await failure.getByRole('button', {name: 'Refresh'}).click();
  await expect(page.getByRole('img', {name: 'Museum exhibit'})).toBeVisible();
  await expect(description).toBeVisible();
});

test('category links keep the selected category when opening its photo list', async ({page}) => {
  await openPage(page, '/category');
  await page.getByRole('link', {name: 'European hatchbacks'}).click();
  await expect(page.getByRole('heading', {name: 'European hatchbacks'})).toBeVisible();
  await page.getByRole('link', {name: 'all pictures', exact: true}).click();
  await expect(page).toHaveURL(/category\/hatchbacks\/pictures$/);
  await expect(page.getByRole('link', {name: 'details', exact: true})).toHaveAttribute('href', '/category/hatchbacks');
});

test('changing chart parameters replaces a plotted series with its empty state', async ({page}) => {
  await page.route('**/api/v3/specification-charts', (route) =>
    route.fulfill({
      json: {
        parameters: [
          {id: '1', name: 'Power output'},
          {id: '2', name: 'Brake diameter'},
        ],
      },
    }),
  );
  await page.route('**/api/v3/specification-charts/1', (route) =>
    route.fulfill({
      json: {
        datasets: [
          {name: 'Prototype', values: {'2020': {type: 'FLOAT', floatValue: 28.5}}},
          {name: 'Production', values: {'2021': {type: 'INTEGER', intValue: 31}}},
        ],
      },
    }),
  );
  await page.route('**/api/v3/specification-charts/2', (route) => route.fulfill({json: {datasets: []}}));
  await openPage(page, '/chart');
  await expect(page.locator('canvas')).toBeVisible();
  await page.getByRole('button', {name: 'Brake diameter'}).click();
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  await expect(page.locator('canvas')).toHaveCount(0);
});

test('vehicle-of-the-day payment rechecks the price and date before handing off to the payment provider', async ({
  page,
}) => {
  let free = true,
    paid = false,
    price = 500;
  await page.route('**/api/v3/donations/vehicle-of-the-day', (route) =>
    route.fulfill({json: {sum: price, dates: [{date: '2027-01-03T12:00:00Z', free}]}}),
  );
  await page.route('https://yoomoney.ru/quickpay/confirm', (route) => {
    paid = true;
    return route.fulfill({body: 'Test provider'});
  });
  await page.route('**/api/v3/items/search', (route) =>
    route.fulfill({json: {items: [{id: '41', nameOnly: 'Lancia'}]}}),
  );
  await page.route('**/api/v3/item-parents/search', (route) => {
    const group = route.request().postDataJSON().options.parentId === '41';
    return route.fulfill({
      json: {
        items: group
          ? [{itemId: '42', item: {nameHtml: 'Delta family', childsCount: 1}}]
          : [{itemId: '683', item: {nameHtml: 'Lancia Delta', isCompilesItemOfDay: true}}],
      },
    });
  });
  await openPage(page, '/donate/vod');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('a[href*="date=2027-01-03"]').click();
  await page.getByRole('link', {name: 'Choose …'}).click();
  await page.getByRole('link', {name: 'Lancia', exact: true}).click();
  await page.getByRole('link', {name: 'Delta family'}).click();
  await page.getByRole('link', {name: 'Lancia Delta', exact: true}).click();
  const pay = page.getByRole('button', {name: 'Pay', exact: true});
  await expect(pay).toBeEnabled();
  await expect(page.locator('input[name=label]')).toHaveValue('vod/2027-01-03/683/0');
  price = 600;
  await pay.click();
  await expect(page.locator('input[name=sum]')).toHaveValue('600');
  free = false;
  await pay.click();
  await expect(pay).toHaveCount(0);
  await expect(page.getByRole('button', {name: 'Credit card'})).toBeDisabled();
  expect(paid).toBe(false);
});

test('a signed-in donor confirms the date, vehicle and attribution before paying', async ({page, request}) => {
  const date = '2027-01-03';
  const paid = Promise.withResolvers();
  await page.route('https://yoomoney.ru/quickpay/confirm', (r) => {
    paid.resolve(Object.fromEntries(new URLSearchParams(r.request().postData())));
    return r.fulfill({contentType: 'text/html', body: '<h1>Test checkout</h1>'});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/donate/vod?date=' + date + '&item_id=683');
  const label = page.locator('input[name=label]');
  await expect(label).toHaveValue('vod/' + date + '/683/41');
  await page.getByRole('link', {name: 'Anonymously', exact: true}).click();
  await expect(label).toHaveValue('vod/' + date + '/683/0');
  await page.getByRole('link', {name: 'With the name (registration required)'}).click();
  await expect(label).toHaveValue('vod/' + date + '/683/41');
  await page.getByRole('button', {name: 'Pay', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Test checkout'})).toBeVisible();
  expect(await paid.promise).toMatchObject({
    label: 'vod/' + date + '/683/41',
    paymentType: 'AC',
    successURL: 'https://en.wheelsage.org/donate/vod/success',
  });
});

test('a contributor can find the fan behind a picture ranking and the brand behind a specifications ranking', async ({
  page,
  request,
}) => {
  const author = {
    id: '84',
    name: 'Test Photographer',
    identity: 'test-photographer',
    route: ['/users', 'test-photographer'],
  };
  const fan = {id: '86', name: 'Studio Reader', identity: 'studio-reader', route: ['/users', 'studio-reader']};
  await page.route(/\/api\/v3\/ratings\/users\/(picture-likes|specifications)$/u, (route) =>
    route.fulfill({json: {users: [{userId: '84', volume: '57', weight: 1.75}]}}),
  );
  await page.route('**/api/v3/ratings/users/details?**', (route) => {
    const specs = new URL(route.request().url()).searchParams.get('kind') === 'USER_RATING_KIND_SPECS';
    return route.fulfill({
      json: {
        details: [
          {
            userId: '84',
            brands: specs ? [{name: 'Lancia', route: ['/lancia'], volume: '15'}] : [],
            fans: specs ? [] : [{userId: '86', volume: '4'}],
          },
        ],
      },
    });
  });
  await page.route('**/api/v3/users?**', (route) => {
    const ids = new URL(route.request().url()).searchParams.getAll('id');
    return ids.some((id) => ['84', '86'].includes(id))
      ? route.fulfill({json: {items: [author, fan].filter((user) => ids.includes(user.id))}})
      : route.fallback();
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/users/rating/pictures');
  await page.getByRole('link', {name: 'Picture likes', exact: true}).click();
  const ranking = page.getByRole('table').getByRole('row').filter({hasText: '57'});
  await expect(ranking.getByRole('link', {name: 'Studio Reader'})).toHaveAttribute('href', '/users/studio-reader');
  await expect(ranking).toContainText('+4');
  await page.getByRole('link', {name: 'Specifications', exact: true}).click();
  await expect(ranking).toContainText('1.75');
  await expect(ranking).toContainText('+15');
  await ranking.getByRole('link', {name: 'Lancia', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Lancia', exact: true}).first()).toBeVisible();
});

test('a contributor browses a publication day and opens all the photos of one model without mixing dates', async ({
  page,
  request,
}) => {
  const date = {year: 2026, month: 12, day: 24};
  const image = {src: '/favicons/favicon-32x32.png', width: 32, height: 32};
  const photo = (i) => ({
    id: String(701 + i),
    identity: 'december-' + i,
    nameText: 'Archive photo ' + i,
    nameHtml: 'Archive photo ' + i,
    thumbMedium: image,
  });
  const pics = Array.from({length: 7}, (_, i) => photo(i));
  await page.route('**/api/v3/pictures/newbox?**', (route) =>
    route.fulfill({
      json: {
        currentDate: date,
        currentCount: 8,
        nextDate: {...date, day: 26},
        nextCount: 1,
        groups: [
          {type: 'pictures', pictures: [photo(7)]},
          {
            type: 'item',
            item: {id: '42', nameHtml: 'Lancia Delta', specsRoute: ['/lancia', 'delta', 'specifications']},
            pictures: pics.slice(0, 6),
            totalPictures: 7,
          },
        ],
      },
    }),
  );
  await page.route('**/api/v3/pictures/search', (route) => {
    const {options} = route.request().postDataJSON();
    if (options.pictureItem?.itemId !== '42') return route.fallback();
    expect(options).toMatchObject({acceptDate: date, status: 'PICTURE_STATUS_ACCEPTED'});
    return route.fulfill({json: {items: pics}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/new');
  await expect(page).toHaveURL(new URL('/new/2026-12-24', page.url()).href);
  await expect(
    page.getByRole('link', {name: 'Archive photo 7', exact: true}).filter({hasText: 'Archive photo 7'}),
  ).toHaveAttribute('href', '/picture/december-7');
  await expect(page.locator('a[href="/new/2026-12-26"]')).toBeVisible();
  await page.getByRole('link', {name: /all pictures.*7/i}).click();
  await expect(page.getByRole('heading', {name: 'Lancia Delta'})).toBeVisible();
  await expect(page.locator('app-thumbnail')).toHaveCount(7);
  await expect(
    page.getByRole('link', {name: 'Archive photo 6', exact: true}).filter({hasText: 'Archive photo 6'}),
  ).toHaveAttribute('href', '/picture/december-6');
  await expect(page.getByRole('navigation', {name: 'breadcrumb'}).locator('a[href="/new/2026-12-24"]')).toBeVisible();
});

test('a curator can follow the reviewed photograph and model from a contributor’s event', async ({page, request}) => {
  let filter;
  await page.route('**/api/v3/events?**', (r) => {
    filter = new URL(r.request().url()).searchParams.get('userId');
    return r.fulfill({
      json: {
        items: [
          {
            userId: '84',
            description: 'Revised photographic attribution',
            items: ['42'],
            pictures: ['731'],
            articles: [],
          },
        ],
      },
    });
  });
  await page.route('**/api/v3/users?**', (r) =>
    r.fulfill({json: {items: [{id: '84', name: 'Archive editor', identity: 'archivist'}]}}),
  );
  await page.route('**/api/v3/items/search', (r) =>
    r.request().postDataJSON().options.ids?.includes('42')
      ? r.fulfill({json: {items: [{id: '42', nameHtml: 'Delta Integrale'}]}})
      : r.fallback(),
  );
  await page.route('**/api/v3/pictures/search', (r) =>
    r.request().postDataJSON().options.ids?.includes('731')
      ? r.fulfill({json: {items: [{id: '731', nameHtml: 'Turin press photograph'}]}})
      : r.fallback(),
  );
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/log?user_id=84');
  const row = page.getByRole('row').filter({hasText: 'Revised photographic attribution'});
  await expect(row.getByRole('link', {name: 'Archive editor'})).toHaveAttribute('href', '/users/archivist');
  await expect(row.getByRole('link', {name: 'Delta Integrale'})).toHaveAttribute('href', '/moder/items/item/42');
  const photograph = row.getByRole('link', {name: 'Turin press photograph'});
  await expect(photograph).toHaveAttribute('href', '/moder/pictures/731');
  expect(filter).toBe('84');
  await photograph.click();
  await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
});

test('a curator opens photographs and specifications from factory products with different catalogue routes', async ({
  page,
  request,
}) => {
  const picture = {
    identity: 'tx7abc',
    nameText: 'Prototype on the test bench',
    thumbMedium: {src: '/favicons/favicon-32x32.png'},
  };
  await page.route('**/api/v3/items/search', (r) => {
    const {options} = r.request().postDataJSON();
    if (options.relatedGroupsOf !== '61') return r.fallback();
    return r.fulfill({
      json: {
        items: [
          {
            id: '301',
            itemTypeId: 'ITEM_TYPE_ENGINE',
            nameHtml: 'Experimental engine',
            route: [],
            canEditSpecs: true,
            acceptedPicturesCount: 5,
            previewPictures: {pictures: [{}, {picture}, {}]},
            engineVehicles: [
              {nameHtml: 'Competition prototype', route: []},
              {nameHtml: 'Lancia Delta', route: ['/lancia', 'delta']},
            ],
          },
          {
            id: '42',
            itemTypeId: 'ITEM_TYPE_VEHICLE',
            nameHtml: 'Lancia family',
            route: ['/lancia', 'delta'],
            hasChildSpecs: true,
          },
        ],
      },
    });
  });
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/factories/61');
  await page.getByRole('link', {name: 'Products', exact: true}).click();
  const engine = page.locator('app-catalogue-list-item').filter({hasText: 'Experimental engine'});
  await expect(engine.getByRole('link', {name: picture.nameText})).toHaveAttribute('href', '/picture/tx7abc');
  await expect(engine.getByText('Competition prototype')).toBeVisible();
  await expect(engine.getByRole('link', {name: 'Lancia Delta'})).toHaveAttribute('href', '/lancia/delta');
  await expect(engine.getByRole('link', {name: 'edit specs'})).toHaveAttribute(
    'href',
    '/cars/specifications-editor?item_id=301',
  );
  await expect(engine.getByRole('link', {name: 'all pictures'})).toHaveCount(0);
  const family = page.locator('app-catalogue-list-item').filter({hasText: 'Lancia family'});
  await family.getByRole('link', {name: 'specifications', exact: true}).click();
  await expect(page).toHaveURL(/\/lancia\/delta\/specifications$/u);
});
