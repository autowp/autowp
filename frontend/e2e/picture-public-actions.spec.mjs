import {expect} from '@playwright/test';

import {gotoPage, reloadPage, test} from './browser.mjs';
import {image, inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

async function openPhoto(page, request, initial, patch, username) {
  await page.route('**/api/v3/pictures/701/views', (route) => route.fulfill({json: {}}));
  await page.route('**/api/v3/picture-items/search', (route) => route.fulfill({json: {items: []}}));
  const photo = {...inboxPicture('701'), identity: 'tx7abc', previewLarge: image, ownerId: '41', ...initial};
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: photo}));
  await page.route('**/api/v3/pictures/701*', (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    return patch(route, photo);
  });
  await page.route('**/subscription', (route) => route.fulfill({json: {}}));
  await signIn(page, request, '/account/email', username);
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/picture/tx7abc');
  return page.locator('app-picture');
}

test('moderation on the public photograph can undo publication and restore a queued photo', async ({page, request}) => {
  const seen = [];
  const detail = await openPhoto(
    page,
    request,
    {rights: {accept: true, unaccept: true, delete: true, restore: true}},
    (route, photo) => {
      const {status} = route.request().postDataJSON();
      seen.push(status);
      if (seen.length === 1) return route.fulfill({status: 503, json: {}});
      photo.status = status;
      return route.fulfill({json: {}});
    },
    'ui-moder',
  );
  await detail.getByRole('button', {name: 'Accept', exact: true}).click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  for (const name of ['Accept', 'Revoke acceptance', 'Delete', 'Restore'])
    await detail.getByRole('button', {name, exact: true}).click();
  await expect(detail.getByRole('button', {name: 'Accept', exact: true})).toBeVisible();
  expect(seen).toEqual([
    'PICTURE_STATUS_ACCEPTED',
    'PICTURE_STATUS_ACCEPTED',
    'PICTURE_STATUS_INBOX',
    'PICTURE_STATUS_REMOVING',
    'PICTURE_STATUS_INBOX',
  ]);
});

test('the owner can credit a published photograph and share a link to the current picture', async ({page, request}) => {
  let saves = 0;
  const detail = await openPhoto(
    page,
    request,
    {status: 'PICTURE_STATUS_ACCEPTED', takenDate: {year: 1988, month: 7, day: 9}},
    (route, photo) => {
      if (++saves === 1) return route.fulfill({status: 503, json: {}});
      Object.assign(photo, route.request().postDataJSON());
      return route.fulfill({json: {}});
    },
  );
  await expect(detail.getByText(/Date taken:/)).toContainText('09.07.1988');
  await detail.getByLabel('Source URL').fill('https://example.test/credits');
  await detail.getByRole('button', {name: 'Save', exact: true}).click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(detail.getByLabel('Source URL')).toHaveValue('https://example.test/credits');
  await detail.getByRole('button', {name: 'Save', exact: true}).click();
  await expect(detail.getByRole('link', {name: 'Source', exact: true})).toHaveAttribute(
    'href',
    'https://example.test/credits',
  );
  await detail.getByRole('button', {name: 'Share …'}).click();
  const link = detail.getByRole('link', {name: 'Telegram', exact: true});
  const url = new URL(await link.getAttribute('href'));
  expect(url.searchParams.get('url')).toContain('/picture/tx7abc');
  await detail.getByRole('button', {name: 'Share …'}).click();
  await expect(link).toHaveCount(0);
});

test('a gallery can retry the next page without skipping the last visible slide', async ({page, request}) => {
  const shot = (i) => ({
    ...inboxPicture(String(700 + i)),
    identity: i === 10 ? 'tx7abc' : 'test' + i,
    nameHtml: 'Prototype ' + i,
    imageGallery: image,
    imageGalleryFull: image,
  });
  let attempts = 0;
  await page.route('**/api/v3/pictures/gallery', (route) => {
    const params = route.request().postDataJSON();
    if (params.request.page === 2 && ++attempts === 1)
      return route.fulfill({status: 503, json: {message: 'Next photographs unavailable'}});
    const second = params.request.page === 2 || params.pictureIdentity === 'test11';
    return route.fulfill({
      json: {
        count: 11,
        page: second ? 2 : 1,
        status: 'PICTURE_STATUS_ACCEPTED',
        items: second ? [shot(11)] : Array.from({length: 10}, (_, i) => shot(i + 1)),
      },
    });
  });
  await page.route('**/subscription', (route) => route.fulfill({json: {}}));
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/lancia/delta/gallery/tx7abc');
  const current = page.locator('.carousel-item.active');
  await expect(current).toContainText('Prototype 10');
  const next = page.getByRole('button', {name: 'Next', exact: true});
  await next.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(current).toContainText('Prototype 10');
  await next.click();
  await expect(current).toContainText('Prototype 11');
  await expect(page).toHaveURL(/\/test11$/);
  await page.keyboard.press('ArrowLeft');
  await expect(current).toContainText('Prototype 10');
});

test('a gallery annotation stays attached to the named car when the viewer is resized', async ({page, request}) => {
  const picture = {
    ...inboxPicture('701'),
    identity: 'tx7abc',
    image: {...image, cropLeft: 0, cropTop: 0, cropWidth: 1600, cropHeight: 900},
    imageGallery: image,
    imageGalleryFull: image,
    pictureItems: {
      items: [
        {itemId: '42', item: {nameHtml: 'Annotated Delta'}, crop: {left: 400, top: 200, width: 600, height: 350}},
      ],
    },
  };
  await page.route('**/api/v3/pictures/gallery', (route) =>
    route.fulfill({json: {items: [picture], count: 1, page: 1, pages: 1, status: 'PICTURE_STATUS_ACCEPTED'}}),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/lancia/delta/gallery/tx7abc');
  const area = page.locator('.carousel-item.active app-gallery-carousel-item-area .area');
  await expect(area).toBeVisible();
  let initialWidth;
  await expect(async () => {
    initialWidth = (await area.boundingBox())?.width ?? 0;
    expect(initialWidth).toBeGreaterThan(0);
  }).toPass({timeout: 5000});
  await area.hover();
  await expect(page.getByRole('tooltip')).toContainText('Annotated Delta');
  await page.setViewportSize({width: 700, height: 560});
  await expect
    .poll(async () => (await area.boundingBox())?.width ?? Number.POSITIVE_INFINITY)
    .toBeLessThan(initialWidth);
  await area.hover();
  await expect(page.getByRole('tooltip')).toContainText('Annotated Delta');
});

test('the public photo opens its original in another tab and explains the owner licence choices', async ({
  page,
  request,
}) => {
  const detail = await openPhoto(
    page,
    request,
    {status: 'PICTURE_STATUS_ACCEPTED', license: 'PICTURE_LICENSE_UNKNOWN'},
    (r) => r.fulfill({json: {}}),
  );
  await expect(detail.getByRole('heading', {name: 'Test photo 701'})).toBeVisible();
  await expect(detail.getByTitle('What do these mean?')).toBeVisible();
  const open = detail.getByRole('button', {name: 'Open gallery'});
  const [original] = await Promise.all([page.waitForEvent('popup'), open.click({modifiers: ['Control']})]);
  await expect(original).toHaveURL(/favicon-32x32\.png$/);
  await original.close();
  await detail.getByTitle('What do these mean?').click();
  await expect(page.getByRole('dialog')).toContainText(/Creative Commons/i);
});

test('photo moderation lists its most specific vehicle first and shows the brand only once', async ({
  page,
  request,
}) => {
  const detail = await openPhoto(
    page,
    request,
    {status: 'PICTURE_STATUS_ACCEPTED'},
    (r) => r.fulfill({json: {}}),
    'ui-curator',
  );
  const brand = {id: '41', nameHtml: 'Lancia', itemTypeId: 'ITEM_TYPE_BRAND', route: ['/lancia']};
  const items = [
    brand,
    {id: '42', nameHtml: 'Delta family', itemTypeId: 'ITEM_TYPE_VEHICLE', route: ['/lancia', 'delta']},
    {id: '43', nameHtml: 'Delta Integrale', itemTypeId: 'ITEM_TYPE_VEHICLE', route: ['/lancia', 'delta', 'integrale']},
  ];
  await page.route('**/api/v3/picture-items/search', (r) =>
    r.fulfill({json: {items: items.map((item) => ({item, itemId: item.id, type: 'PICTURE_ITEM_CONTENT'}))}}),
  );
  await page.route('**/api/v3/items/search', (r) =>
    r.fulfill({json: {items: r.request().postDataJSON().options?.typeId === 'ITEM_TYPE_BRAND' ? [brand] : []}}),
  );
  await reloadPage(page);
  await expect(detail.getByRole('link', {name: /^Edit item /})).toHaveText([
    'Edit item Delta Integrale',
    'Edit item Delta family',
    'Edit item Lancia',
  ]);
});

test('gallery retries a failed opening and selects the latest requested slide on a slow page', async ({
  page,
  request,
}) => {
  const shot = (i) => ({
    ...inboxPicture(String(700 + i)),
    identity: i === 1 ? 'tx7abc' : 'slide' + i,
    nameHtml: 'Gallery slide ' + i,
    imageGallery: image,
    imageGalleryFull: image,
  });
  let first = true;
  let pageRequests = 0;
  let release;
  const gate = new Promise((resolve) => {
    release = resolve;
  });
  await page.route('**/api/v3/pictures/gallery', async (route) => {
    const {request: query} = route.request().postDataJSON();
    if (first) {
      first = false;
      return route.fulfill({status: 503, json: {message: 'Gallery temporarily unavailable'}});
    }
    const second = query.page === 2;
    if (second) {
      pageRequests++;
      await gate;
    }
    return route.fulfill({
      json: {
        count: 15,
        page: second ? 2 : 1,
        status: 'PICTURE_STATUS_ACCEPTED',
        items: Array.from({length: second ? 5 : 10}, (_, i) => shot((second ? 11 : 1) + i)),
      },
    });
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/lancia/delta/gallery/tx7abc');
  const gallery = page.locator('app-gallery');
  await gallery.getByRole('button', {name: 'Refresh'}).click();
  await expect(gallery.locator('.carousel-item.active')).toContainText('Gallery slide 1');
  try {
    await gallery.getByRole('button', {name: '11 of 15', exact: true}).click();
    await expect.poll(() => pageRequests).toBe(1);
    await gallery.getByRole('button', {name: '13 of 15', exact: true}).click();
  } finally {
    release();
  }
  await expect(gallery.locator('.carousel-item.active')).toContainText('Gallery slide 13');
  await expect(page).toHaveURL(/\/slide13$/);
  expect(pageRequests).toBe(1);
});

test('a failed photo vote or subscription can be retried without losing the open picture', async ({page, request}) => {
  const detail = await openPhoto(
    page,
    request,
    {status: 'PICTURE_STATUS_ACCEPTED', votes: {positive: 0, negative: 0, value: 0}},
    (r) => r.fulfill({json: {}}),
  );
  let subscriptions = 0,
    votes = 0;
  await page.route('**/api/v3/pictures/701/votes/me', (r) =>
    ++votes === 1 ? r.fulfill({status: 503, json: {}}) : r.fulfill({json: {positive: 1, negative: 0, value: 1}}),
  );
  await page.route('**/subscription', (r) =>
    ++subscriptions === 1 ? r.fulfill({status: 503, json: {}}) : r.fulfill({json: {}}),
  );
  const like = detail.locator('button').filter({has: page.locator('.vote-up')});
  await like.click();
  await expect(page.getByRole('alert').filter({hasText: '503'}).first()).toBeVisible();
  await like.click();
  await expect(like).toHaveText('1');
  const subscribe = detail.locator('button').filter({has: page.locator('.bi-envelope-open')});
  await subscribe.click();
  await expect.poll(() => subscriptions).toBe(1);
  await subscribe.click();
  await expect(detail.locator('button .bi-envelope')).toBeVisible();
  expect(votes).toBe(2);
});

test('a guest leaving the gallery cannot open a picture that has returned to the moderation inbox', async ({page}) => {
  await page.route('**/api/v3/pictures/lookup', (route) =>
    route.fulfill({json: {...inboxPicture('701'), identity: 'tx7abc'}}),
  );
  await gotoPage(page, '/lancia/delta/gallery/tx7abc');
  await page.locator('.carousel-item.active').getByRole('link', {name: 'Details'}).click();
  await expect(page.getByRole('heading', {name: 'Page not found'})).toBeVisible();
  await expect(page.getByRole('heading', {name: 'Test photo 701'})).toHaveCount(0);
});

test('retrying a gallery whose selected photo was removed shows the not-found page', async ({page}) => {
  let reads = 0;
  await page.route('**/api/v3/pictures/gallery', (route) => {
    reads++;
    if (reads === 1) return route.fulfill({status: 503, json: {message: 'Gallery temporarily offline'}});
    return route.fulfill({json: {count: 1, page: 1, items: [{...inboxPicture('702'), identity: 'tx7abd'}]}});
  });
  await gotoPage(page, '/lancia/delta/pictures/tx7abc');
  await page.getByRole('button', {name: 'Open gallery'}).click();
  await expect(page.getByRole('alert')).toContainText('Gallery temporarily offline');
  await page.getByRole('button', {name: 'Refresh'}).click();
  await expect(page.getByRole('heading', {name: 'Page not found'})).toBeVisible();
  expect(reads).toBe(2);
});

test('a photographer sees who reviewed the photo and finds its exact location on the map', async ({page, request}) => {
  const users = [
    ['83', 'nora', 'Nora'],
    ['84', 'ada', 'Ada'],
  ].map(([id, identity, name]) => ({id, identity, name, route: ['/users', identity]}));
  await page.route('**/api/v3/users?**', (route) => {
    const ids = new URL(route.request().url()).searchParams.getAll('id');
    return route.fulfill({json: {items: users.filter((user) => ids.includes(user.id))}});
  });
  const detail = await openPhoto(
    page,
    request,
    {
      point: {latitude: 0, longitude: 25.5},
      pictureModerVotes: {
        items: [
          {userId: '83', vote: true, reason: 'Original archive scan'},
          {userId: '84', vote: false, reason: 'Check the attribution'},
        ],
      },
    },
    (route) => route.fulfill({json: {}}),
  );
  await expect(detail.getByRole('link', {name: 'Coordinates'})).toHaveAttribute(
    'href',
    'https://www.openstreetmap.org/?mlat=0&mlon=25.5#map=6/0/25.5',
  );
  for (const [reason, identity, name] of [
    ['Original archive scan', 'nora', 'Nora'],
    ['Check the attribution', 'ada', 'Ada'],
  ]) {
    const vote = detail.getByRole('listitem').filter({hasText: reason});
    await expect(vote.getByRole('link', {name, exact: true})).toHaveAttribute('href', '/users/' + identity);
  }
});

test('the gallery keeps portrait annotations aligned when only the full picture is available', async ({
  page,
  request,
}) => {
  const portrait = {...image, width: 600, height: 900};
  const picture = {
    ...inboxPicture('701'),
    identity: 'tx7abc',
    image: portrait,
    imageGalleryFull: portrait,
    pictureItems: {
      items: [
        {itemId: '42', item: {nameHtml: 'Touring prototype'}, crop: {left: 60, top: 90, width: 180, height: 270}},
      ],
    },
  };
  await page.route('**/api/v3/pictures/gallery', (r) =>
    r.fulfill({json: {items: [picture], count: 1, page: 1, pages: 1, status: 'PICTURE_STATUS_ACCEPTED'}}),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/lancia/delta/gallery/tx7abc');
  const slide = page.locator('.carousel-item.active');
  const full = slide.locator('img.full');
  const area = slide.locator('.area');
  await expect(full).toBeVisible();
  await expect(slide.getByRole('button', {name: 'Show full image'})).toHaveCount(0);
  for (const size of [
    {width: 1100, height: 850},
    {width: 480, height: 700},
  ]) {
    await page.setViewportSize(size);
    await expect(async () => {
      const frame = await full.boundingBox();
      const box = await area.boundingBox();
      expect(Math.abs(box.x - frame.x - frame.width * 0.1)).toBeLessThan(2);
      expect(Math.abs(box.y - frame.y - frame.height * 0.1)).toBeLessThan(2);
      expect(Math.abs(box.width - frame.width * 0.3)).toBeLessThan(2);
      expect(Math.abs(box.height - frame.height * 0.3)).toBeLessThan(2);
    }).toPass({timeout: 5000});
  }
  await area.hover();
  await expect(page.getByRole('tooltip')).toContainText('Touring prototype');
});
