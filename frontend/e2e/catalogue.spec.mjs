import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';

test('catalogue opens a brand and links to its recent photographs', async ({page}) => {
  await openPage(page, '/brands');
  await expect(page.getByRole('button', {name: 'Language English'})).toBeVisible();
  await page
    .getByRole('heading', {name: /Lancia/})
    .getByRole('link', {name: 'Lancia'})
    .click();
  await expect(page).toHaveURL(/\/lancia$/);
  await expect(page.getByRole('heading', {name: 'Lancia', exact: true})).toBeVisible();
  await expect(page.getByRole('link', {name: /New pictures.*7/})).toHaveAttribute('href', '/lancia/recent');
});

test('direct picture link renders its title, preview and original dimensions', async ({page}) => {
  const document = await openPage(page, '/picture/tx7abc');
  expect(document.status()).toBe(200);
  expect(await document.text()).toContain('Lancia Delta at Turin');
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
  const preview = page.getByRole('button', {name: 'Open gallery'}).locator('img');
  await expect(preview).toBeVisible();
  await expect.poll(() => preview.evaluate((img) => img.naturalWidth)).toBe(32);
  await expect(page.getByText('1600×900', {exact: true})).toBeVisible();
});

test('twins group shows both cars and links to their shared specifications', async ({page}) => {
  await openPage(page, '/twins/all');
  await expect(page.getByRole('heading', {name: 'Delta and 600'})).toBeVisible();
  await expect(page.getByText('Lancia Delta', {exact: true})).toBeVisible();
  await expect(page.getByText('Saab 600', {exact: true})).toBeVisible();
  await expect(page.getByRole('link', {name: 'specifications', exact: true})).toHaveAttribute(
    'href',
    '/twins/group/52/specifications',
  );
});

test('category directory displays the vehicle count beside the category link', async ({page}) => {
  await openPage(page, '/category');
  const card = page.locator('app-categories-index-item').filter({hasText: 'European hatchbacks'});
  await expect(card.getByRole('link', {name: 'European hatchbacks'})).toHaveAttribute('href', '/category/hatchbacks');
  await expect(card.getByText('2 vehicles', {exact: true})).toBeVisible();
});

test('switching a vehicle ranking replaces the model and its measured value', async ({page}) => {
  await openPage(page, '/mosts/fastest');
  await expect(page.getByRole('link', {name: 'Lancia Delta'})).toHaveAttribute('href', '/lancia/delta');
  await expect(page.getByRole('heading', {name: '215', exact: true})).toBeVisible();
  const header = page.locator('.mosts-header');
  await header.getByText('fastest', {exact: true}).filter({visible: true}).click();
  await header.getByRole('link', {name: 'slowest', exact: true}).click();
  await expect(page).toHaveURL(/\/mosts\/slowest$/);
  await expect(page.getByRole('link', {name: 'Saab 600'})).toHaveAttribute('href', '/saab/600');
  await expect(page.getByRole('heading', {name: '155', exact: true})).toBeVisible();
  await expect(page.getByRole('link', {name: 'Lancia Delta'})).toHaveCount(0);
});
