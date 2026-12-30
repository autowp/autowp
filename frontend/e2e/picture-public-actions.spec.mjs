import {expect} from '@playwright/test';

import {test} from './browser.mjs';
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
  await page.goto('/picture/tx7abc');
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
      photo.status = status;
      return route.fulfill({json: {}});
    },
    'ui-moder',
  );
  for (const name of ['Accept', 'Revoke acceptance', 'Delete', 'Restore'])
    await detail.getByRole('button', {name, exact: true}).click();
  await expect(detail.getByRole('button', {name: 'Accept', exact: true})).toBeVisible();
  expect(seen).toEqual([
    'PICTURE_STATUS_ACCEPTED',
    'PICTURE_STATUS_INBOX',
    'PICTURE_STATUS_REMOVING',
    'PICTURE_STATUS_INBOX',
  ]);
});

test('the owner can credit a published photograph and share a link to the current picture', async ({page, request}) => {
  const detail = await openPhoto(
    page,
    request,
    {status: 'PICTURE_STATUS_ACCEPTED', takenDate: {year: 1988, month: 7, day: 9}},
    (route, photo) => {
      Object.assign(photo, route.request().postDataJSON());
      return route.fulfill({json: {}});
    },
  );
  await expect(detail.getByText(/Date taken:/)).toContainText('09.07.1988');
  await detail.getByLabel('Source URL').fill('https://example.test/credits');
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
  await page.goto('/lancia/delta/gallery/tx7abc');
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
  await page.goto('/lancia/delta/gallery/tx7abc');
  const area = page.locator('.carousel-item.active app-gallery-carousel-item-area .area');
  await expect(area).toBeVisible();
  const before = await area.boundingBox();
  await area.hover();
  await expect(page.getByRole('tooltip')).toContainText('Annotated Delta');
  await page.setViewportSize({width: 700, height: 560});
  await expect
    .poll(async () => (await area.boundingBox())?.width ?? Number.POSITIVE_INFINITY)
    .toBeLessThan(before.width);
  await area.hover();
  await expect(page.getByRole('tooltip')).toContainText('Annotated Delta');
});
