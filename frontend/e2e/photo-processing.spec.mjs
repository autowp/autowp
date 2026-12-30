import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

test('retrying a thumbnail card after a successful upload never reposts the accepted file', async ({page, request}) => {
  const uploads = [];
  let reads = 0;
  await page.route('**/api/picture', (route) => {
    uploads.push(route.request().postData());
    return uploads.length === 1
      ? route.fulfill({status: 503, json: {message: 'Storage unavailable'}})
      : route.fulfill({status: 201, json: {id: '731'}});
  });
  await page.route('**/api/v3/pictures/lookup', (route) => {
    reads++;
    return reads === 1
      ? route.fulfill({status: 503, json: {message: 'Preview unavailable'}})
      : route.fulfill({json: inboxPicture('731')});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.goto('/upload?item_id=42');
  await page.getByLabel('Note', {exact: true}).fill('Taken in Turin');
  await page
    .getByLabel('Image file')
    .setInputFiles({name: 'turin.jpg', mimeType: 'image/jpeg', buffer: Buffer.from('fixture')});
  await page.getByRole('button', {name: 'send', exact: true}).click();
  await page.getByRole('button', {name: 'Retry upload'}).click();
  const file = page.locator('.my-2').filter({has: page.getByRole('alert'), hasText: 'turin.jpg'});
  await expect(file).toContainText('Preview unavailable');
  await file.getByRole('button').click();
  await expect(page.locator('app-inbox-pictures-grid')).toContainText('Test photo 731');
  expect(uploads).toHaveLength(2);
  const keys = uploads.map((body) => body.match(/name="request_id"\r\n\r\n([^\r]+)/u)?.[1]);
  expect(keys[0]).toBeTruthy();
  expect(keys[1]).toBe(keys[0]);
  expect(uploads[1]).toContain('Taken in Turin');
});

test('photo file maintenance refreshes the repaired image and can retry a server failure', async ({page, request}) => {
  const picture = {...inboxPicture('731'), rights: {crop: true, flop: true, normalize: true}};
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  const actions = [
    ['Normalize', 'normalization'],
    ['Flop', 'horizontal-flip'],
    ['Repair all files', 'repair'],
    ['Rebuild files names', 'filename-correction'],
  ];
  const attempts = {};
  for (const [, endpoint] of actions) {
    await page.route('**/api/v3/pictures/731/' + endpoint, (route) => {
      expect(route.request().method()).toBe('POST');
      attempts[endpoint] = (attempts[endpoint] ?? 0) + 1;
      if (endpoint === 'repair' && attempts[endpoint] === 1)
        return route.fulfill({status: 503, json: {message: 'File unavailable'}});
      picture.image = {...picture.image, src: '/favicons/favicon-32x32.png?revision=' + endpoint};
      return route.fulfill({json: {}});
    });
  }
  await signIn(page, request, '/moder/pictures/731', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  for (const [name, endpoint] of actions) {
    const button = page.getByRole('button', {name, exact: true});
    await button.click();
    if (endpoint === 'repair') {
      await expect.poll(() => attempts.repair).toBe(1);
      await button.click();
    }
    await expect(
      page.getByRole('link', {name: '/favicons/favicon-32x32.png?revision=' + endpoint, exact: true}),
    ).toBeVisible();
  }
});

test('included and excluded catalogue filters can be selected and cleared independently', async ({page, request}) => {
  const models = [
    {id: '42', nameHtml: 'Lancia Delta', nameText: 'Lancia Delta'},
    {id: '43', nameHtml: 'Saab 600', nameText: 'Saab 600'},
  ];
  await page.route('**/api/v3/items/search', (route) => {
    const {options} = route.request().postDataJSON();
    return route.fulfill({
      json: {items: models.filter((item) => item.id === options.id || options.name?.includes(item.nameText))},
    });
  });
  let options;
  await page.route('**/api/v3/pictures/search', (route) => {
    options = route.request().postDataJSON().options;
    return route.fulfill({json: {items: []}});
  });
  await signIn(page, request, '/moder/pictures', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('combobox', {name: 'Item', exact: true}).fill('#42');
  await page.getByRole('option', {name: 'Lancia Delta'}).click();
  await page.getByRole('combobox', {name: 'Exclude item'}).fill('Saab 600');
  await page.getByRole('option', {name: 'Saab 600'}).click();
  await expect
    .poll(() => options?.pictureItem)
    .toMatchObject({itemParentCacheAncestor: {parentId: '42'}, excludeAncestorOrSelfId: '43'});
  await page.getByRole('button', {name: 'Remove Item', exact: true}).click();
  await expect.poll(() => options?.pictureItem?.itemParentCacheAncestor?.parentId).toBeUndefined();
  expect(options.pictureItem.excludeAncestorOrSelfId).toBe('43');
});
