import {expect} from '@playwright/test';

import {gotoPage, openPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

for (const path of [
  '/forums/topic/9999',
  '/forums/message/9999',
  '/persons/9999',
  '/twins/group/0',
  '/users/missing-profile',
  '/users/missing-profile/comments',
  '/users/missing-profile/pictures',
  '/category/missing-category',
  '/lancia/missing-model/specifications',
  '/lancia/missing-model/pictures',
  '/lancia/missing-model/gallery/missing-photo',
  '/factories/9999/items',
]) {
  const serverRendered = !path.startsWith('/forums/message/') && !path.startsWith('/lancia/');
  test('missing resource shows the not-found page at ' + path, async ({page}) => {
    const response = await openPage(page, path);
    if (serverRendered) expect(response.status()).toBe(404);
    await expect(page.getByRole('heading', {name: 'Page not found'})).toBeVisible();
  });
}

test('moderator deep links distinguish missing photographs, fields and parent links from empty editors', async ({
  page,
  request,
}) => {
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.route(
    /\/api\/v3\/attrs\/(?:attributes|zones|zones\/9999\/attributes|attribute-types|list-options)(?:\?|$)/u,
    (route) => route.fulfill({json: {items: []}}),
  );
  for (const path of [
    '/moder/pictures/9999',
    '/moder/pictures/9999/crop',
    '/moder/item-parent/9999/42',
    '/moder/attrs/attribute/9999',
    '/moder/attrs/zone/9999',
  ]) {
    await gotoPage(page, path);
    await expect(page.getByRole('heading', {name: 'Page not found'}), path).toBeVisible();
  }
});
