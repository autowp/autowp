import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {image, inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

async function openInbox(page, request, photos) {
  await page.route('**/api/v3/pictures/search', (route) => {
    expect(route.request().postDataJSON().options.ownerId).toBe('41');
    return route.fulfill({json: {items: photos}});
  });
  await signIn(page, request, '/account/inbox-pictures');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  return page.locator('app-inbox-pictures-grid');
}

test('undoing a suggested author keeps the explicitly selected attribution', async ({page, request}) => {
  const suggestions = [{itemId: '85', item: {nameHtml: 'Ada Photographer'}}];
  const photos = ['701', '702'].map((id) => ({...inboxPicture(id), authorSuggestions: suggestions}));
  const linked = new Set();
  await page.route(/\/api\/v3\/pictures\/(701|702)\/items(?:\/PICTURE_ITEM_AUTHOR\/85)?$/u, (route) => {
    const id = new URL(route.request().url()).pathname.split('/')[4];
    if (route.request().method() === 'DELETE') linked.delete(id);
    else {
      expect(route.request().postDataJSON()).toMatchObject({type: 'PICTURE_ITEM_AUTHOR', itemId: '85'});
      linked.add(id);
    }
    return route.fulfill({json: {}});
  });
  const grid = await openInbox(page, request, photos);
  await grid.getByRole('button', {name: 'Ada Photographer'}).first().click();
  await expect(grid.getByText(/applied to 1 more photos/)).toBeVisible();
  expect([...linked].sort()).toEqual(['701', '702']);
  await grid.getByRole('button', {name: 'Undo'}).click();
  await expect(grid.getByRole('button', {name: 'Ada Photographer'})).toHaveCount(1);
  expect([...linked]).toEqual(['701']);
});

test('a dragged upload crop can be adjusted with the keyboard before saving', async ({page, request}) => {
  const picture = {
    ...inboxPicture('701'),
    image: {...image, cropLeft: 100, cropTop: 50, cropWidth: 1000, cropHeight: 700},
    imageGalleryFull: image,
  };
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  let saved;
  await page.route('**/api/v3/pictures/701?**', (route) => {
    expect(new URL(route.request().url()).searchParams.get('expectedCrop.left')).toBe('100');
    saved = route.request().postDataJSON().crop;
    Object.assign(picture.image, {
      cropLeft: saved.left,
      cropTop: saved.top,
      cropWidth: saved.width,
      cropHeight: saved.height,
    });
    return route.fulfill({json: {}});
  });
  const grid = await openInbox(page, request, [picture]);
  await grid
    .locator('button')
    .filter({has: page.locator('.bi-crop')})
    .click();
  const dialog = page.getByRole('dialog');
  const handle = dialog.locator('.jcrop-handle.ord-se');
  await handle.scrollIntoViewIfNeeded();
  const bounds = await handle.boundingBox();
  const x = bounds.x + bounds.width / 2,
    y = bounds.y + bounds.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x - 30, y - 20, {steps: 5});
  await page.mouse.up();
  const width = dialog.getByRole('spinbutton', {name: 'Width (px)'});
  await expect.poll(async () => Number(await width.inputValue())).toBeLessThan(1000);
  await width.fill('650');
  await width.press('Tab');
  await dialog.getByRole('button', {name: 'Save changes'}).click();
  await expect(dialog).toHaveCount(0);
  expect(saved).toMatchObject({left: 100, top: 50, width: 650});
  await expect(grid.locator('button').filter({has: page.locator('.bi-crop')})).toContainText('650');
});
