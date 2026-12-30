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
