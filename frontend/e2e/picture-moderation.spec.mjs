import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

const image = {src: '/favicons/favicon-32x32.png', width: 1600, height: 900, filesize: 40000};

function inboxPicture(id) {
  return {
    id,
    identity: 'test-' + id,
    nameText: 'Test photo ' + id,
    nameHtml: 'Test photo ' + id,
    width: 1600,
    height: 900,
    image,
    thumbMedium: image,
    ownerId: '0',
    status: 'PICTURE_STATUS_INBOX',
    license: 'PICTURE_LICENSE_ALL_RIGHTS_RESERVED',
    sourceUrl: '',
    copyrights: '',
    specialName: '',
    ipAddress: '',
    authorSuggestions: [],
    pictureItems: {items: []},
    rights: {crop: true},
    path: [],
  };
}

test('a Keycloak moderator filters pictures, saves a crop and reopens it after reload', async ({page, request}) => {
  test.setTimeout(90000);
  const picture = inboxPicture('731');
  let crop = {left: 100, top: 50, width: 1000, height: 700};
  await page.route('**/api/v3/pictures/search', (route) => {
    const {statuses} = route.request().postDataJSON().options;
    return route.fulfill({json: {items: statuses?.includes('PICTURE_STATUS_INBOX') ? [picture] : [], paginator: null}});
  });
  await page.route('**/api/v3/pictures/lookup', (route) => {
    expect(route.request().postDataJSON().options.id).toBe(picture.id);
    return route.fulfill({
      json: {
        ...picture,
        image: {...image, cropLeft: crop.left, cropTop: crop.top, cropWidth: crop.width, cropHeight: crop.height},
      },
    });
  });
  await page.route('**/api/v3/pictures/731?**', (route) => {
    expect(route.request().method()).toBe('PATCH');
    const params = new URL(route.request().url()).searchParams;
    for (const [field, value] of Object.entries(crop)) expect(params.get('expectedCrop.' + field)).toBe(String(value));
    const patch = route.request().postDataJSON();
    expect(patch).toEqual({crop: {...crop, width: 800}});
    crop = patch.crop;
    return route.fulfill({json: {}});
  });

  await signIn(page, request, '/moder/pictures', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('.nav-pills').getByRole('link', {name: 'Inbox', exact: true}).click();
  await expect(page).toHaveURL(/status=inbox/);
  const card = page.locator('app-thumbnail').filter({hasText: picture.nameText});
  await card.getByRole('link', {name: 'Settings'}).click();
  await page.getByRole('link', {name: 'Crop area', exact: true}).click();
  const width = page.getByRole('spinbutton', {name: 'Width (px)'});
  await expect(width).toHaveValue('1000');
  await width.fill('800');
  await width.press('Tab');
  await page.getByRole('button', {name: 'Save changes'}).click();
  await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
  await page.reload();
  await page.getByRole('link', {name: 'Crop area', exact: true}).click();
  await expect(width).toHaveValue('800');
  await expect(page.getByRole('spinbutton', {name: 'Left (px)'})).toHaveValue('100');
});

test('a Keycloak user applies a batch licence only to pictures already uploaded', async ({page, request}) => {
  test.setTimeout(90000);
  let nextId = 700;
  await page.route('**/api/v3/items/42?**', (route) => route.fulfill({json: {id: '42', nameHtml: 'Delta'}}));
  await page.route('**/api/picture', (route) => route.fulfill({status: 201, json: {id: String(++nextId)}}));
  await page.route('**/api/v3/pictures/lookup', (route) =>
    route.fulfill({json: inboxPicture(route.request().postDataJSON().options.id)}),
  );
  const updated = [];
  const firstUpdate = Promise.withResolvers();
  await page.route(/\/api\/v3\/pictures\/70[123]$/u, async (route) => {
    expect(route.request().method()).toBe('PATCH');
    expect(route.request().postDataJSON()).toEqual({
      license: 'PICTURE_LICENSE_CC0',
      sourceUrl: 'https://example.test/source',
    });
    updated.push(new URL(route.request().url()).pathname.split('/').pop());
    if (updated.length === 1) await firstUpdate.promise;
    await route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.goto('/upload?item_id=42');
  const upload = async (...names) => {
    await page
      .getByLabel('Image file')
      .setInputFiles(names.map((name) => ({name, mimeType: 'image/png', buffer: Buffer.from('local upload fixture')})));
    await page.getByRole('button', {name: 'send', exact: true}).click();
  };
  await upload('one.png', 'two.png');
  const grid = page.locator('app-inbox-pictures-grid');
  await expect(grid.locator('app-license-badge')).toHaveCount(2);
  await grid.getByLabel('Set licence on every photo:').selectOption('PICTURE_LICENSE_CC0');
  await grid.getByLabel('Source URL').fill('https://example.test/source');
  const apply = grid.getByRole('button', {name: 'Apply to all'}).last();
  try {
    await apply.click();
    await expect.poll(() => updated.length).toBe(1);
    await upload('later.png');
    await expect(grid.locator('app-license-badge')).toHaveCount(3);
  } finally {
    firstUpdate.resolve();
  }
  await expect(apply).toBeEnabled();
  expect(updated).toEqual(['701', '702']);
  await expect(grid.locator('app-license-badge').nth(2)).toContainText('All rights reserved', {ignoreCase: true});
});
