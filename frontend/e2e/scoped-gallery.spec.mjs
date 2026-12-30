import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';

for (const [section, gallery, pictures] of [
  ['vehicle', '/lancia/delta/gallery', '/lancia/delta/pictures'],
  ['exact vehicle', '/lancia/delta/exact/gallery', '/lancia/delta/exact/pictures'],
  ['brand miscellaneous', '/lancia/mixed/gallery', '/lancia/mixed'],
  ['category', '/category/hatchbacks/gallery', '/category/hatchbacks/pictures'],
  ['twins', '/twins/group/52/gallery', '/twins/group/52/pictures'],
  ['person', '/persons/85/gallery', '/persons/85'],
  ['photographer', '/persons/85/author/gallery', '/persons/85/author'],
]) {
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
