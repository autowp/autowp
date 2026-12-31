import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

test('a failed batch edit retries only the remaining photo and preserves its other metadata', async ({
  page,
  request,
}) => {
  const photos = ['731', '732'].map(inboxPicture);
  const updated = [];
  await page.route('**/api/v3/pictures/search', (route) => route.fulfill({json: {items: photos}}));
  await page.route(/\/api\/v3\/pictures\/73[12]$/u, (route) => {
    expect(route.request().method()).toBe('PATCH');
    expect(route.request().postDataJSON()).toEqual({sourceUrl: 'https://example.test/collection'});
    const id = route.request().url().split('/').pop();
    updated.push(id);
    return id === '732' && updated.filter((key) => key === id).length === 1
      ? route.fulfill({status: 503, json: {message: 'Please retry'}})
      : route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const select = page.locator('app-thumbnail button[aria-pressed]');
  await select.nth(0).click();
  await select.nth(1).click();
  await page.getByRole('button', {name: /Set licence, source, author/}).click();
  const dialog = page.getByRole('dialog');
  const apply = dialog.getByRole('button', {name: 'Apply', exact: true});
  await expect(apply).toBeDisabled();
  await dialog.getByLabel('Source URL').fill('https://example.test/collection');
  await apply.click();
  await expect(dialog.getByRole('alert')).toContainText('732');
  await apply.click();
  await expect(dialog).toHaveCount(0);
  expect(updated.sort()).toEqual(['731', '732', '732']);
});

test('bulk voting leaves only the failed photograph selected for the next moderator vote', async ({page, request}) => {
  const photos = ['731', '732'].map(inboxPicture);
  const votes = [];
  await page.route('**/api/v3/pictures/search', (route) => route.fulfill({json: {items: photos}}));
  await page.route('**/api/v3/moderation/vote-templates', (route) =>
    route.fulfill({json: {items: [{id: '94', vote: 1, message: 'Catalogue verified'}]}}),
  );
  await page.route('**/moderator-votes/me', (route) => {
    const id = new URL(route.request().url()).pathname.split('/').at(-3);
    const {vote, reason} = route.request().postDataJSON();
    expect({vote, reason}).toEqual({vote: 1, reason: 'Catalogue verified'});
    votes.push(id);
    return id === '732' && votes.filter((value) => value === id).length === 1
      ? route.fulfill({status: 503, json: {}})
      : route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const select = page.locator('app-thumbnail button[aria-pressed]');
  await select.nth(0).click();
  await select.nth(0).click();
  await expect(select.nth(0)).toHaveAttribute('aria-pressed', 'false');
  await select.nth(0).click();
  await select.nth(1).click();
  const vote = page.getByRole('button', {name: 'Want accept', exact: true});
  await vote.click();
  await page.getByRole('button', {name: 'Catalogue verified'}).click();
  await expect(select.nth(0)).toHaveAttribute('aria-pressed', 'false');
  await expect(select.nth(1)).toHaveAttribute('aria-pressed', 'true');
  await vote.click();
  await page.getByRole('button', {name: 'Catalogue verified'}).click();
  await expect(select.nth(1)).toHaveAttribute('aria-pressed', 'false');
  expect(votes.sort()).toEqual(['731', '732', '732']);
});

test('bulk licence review requires a source for every selected photo before enabling Apply', async ({
  page,
  request,
}) => {
  const photos = [inboxPicture('731'), {...inboxPicture('732'), sourceUrl: 'https://example.test/old'}];
  let reads = 0;
  await page.route('**/api/v3/pictures/search', (route) => {
    if (route.request().postDataJSON().options?.ids?.length && ++reads === 1)
      return route.fulfill({status: 503, json: {message: 'Catalogue unavailable'}});
    return route.fulfill({json: {items: photos}});
  });
  await signIn(page, request, '/moder/pictures', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const select = page.locator('app-thumbnail button[aria-pressed]');
  await select.first().click();
  await select.last().click();
  const edit = page.getByRole('button', {name: /Set licence, source, author/});
  await edit.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(select.first()).toHaveAttribute('aria-pressed', 'true');
  await edit.click();
  const dialog = page.getByRole('dialog', {name: ''}).first();
  const apply = dialog.getByRole('button', {name: 'Apply'});
  await dialog.getByLabel('Licence', {exact: true}).selectOption('PICTURE_LICENSE_CC_BY');
  await expect(dialog.getByText(/1 of the selected photos have no source URL/)).toBeVisible();
  await expect(
    dialog.getByRole('alert').filter({hasText: /2 of the selected photos already have a different licence/}),
  ).toBeVisible();
  await expect(apply).toBeDisabled();
  await dialog.getByLabel('Source URL').fill('https://example.test/old');
  await expect(apply).toBeEnabled();
  await dialog.getByRole('button', {name: 'What do these mean?'}).click();
  const help = page.getByRole('dialog').filter({has: page.getByRole('heading', {name: 'Picture licences'})});
  await help.getByRole('button', {name: 'Close', exact: true}).first().click();
  await dialog.getByRole('button', {name: 'Cancel'}).click();
  await expect(select.last()).toHaveAttribute('aria-pressed', 'true');
});

test('accepting selected inbox photos leaves the unselected photograph in the inbox', async ({page, request}) => {
  const photos = ['731', '732', '733'].map(inboxPicture);
  const accepted = [];
  await page.route('**/api/v3/pictures/search', (route) => {
    const {statuses} = route.request().postDataJSON().options;
    return route.fulfill({json: {items: photos.filter((photo) => statuses.includes(photo.status))}});
  });
  await page.route(/\/api\/v3\/pictures\/\d+$/u, (route) => {
    expect(route.request().method()).toBe('PATCH');
    expect(route.request().postDataJSON()).toEqual({status: 'PICTURE_STATUS_ACCEPTED'});
    const photo = photos.find((entry) =>
      route
        .request()
        .url()
        .endsWith('/' + entry.id),
    );
    photo.status = 'PICTURE_STATUS_ACCEPTED';
    accepted.push(photo.id);
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures?status=inbox', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const thumbnails = page.locator('app-thumbnail');
  for (const id of ['731', '733']) {
    await thumbnails
      .filter({hasText: 'Test photo ' + id})
      .locator('button[aria-pressed]')
      .click();
  }
  const accept = page.getByRole('button', {name: 'Accept', exact: true});
  await accept.click();
  await expect(thumbnails).toHaveCount(1);
  await expect(thumbnails).toContainText('Test photo 732');
  await expect(accept).toBeDisabled();
  expect(accepted.sort()).toEqual(['731', '733']);
  await page.getByRole('button', {name: /Status:/}).click();
  await page.getByRole('link', {name: 'accepted', exact: true}).click();
  await expect(thumbnails).toHaveCount(2);
  await expect(thumbnails.filter({hasText: 'Test photo 731'})).toBeVisible();
  await expect(thumbnails.filter({hasText: 'Test photo 733'})).toBeVisible();
});
