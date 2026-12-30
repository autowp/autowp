import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test.describe.configure({timeout: 75000});

test('a vehicle retains its alternative name and opens the specifications for this model', async ({page}) => {
  await openPage(page, '/lancia/delta');
  await expect(page.getByRole('heading', {name: 'Lancia Delta', level: 1, exact: true})).toBeVisible();
  await expect(page.getByText('Saab-Lancia 600', {exact: true})).toBeVisible();
  await page.getByRole('link', {name: 'specifications', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Specifications of Lancia Delta'})).toBeVisible();
  await expect(page.getByText('Wheelbase 2475 mm')).toBeVisible();
});

test('photo gallery distinguishes the active slide and links to the photograph', async ({page}) => {
  await openPage(page, '/gallery/tx7abc');
  await expect(page.locator('.carousel-item.active')).toContainText('Prototype 1');
  await expect(page.locator('.carousel-item.active').getByRole('link', {name: 'Details'})).toHaveAttribute(
    'href',
    '/picture/tx7abc',
  );
  await expect(page.getByRole('button', {name: '1 of 2'})).toHaveAttribute('aria-current', 'true');
  await expect(page.locator('.carousel-item.active').getByRole('button', {name: /^Like /})).toBeDisabled();
});

test('the specifications editor saves decimal acceleration and displays the result tab', async ({page, request}) => {
  let stored;
  const attr = {id: '72', parentId: '0', typeId: 'FLOAT', unitId: '0', name: 'Acceleration to 60'};
  await page.route('**/api/v3/attrs/attributes?**', (route) => route.fulfill({json: {items: [attr]}}));
  await page.route('**/api/v3/attrs/values?**', (route) => route.fulfill({json: {items: []}}));
  await page.route('**/api/v3/attrs/user-values*', (route) => {
    if (route.request().method() === 'PUT') {
      [stored] = route.request().postDataJSON().items;
      return route.fulfill({json: {}});
    }
    return route.fulfill({json: {items: stored ? [stored] : []}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.goto('/cars/specifications-editor?item_id=42&tab=spec');
  const input = page.getByLabel('Acceleration to 60');
  await input.fill('6.75');
  await page.getByRole('button', {name: 'Save', exact: true}).click();
  await expect.poll(() => stored?.value?.floatValue).toBe(6.75);
  await expect(input).toHaveValue('6.75');
  await page.getByRole('link', {name: 'Result', exact: true}).click();
  await expect(page.getByText('Wheelbase 2475 mm')).toBeVisible();
});

test('a closed forum topic remains readable and points back to its section', async ({page}) => {
  await openPage(page, '/forums');
  await page.getByRole('link', {name: 'Vehicle identification'}).click();
  await page.getByRole('link', {name: 'Identify this prototype'}).click();
  await expect(page.getByText('Topic is closed by site administration')).toBeVisible();
  await expect(page.getByRole('link', {name: 'Vehicle identification'})).toHaveAttribute('href', '/forums/14');
  await expect(page.locator('app-comments').getByRole('textbox')).toHaveCount(0);
});

test('poll results allow paging voters when a profile is unavailable', async ({page}) => {
  await openPage(page, '/voting/37');
  await page.getByRole('button', {name: 'Who voted?'}).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('#84', {exact: true})).toBeVisible();
  await dialog.getByRole('button', {name: 'Next'}).click();
  await expect(dialog.getByText('#85', {exact: true})).toBeVisible();
  await expect(dialog.getByRole('button', {name: 'Next'})).toHaveCount(0);
  await dialog.getByRole('button', {name: 'Previous'}).click();
  await expect(dialog.getByText('#84', {exact: true})).toBeVisible();
});

test('a public profile links to the award in the achievement directory', async ({page}) => {
  await openPage(page, '/users/test-photographer');
  await expect(page.getByRole('heading', {name: 'Test Photographer'})).toBeVisible();
  const award = page.locator('#achievements a[href$="#picture-inspector-bronze"]');
  await award.click();
  await expect(page.getByRole('heading', {name: 'Bronze Picture Inspector'})).toBeVisible();
  await expect(page).toHaveURL(/achievements#picture-inspector-bronze$/);
});

test('brand chronology filters vehicles by type and identifies an empty category', async ({page}) => {
  await openPage(page, '/lancia/cars/cars');
  await expect(page.getByRole('heading', {name: 'Lancia Delta', exact: true})).toBeVisible();
  await expect(page.locator('app-catalogue-list-item a[href="/lancia/delta/specifications"]')).toBeVisible();
  await page.getByRole('link', {name: /Trucks 0/}).click();
  await expect(page).toHaveURL(/\/lancia\/cars\/trucks/);
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  await expect(page.locator('app-catalogue-list-item')).toHaveCount(0);
});

test('recent brand photos without a catalogue path still open the individual picture', async ({page}) => {
  await openPage(page, '/lancia/recent');
  await expect(page.getByRole('heading', {name: 'Latest pictures of Lancia'})).toBeVisible();
  const link = page.locator('app-thumbnail a[href="/picture/tx7abc"]').first();
  await link.click();
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
});

for (const scope of ['/lancia/delta/pictures', '/lancia/delta/exact/pictures']) {
  test(scope + ' preserves the vehicle scope on thumbnail links', async ({page}) => {
    await openPage(page, scope);
    await expect(page.getByRole('heading', {name: /All pictures of Lancia Delta/})).toBeVisible();
    await expect(page.locator('app-thumbnail a').first()).toHaveAttribute('href', scope + '/tx7abc');
  });
}
