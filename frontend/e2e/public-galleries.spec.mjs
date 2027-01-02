import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';
import {inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

test('a blocked visitor sees the private ban reason only after hydration', async ({page}) => {
  await page.route('**/api/v3/traffic/ip?**', (route) =>
    route.fulfill({json: {blacklist: {reason: 'Temporary test restriction', until: '2027-01-03T00:00:00Z'}}}),
  );
  const response = await openPage(page, '/error-403');
  expect(response.status()).toBe(403);
  expect(await response.text()).not.toContain('Temporary test restriction');
  await expect(page.getByRole('heading', {name: 'Access denied'})).toBeVisible();
  await expect(page.getByText('Reason: Temporary test restriction')).toBeVisible();
  await expect(page.getByText(/Blocked until/)).toContainText('2027');
});

test('the mascots gallery links to approved mascot photographs', async ({page}) => {
  const picture = inboxPicture('701');
  await page.route('**/api/v3/pictures/search', (route) => {
    const {options} = route.request().postDataJSON();
    expect(options.status).toBe('PICTURE_STATUS_ACCEPTED');
    expect(options.pictureItem.perspectiveId).toBe(23);
    return route.fulfill({json: {items: [{...picture, status: options.status}]}});
  });
  await openPage(page, '/mascots');
  await expect(page.getByRole('heading', {name: 'Mascots'})).toBeVisible();
  await expect(page.locator('app-thumbnail a[href="/picture/test-701"]').first()).toBeVisible();
});

test('the twins index keeps both logo and brand name linked to the brand collection', async ({page}) => {
  await page.route('**/api/v3/twins/brands?**', (route) =>
    route.fulfill({json: {items: [{id: '41', name: 'Lancia', catname: 'lancia', count: 12, newCount: 2}]}}),
  );
  await page.route('**/api/v3/brands/icons', (route) =>
    route.fulfill({json: {image: '/favicons/favicon-32x32.png', css: '/test-brands.css'}}),
  );
  await page.route('**/test-brands.css', (route) => route.fulfill({contentType: 'text/css', body: ''}));
  await openPage(page, '/twins');
  const collection = page.locator('app-twins-index');
  await expect(collection.getByRole('link', {name: 'Lancia', exact: true})).toHaveCount(2);
  await expect(collection.locator('h4')).toContainText('10');
  await expect(collection.locator('h4')).toContainText('+2');
  await expect(collection.locator('.brandicon')).toHaveAttribute('href', '/twins/lancia');
  await expect(page.locator('link#brands-css')).toHaveCount(1);
});

test('a brand ranking keeps its brand when switching the measured characteristic', async ({page}) => {
  await openPage(page, '/lancia/mosts/fastest');
  // The SSR result can be visible before Angular binds the dropdown's click handler.
  const ranking = page.locator('app-catalogue-mosts app-mosts-contents:not([ngh])');
  await expect(ranking).toContainText('215');
  const toggle = ranking.locator('.mosts-header .dropdown-toggle').filter({hasText: 'fastest'});
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await ranking.getByRole('link', {name: /slowest/i}).click();
  await expect(page).toHaveURL(/\/lancia\/mosts\/slowest/);
  await expect(ranking).toContainText('155');
});

test('online visitors can be refreshed without reopening the directory dialog', async ({page}) => {
  let count = 0;
  await page.route('**/api/v3/users?**', (route) => {
    if (new URL(route.request().url()).searchParams.get('isOnline') !== 'true') return route.fallback();
    return route.fulfill({
      json: {items: ++count === 1 ? [{id: '81', identity: 'ada', name: 'Ada', route: ['/users', 'ada']}] : []},
    });
  });
  await openPage(page, '/rules');
  await expect(page.getByRole('heading', {name: 'Rules'})).toBeVisible();
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'More', exact: true}).click();
  await page.getByRole('button', {name: 'Who is online?'}).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('link', {name: 'Ada'})).toHaveAttribute('href', '/users/ada');
  await dialog.getByRole('button', {name: 'Refresh'}).click();
  await expect(dialog).toContainText('Nothing found');
  await dialog.getByRole('button', {name: 'Close', exact: true}).last().click();
  await expect(dialog).toHaveCount(0);
});

test('a gallery visitor sees the restriction reason when the API reports an IP ban', async ({page}) => {
  await page.route('**/api/v3/pictures/search', (route) =>
    route.fulfill({status: 403, json: {code: 7, message: 'banned'}}),
  );
  await page.route('**/api/v3/traffic/ip?**', (route) =>
    route.fulfill({json: {blacklist: {reason: 'Gallery access restricted'}}}),
  );
  await openPage(page, '/mascots');
  await expect(page).toHaveURL(/\/error-403$/);
  await expect(page.getByText('Reason: Gallery access restricted')).toBeVisible();
});

test('brand twins count distinct photographs when two sibling models share a preview', async ({page}) => {
  const photo = inboxPicture('701');
  await page.route('**/api/v3/twins/brands?**', (route) =>
    route.fulfill({json: {items: [{id: '41', name: 'Lancia', catname: 'lancia', count: 2}]}}),
  );
  await page.route('**/api/v3/items/search', (route) => {
    const {options} = route.request().postDataJSON();
    if (options.typeId === 'ITEM_TYPE_BRAND')
      return route.fulfill({json: {items: [{id: '41', nameOnly: 'Lancia', catname: 'lancia'}]}});
    return route.fulfill({
      json: {
        items: [
          {
            id: '52',
            nameHtml: 'Delta and 600',
            acceptedPicturesCount: 2,
            itemParentChilds: {
              items: ['Delta', '600'].map((name, i) => ({
                itemId: String(42 + i),
                item: {nameHtml: name},
                childDescendantPictures: {items: [photo]},
              })),
            },
          },
        ],
      },
    });
  });
  await openPage(page, '/twins');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'Lancia', exact: true}).last().click();
  await expect(page.getByRole('heading', {name: 'Delta and 600'})).toBeVisible();
  await expect(page.locator('a[href="/twins/group/52/pictures/test-701"]')).toHaveCount(2);
  await expect(page.getByRole('link', {name: /all pictures.*2/i})).toHaveAttribute('href', '/twins/group/52/pictures');
});

test('the homepage brand counter shows its new vehicles on keyboard focus', async ({page}) => {
  await page.route('**/api/v3/brands/41/new-items?**', (route) =>
    route.fulfill({
      json: {
        items: [
          {id: '42', nameHtml: 'Delta Integrale'},
          {id: '43', nameHtml: 'Delta HF'},
        ],
      },
    }),
  );
  await openPage(page, '/');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const brands = page.locator('app-index-brands');
  await brands.scrollIntoViewIfNeeded();
  const counter = brands.getByRole('button', {name: /Lancia new.*2/});
  await counter.focus();
  await expect(page.locator('ngb-popover-window')).toContainText('Delta Integrale');
  await expect(page.locator('ngb-popover-window')).toContainText('Delta HF');
  await expect(counter).toHaveAttribute('aria-expanded', 'true');
  await expect(brands.locator('.count')).toHaveText(/\(17.*\+2\)/);
});

test('the top-view gallery corrects an expired page and keeps only accepted overhead photographs', async ({
  page,
  request,
}) => {
  const pages = [];
  await page.route('**/api/v3/pictures/search', (route) => {
    const {options, page: number} = route.request().postDataJSON();
    expect(options).toMatchObject({pictureItem: {perspectiveId: 18}, status: 'PICTURE_STATUS_ACCEPTED'});
    pages.push(number);
    return route.fulfill({
      json: {
        items: [{id: '701', identity: 'overhead', nameHtml: 'Overhead archive', nameText: 'Overhead archive'}],
        paginator: {current: 1, pageCount: 1},
      },
    });
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/top-view?page=3');
  await expect(page).toHaveURL(/\/top-view$/);
  await expect(page.getByRole('link', {name: 'Overhead archive', exact: true})).toHaveAttribute(
    'href',
    '/picture/overhead',
  );
  expect(pages).toContain(3);
});
