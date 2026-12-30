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

test('a row licence requires its source and keeps both fields available after a failed save', async ({
  page,
  request,
}) => {
  let writes = 0;
  await page.route('**/api/v3/pictures/701', (route) => {
    writes++;
    expect(route.request().postDataJSON()).toEqual({
      license: 'PICTURE_LICENSE_CC_BY',
      sourceUrl: 'https://example.test/credits',
    });
    return writes === 1 ? route.fulfill({status: 503, json: {message: 'Try again'}}) : route.fulfill({json: {}});
  });
  const grid = await openInbox(page, request, [inboxPicture('701')]);
  await grid.getByRole('button', {name: 'change', exact: true}).click();
  await grid.getByRole('combobox', {name: 'Licence', exact: true}).selectOption('PICTURE_LICENSE_CC_BY');
  await grid.getByRole('button', {name: 'What do these mean?'}).last().click();
  const help = page.getByRole('dialog');
  await expect(help.getByRole('heading', {name: 'Picture licences'})).toBeVisible();
  await help.getByRole('button', {name: 'Close', exact: true}).first().click();
  const save = grid.getByRole('button', {name: 'save', exact: true});
  await expect(save).toBeDisabled();
  await grid.getByLabel('Source URL').fill('https://example.test/credits');
  await save.click();
  await expect(page.getByRole('alert')).toContainText('503');
  await expect(save).toBeEnabled();
  await save.click();
  await expect(grid.getByRole('link', {name: 'Source'})).toHaveAttribute('href', 'https://example.test/credits');
  await expect(save).toHaveCount(0);
});

test('batch author assignment fills uncredited photos and leaves an individually assigned author intact', async ({
  page,
  request,
}) => {
  const authors = new Map();
  await page.route('**/api/v3/items/search', (route) => {
    const term = route.request().postDataJSON().options.name;
    const name = term.includes('Nora') ? 'Nora Jones' : 'Ada Rossi';
    return route.fulfill({
      json: {items: [{id: name.startsWith('Nora') ? '82' : '81', nameText: name, nameHtml: name}]},
    });
  });
  await page.route(/\/api\/v3\/pictures\/(701|702)\/items$/u, (route) => {
    const id = new URL(route.request().url()).pathname.split('/')[4];
    authors.set(id, route.request().postDataJSON().itemId);
    return route.fulfill({json: {}});
  });
  const grid = await openInbox(page, request, ['701', '702'].map(inboxPicture));
  const first = grid
    .locator('.row > div')
    .filter({has: grid.page().getByRole('link', {name: 'Test photo 701', exact: true})});
  await first.getByRole('button', {name: 'set', exact: true}).click();
  await first.getByRole('combobox', {name: 'Person'}).fill('Nora');
  await grid.getByRole('option', {name: 'Nora Jones'}).click();
  await expect.poll(() => authors.size).toBe(1);
  const [individual] = authors.keys();
  expect(authors.get(individual)).toBe('82');
  await grid.getByLabel('Person').fill('Ada');
  await grid.getByRole('option', {name: 'Ada Rossi'}).click();
  await grid.getByRole('button', {name: 'Apply to all'}).first().click();
  await expect
    .poll(() => Object.fromEntries(authors))
    .toEqual({[individual]: '82', [individual === '701' ? '702' : '701']: '81'});
  await grid.getByRole('button', {name: 'Change', exact: true}).first().click();
  await expect(grid.getByLabel('Person')).toBeVisible();
  await expect(grid.getByText('Ada Rossi', {exact: true})).toBeVisible();
});

test('drawing a new crop backwards and moving it keeps its dimensions, and Select all restores the full frame', async ({
  page,
  request,
}) => {
  const picture = {
    ...inboxPicture('701'),
    image: {...image, cropLeft: 100, cropTop: 50, cropWidth: 250, cropHeight: 150},
    imageGalleryFull: image,
  };
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  const grid = await openInbox(page, request, [picture]);
  await grid
    .locator('button')
    .filter({has: page.locator('.bi-crop')})
    .click();
  const dialog = page.getByRole('dialog');
  const holder = dialog.locator('.jcrop-holder');
  await expect(holder).toBeVisible();
  const bounds = await holder.boundingBox();
  const point = (x, y) => [bounds.x + bounds.width * x, bounds.y + bounds.height * y];
  await page.mouse.move(...point(0.85, 0.85));
  await page.mouse.down();
  await page.mouse.move(...point(0.45, 0.45), {steps: 6});
  await page.mouse.up();
  const width = dialog.getByRole('spinbutton', {name: 'Width (px)'});
  const oldWidth = await width.inputValue();
  expect(Number(oldWidth)).toBeGreaterThan(300);
  const left = dialog.getByRole('spinbutton', {name: 'Left (px)'});
  const oldLeft = Number(await left.inputValue());
  await page.mouse.move(...point(0.6, 0.6));
  await page.mouse.down();
  await page.mouse.move(...point(0.42, 0.42), {steps: 4});
  await page.mouse.up();
  await expect.poll(async () => Number(await left.inputValue())).toBeLessThan(oldLeft);
  await expect(width).toHaveValue(oldWidth);
  await dialog.getByRole('button', {name: 'Select all'}).click();
  await expect(left).toHaveValue('0');
  await expect(width).toHaveValue('1600');
});

test('cancelling a touch drag restores the previous crop before saving', async ({page, request}) => {
  const picture = {
    ...inboxPicture('701'),
    image: {...image, cropLeft: 200, cropTop: 100, cropWidth: 700, cropHeight: 400},
    imageGalleryFull: image,
  };
  await page.route('**/api/v3/pictures/lookup', (r) => r.fulfill({json: picture}));
  const touch = await page.context().newCDPSession(page);
  await touch.send('Emulation.setTouchEmulationEnabled', {enabled: true});
  const grid = await openInbox(page, request, [picture]);
  await grid
    .locator('button')
    .filter({has: page.locator('.bi-crop')})
    .click();
  const dialog = page.getByRole('dialog');
  const left = dialog.getByRole('spinbutton', {name: 'Left (px)'});
  await expect(dialog.getByRole('button', {name: 'Save changes'})).toBeEnabled();
  await expect(left).toHaveValue('200');
  const tracker = dialog.locator('.jcrop-selection-tracker');
  await tracker.scrollIntoViewIfNeeded();
  const bounds = await tracker.boundingBox();
  const x = bounds.x + bounds.width / 2;
  const y = bounds.y + bounds.height / 2;
  await touch.send('Input.dispatchTouchEvent', {type: 'touchStart', touchPoints: [{x, y}]});
  await touch.send('Input.dispatchTouchEvent', {type: 'touchMove', touchPoints: [{x: x + 40, y: y + 20}]});
  await expect.poll(async () => (await tracker.boundingBox()).x).toBeGreaterThan(bounds.x + 10);
  await touch.send('Input.dispatchTouchEvent', {type: 'touchCancel', touchPoints: []});
  await expect.poll(async () => (await tracker.boundingBox()).x).toBeCloseTo(bounds.x, 0);
  await expect(left).toHaveValue('200');
  await touch.detach();
  await dialog.getByRole('button', {name: 'Select all'}).click();
  await expect(left).toHaveValue('0');
});

test('crop controls recover after an image failure and resizing an edge preserves the opposite edge', async ({
  page,
  request,
}) => {
  const picture = {
    ...inboxPicture('701'),
    image: {...image, cropLeft: 100, cropTop: 50, cropWidth: 700, cropHeight: 400},
    imageGalleryFull: {...image, src: '/ui-crop-source.png'},
  };
  let available = false;
  await page.route('**/ui-crop-source.png*', async (route) => {
    if (!available) return route.fulfill({status: 503, body: ''});
    const response = await page.request.get('http://127.0.0.1:8080/favicons/favicon-32x32.png');
    try {
      return await route.fulfill({response});
    } finally {
      await response.dispose();
    }
  });
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  const grid = await openInbox(page, request, [picture]);
  await grid
    .locator('button')
    .filter({has: page.locator('.bi-crop')})
    .click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('button', {name: 'Save changes'})).toBeDisabled();
  await expect(dialog.getByRole('alert')).toContainText('Unable to load image');
  available = true;
  await dialog.getByRole('button', {name: 'Refresh'}).click();
  await expect(dialog.getByRole('button', {name: 'Save changes'})).toBeEnabled();
  const left = dialog.getByRole('spinbutton', {name: 'Left (px)'});
  const top = dialog.getByRole('spinbutton', {name: 'Top (px)'});
  const width = dialog.getByRole('spinbutton', {name: 'Width (px)'});
  const height = dialog.getByRole('spinbutton', {name: 'Height (px)'});
  for (const [direction, dx, dy] of [
    ['e', -30, 10],
    ['s', 10, -20],
  ]) {
    const handle = dialog.locator('.jcrop-handle.ord-' + direction);
    await handle.hover();
    const box = await handle.boundingBox();
    const x = box.x + box.width / 2,
      y = box.y + box.height / 2;
    await page.mouse.down();
    await page.mouse.move(x + dx, y + dy, {steps: 4});
    await page.mouse.up();
    await expect(left).toHaveValue('100');
    await expect(top).toHaveValue('50');
  }
  expect(Number(await width.inputValue())).toBeLessThan(700);
  expect(Number(await height.inputValue())).toBeLessThan(400);
});

test('dismissing an author suggestion notice keeps both credits and a failed removal can be retried', async ({
  page,
  request,
}) => {
  const author = 'Ada Photographer';
  const pictures = ['701', '702'].map((id) => ({
    ...inboxPicture(id),
    authorSuggestions: [{itemId: '85', item: {nameHtml: author}}],
  }));
  let additions = 0,
    removals = 0;
  await page.route(/\/api\/v3\/pictures\/(701|702)\/items(?:\/PICTURE_ITEM_AUTHOR\/85)?$/u, (route) => {
    if (route.request().method() === 'POST') {
      if (++additions === 1) return route.fulfill({status: 503, json: {}});
      return route.fulfill({json: {}});
    }
    expect(route.request().method()).toBe('DELETE');
    if (++removals === 1) return route.fulfill({status: 502, json: {}});
    return route.fulfill({status: 404, json: {code: 5}});
  });
  const grid = await openInbox(page, request, pictures);
  const suggest = grid.getByRole('button', {name: author, exact: true});
  await suggest.first().click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(suggest).toHaveCount(2);
  await suggest.first().click();
  const notice = grid.locator('.alert').filter({hasText: 'applied to 1 more photos'});
  await notice.getByRole('button', {name: 'Close'}).click();
  const remove = grid.getByRole('button', {name: 'remove', exact: true});
  await expect(remove).toHaveCount(2);
  await remove.first().click();
  await expect(page.getByRole('alert').filter({hasText: '502'})).toBeVisible();
  await expect(remove).toHaveCount(2);
  await remove.first().click();
  await expect(remove).toHaveCount(1);
  await expect(suggest).toHaveCount(1);
});

test('saving the full frame leaves a new upload intact and a conflicting crop reloads the winning frame', async ({
  page,
  request,
}) => {
  const picture = {...inboxPicture('701'), image: {...image}, imageGalleryFull: image};
  let writes = 0;
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/701?**', (route) => {
    writes++;
    expect(route.request().postDataJSON().crop.width).toBe(800);
    Object.assign(picture.image, {cropLeft: 20, cropTop: 10, cropWidth: 600, cropHeight: 400});
    return route.fulfill({status: 409, json: {code: 10, message: 'Crop changed'}});
  });
  const grid = await openInbox(page, request, [picture]);
  const crop = grid.locator('button').filter({has: page.locator('.bi-crop')});
  const dialog = page.getByRole('dialog');
  const width = dialog.getByRole('spinbutton', {name: 'Width (px)'});
  const save = dialog.getByRole('button', {name: 'Save changes'});
  await crop.click();
  await expect(width).toHaveValue('1600');
  await save.click();
  await expect(dialog).toHaveCount(0);
  expect(writes).toBe(0);
  await crop.click();
  await expect(save).toBeEnabled();
  await width.fill('800');
  await width.press('Tab');
  await save.click();
  await expect(width).toHaveValue('600');
  await save.click();
  await expect(dialog).toHaveCount(0);
  expect(writes).toBe(1);
});

test('restoring the full frame removes the crop dimensions from the uploaded photograph', async ({page, request}) => {
  const picture = {
    ...inboxPicture('701'),
    image: {...image, cropLeft: 100, cropTop: 50, cropWidth: 700, cropHeight: 400},
    imageGalleryFull: image,
  };
  await page.route('**/api/v3/pictures/lookup', (r) => r.fulfill({json: picture}));
  let saved;
  await page.route('**/api/v3/pictures/701?**', (r) => {
    saved = r.request().postDataJSON().crop;
    Object.assign(picture.image, {cropLeft: 0, cropTop: 0, cropWidth: 0, cropHeight: 0});
    return r.fulfill({json: {}});
  });
  const grid = await openInbox(page, request, [picture]);
  const crop = grid.locator('button').filter({has: page.locator('.bi-crop')});
  await crop.click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', {name: 'Select all'}).click();
  await dialog.getByRole('button', {name: 'Save changes'}).click();
  await expect(dialog).toHaveCount(0);
  expect(saved).toEqual({left: 0, top: 0, width: 1600, height: 900});
  await expect(crop).not.toContainText('700');
  await crop.click();
  await expect(dialog.getByRole('spinbutton', {name: 'Width (px)'})).toHaveValue('1600');
  await expect(dialog.getByRole('spinbutton', {name: 'Height (px)'})).toHaveValue('900');
});

test('a photographer applies a common licence and then saves the individual source of one photo', async ({
  page,
  request,
}) => {
  const photos = ['701', '702'].map(inboxPicture);
  const patches = [];
  await page.route(/\/api\/v3\/pictures\/(701|702)$/u, (r) => {
    const id = r.request().url().split('/').at(-1);
    const patch = r.request().postDataJSON();
    patches.push({id, ...patch});
    Object.assign(
      photos.find((p) => p.id === id),
      patch,
    );
    return r.fulfill({json: {}});
  });
  const grid = await openInbox(page, request, photos);
  const row = grid.locator('.row > div').filter({has: page.getByRole('link', {name: 'Test photo 701', exact: true})});
  await row.getByRole('button', {name: 'change', exact: true}).click();
  const source = row.getByLabel('Source URL');
  await source.fill('https://archive.example/individual');
  await grid.getByLabel('Set licence on every photo:').selectOption('PICTURE_LICENSE_CC_BY');
  const batch = grid
    .locator('.d-flex')
    .filter({has: page.locator('#inbox-batch-license')})
    .first();
  await batch.getByLabel('Source URL').fill('https://archive.example/collection');
  await batch.getByRole('button', {name: 'Apply to all'}).click();
  await expect.poll(() => patches.length).toBe(2);
  await expect(source).toHaveValue('https://archive.example/individual');
  await row.getByRole('button', {name: 'save', exact: true}).click();
  await expect(row.getByRole('link', {name: 'Source'})).toHaveAttribute('href', 'https://archive.example/individual');
  expect(patches.at(-1)).toEqual({id: '701', sourceUrl: 'https://archive.example/individual'});
  await expect(grid.locator('a[href="https://archive.example/collection"]')).toHaveCount(1);
});

test('a photographer aligns an existing crop to opposite image corners without resizing it', async ({
  page,
  request,
}) => {
  const picture = {
    ...inboxPicture('701'),
    image: {...image, cropLeft: 300, cropTop: 200, cropWidth: 600, cropHeight: 400},
    imageGalleryFull: image,
  };
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  let saved;
  await page.route('**/api/v3/pictures/701?**', (route) => {
    saved = route.request().postDataJSON().crop;
    return route.fulfill({json: {}});
  });
  const grid = await openInbox(page, request, [picture]);
  await grid
    .locator('button')
    .filter({has: page.locator('.bi-crop')})
    .click();
  const dialog = page.getByRole('dialog');
  const selection = dialog.locator('.jcrop-selection-tracker');
  const holder = dialog.locator('.jcrop-holder');
  await expect(dialog.getByRole('button', {name: 'Save changes'})).toBeEnabled();
  const bounds = await holder.boundingBox();
  for (const [x, y, left, top] of [
    [bounds.x - 10, bounds.y - 10, 0, 0],
    [bounds.x + bounds.width + 10, bounds.y + bounds.height + 10, 1000, 500],
  ]) {
    await selection.hover();
    await page.mouse.down();
    await page.mouse.move(x, y, {steps: 5});
    await page.mouse.up();
    await expect(dialog.getByRole('spinbutton', {name: 'Left (px)'})).toHaveValue(String(left));
    await expect(dialog.getByRole('spinbutton', {name: 'Top (px)'})).toHaveValue(String(top));
    await expect(dialog.getByRole('spinbutton', {name: 'Width (px)'})).toHaveValue('600');
    await expect(dialog.getByRole('spinbutton', {name: 'Height (px)'})).toHaveValue('400');
  }
  await dialog.getByRole('button', {name: 'Save changes'}).click();
  await expect.poll(() => saved).toEqual({left: 1000, top: 500, width: 600, height: 400});
});

test('drawing a small crop at each corner keeps the minimum print size inside the photograph', async ({
  page,
  request,
}) => {
  await page.setViewportSize({width: 1024, height: 480});
  const picture = {
    ...inboxPicture('701'),
    image: {...image, cropLeft: 600, cropTop: 300, cropWidth: 400, cropHeight: 300},
    imageGalleryFull: image,
  };
  await page.route('**/api/v3/pictures/lookup', (r) => r.fulfill({json: picture}));
  let saved;
  await page.route('**/api/v3/pictures/701?**', (r) => {
    saved = r.request().postDataJSON().crop;
    return r.fulfill({json: {}});
  });
  const grid = await openInbox(page, request, [picture]);
  await grid
    .locator('button')
    .filter({has: page.locator('.bi-crop')})
    .click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('button', {name: 'Save changes'})).toBeEnabled();
  const holder = dialog.locator('.jcrop-holder');
  await expect(holder).toBeVisible();
  for (const [x, y] of [
    [0, 0],
    [1, 1],
    [0, 1],
    [1, 0],
  ]) {
    const {width, height} = await holder.boundingBox();
    // Element-relative positions let Playwright scroll the corner into view before the drag.
    await holder.dragTo(holder, {
      sourcePosition: {x: x ? width - 14 : 14, y: y ? height - 14 : 14},
      targetPosition: {x: x ? width - 4 : 4, y: y ? height - 4 : 4},
    });
    await expect(dialog.getByLabel('Width (px)')).toHaveValue('400');
    await expect(dialog.getByLabel('Height (px)')).toHaveValue('300');
    await expect(dialog.getByLabel('Left (px)')).toHaveValue(String(x * 1200));
    await expect(dialog.getByLabel('Top (px)')).toHaveValue(String(y * 600));
  }
  await dialog.getByRole('button', {name: 'Save changes'}).click();
  await expect.poll(() => saved).toEqual({left: 1200, top: 0, width: 400, height: 300});
});
