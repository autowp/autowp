import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

for (const [section, gallery, pictures] of [
  ['vehicle', '/lancia/delta/gallery', '/lancia/delta/pictures'],
  ['exact vehicle', '/lancia/delta/exact/gallery', '/lancia/delta/exact/pictures'],
  ['brand miscellaneous', '/lancia/mixed/gallery', '/lancia/mixed'],
  ['category', '/category/hatchbacks/gallery', '/category/hatchbacks/pictures'],
  ['twins', '/twins/group/52/gallery', '/twins/group/52/pictures'],
  ['person', '/persons/85/gallery', '/persons/85'],
  ['photographer', '/persons/85/author/gallery', '/persons/85/author'],
]) {
  test(section + ' contributor can vote in the gallery and open the same photo in context', async ({page, request}) => {
    await page.route('**/api/v3/pictures/701/votes/me', (route) => {
      expect(route.request().postDataJSON()).toEqual({value: 1});
      return route.fulfill({json: {positive: 5, negative: 1, value: 1}});
    });
    await signIn(page, request, '/account/email');
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    await openPage(page, gallery + '/tx7abc');
    const active = page.locator('.carousel-item.active');
    const like = active.getByRole('button', {name: /^Like/});
    await like.click();
    await expect(like).toHaveAttribute('aria-pressed', 'true');
    await expect(like).toContainText('5');
    await active.getByRole('link', {name: 'Details'}).click();
    await expect(page).toHaveURL(new URL(pictures + '/tx7abc', page.url()).href);
    await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
  });

  test(section + ' gallery keeps its scope through slide navigation and picture details', async ({page}) => {
    await openPage(page, gallery + '/tx7abc');
    const active = page.locator('.carousel-item.active');
    await expect(active).toContainText('Prototype 1');
    await page
      .locator('app-gallery:not([ngh]) app-gallery-carousel-item.active:not([ngh])')
      .waitFor({state: 'attached'});
    await page.getByRole('button', {name: 'Next', exact: true}).click();
    await expect(active).toContainText('Prototype 2');
    await expect(page).toHaveURL(new URL(gallery + '/tx7abd', page.url()).href);
    await page.keyboard.press('ArrowLeft');
    await expect(active).toContainText('Prototype 1');
    await active.getByRole('link', {name: 'Details'}).click();
    await expect(page).toHaveURL(new URL(pictures + '/tx7abc', page.url()).href);
    await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
  });
}
