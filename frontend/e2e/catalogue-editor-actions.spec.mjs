import {expect} from '@playwright/test';

import {snapshotPage, test} from './browser.mjs';
import {signIn, signInWithForm} from './sign-in.mjs';

test('a curator can remove one reference and attach a new reference in one save', async ({page, request}) => {
  const original = {id: '91', itemId: '85', name: 'Old catalogue', url: 'https://example.test/old', type: 'official'};
  const untouched = {...original, id: '90', url: 'https://example.test/museum', name: 'Museum'};
  let links = [original, untouched];
  const errors = [];
  page.on('console', (message) => {
    if (message.type() === 'error' && message.text().includes('NG01904')) errors.push(message.text());
  });
  await page.route('**/api/v3/catalogue/links?**', (route) => route.fulfill({json: {items: links}}));
  await page.route('**/api/v3/items/85/links', (route) => {
    const changes = route.request().postDataJSON();
    expect(changes).toHaveLength(2);
    expect(changes[0].previous).toMatchObject(original);
    expect(changes[0].value).toBeNull();
    expect(changes[1].value).toMatchObject({name: 'Club archive', url: 'https://example.test/new', type: 'club'});
    links = [untouched, {...changes[1].value, id: '92'}];
    return route.fulfill({json: {items: links}});
  });
  await signIn(page, request, '/moder/items/item/85?tab=links', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const form = page.locator('app-moder-items-item-links');
  const addresses = form.getByLabel('Address', {exact: true});
  await expect(addresses.first()).toHaveValue(original.url);
  await addresses.first().fill('');
  await form.getByLabel('Text', {exact: true}).last().fill('Club archive');
  await addresses.last().fill('https://example.test/new');
  await form.getByLabel('Type', {exact: true}).last().selectOption('club');
  await form.getByRole('button', {name: 'Submit'}).click();
  await expect(form.getByLabel('Text', {exact: true}).nth(1)).toHaveValue('Club archive');
  const remaining = form.getByLabel('Text', {exact: true}).first();
  await expect(remaining).toHaveValue('Museum');
  await remaining.fill('Museum archives');
  expect(errors).toEqual([]);
  await expect(addresses.last()).toBeEmpty();
});

test('suppressing an author requires a case reference and preserves it after a temporary failure', async ({
  page,
  request,
}) => {
  const calls = [];
  await page.route('**/authors/85/suppression', (route) => {
    calls.push(route.request().postDataJSON());
    return calls.length === 1
      ? route.fulfill({status: 503, json: {message: 'Try again'}})
      : route.fulfill({json: {unlinkedPicturesCount: '3'}});
  });
  await signIn(page, request, '/moder/items/item/85?tab=gdpr', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'Suppress author', exact: true}).click();
  const confirm = page.getByRole('button', {name: 'Confirm suppress author'});
  await expect(confirm).toBeDisabled();
  await page.getByLabel('Case reference').fill('  AR-2026-7  ');
  await page.getByLabel('Contact e-mail').fill('archive@example.test');
  await confirm.click();
  await expect.poll(() => calls.length).toBe(1);
  await confirm.click();
  await expect(page.getByRole('button', {name: 'Suppress author', exact: true})).toBeVisible();
  expect(calls[1]).toMatchObject({reference: 'AR-2026-7', contactEmail: 'archive@example.test'});
});

test('expired confirmation sends an account owner back to Keycloak before another deletion attempt', async ({
  page,
  request,
}) => {
  let attempts = 0;
  await page.route('**/api/v3/users/41/deletion', (route) => {
    attempts++;
    return route.fulfill({status: 400, json: {code: 9, message: 'Sign in again'}});
  });
  await signInWithForm(page, request, '/account/delete?confirm=41');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const confirm = page.getByRole('button', {name: 'Confirm deletion'});
  await confirm.click();
  await expect(confirm).toHaveCount(0);
  await snapshotPage(page);
  await page.locator('app-account-delete').getByRole('button', {name: 'Sign in'}).click();
  await expect(page.locator('#password')).toBeVisible();
  const params = new URL(page.url()).searchParams;
  expect(params.get('prompt')).toBe('login');
  expect(params.get('max_age')).toBe('0');
  expect(attempts).toBe(1);
});

test('saving a parent translation leaves the other language editable', async ({page, request}) => {
  const errors = [];
  page.on('console', (message) => {
    if (message.type() === 'error' && message.text().includes('NG01904')) errors.push(message.text());
  });
  const relation = {
    itemId: '42',
    parentId: '41',
    catname: 'delta',
    type: 'ITEM_TYPE_DEFAULT',
    item: {id: '42', nameHtml: 'Delta'},
    parent: {id: '41', nameHtml: 'Lancia'},
    translations: [
      {language: 'en', name: 'Delta'},
      {language: 'it', name: 'Famiglia Delta'},
    ],
  };
  await page.route('**/api/v3/catalogue/languages', (route) => route.fulfill({json: {languages: ['en', 'it']}}));
  await page.route('**/api/v3/items/42/parents/41?**', (route) => {
    if (route.request().method() === 'PATCH') {
      const {translations} = route.request().postDataJSON();
      expect(translations).toEqual([{language: 'en', name: 'Delta family'}]);
      relation.translations[0] = translations[0];
      return route.fulfill({json: {itemParent: relation}});
    }
    return route.fulfill({json: relation});
  });
  await signIn(page, request, '/moder/item-parent/42/41', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByLabel('EN Name').fill('Delta family');
  const save = page.getByRole('button', {name: 'Submit'});
  await save.click();
  await expect(save).toBeDisabled();
  await expect(page.getByLabel('IT Name')).toHaveValue('Famiglia Delta');
  await page.getByLabel('IT Name').fill('Delta italiana');
  await expect(save).toBeEnabled();
  expect(errors).toEqual([]);
});

test('confirmed account deletion ends the session and opens the removal receipt', async ({page, request}) => {
  let removals = 0;
  await page.route('**/api/v3/users/41/deletion', async (route) => {
    removals++;
    await snapshotPage(page);
    return route.fulfill({json: {}});
  });
  await signInWithForm(page, request, '/account/delete?confirm=41');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'Confirm deletion'}).click();
  await expect(page.getByRole('heading', {name: 'Account removed'})).toBeVisible({timeout: 20000});
  expect(new URL(page.url()).pathname).toBe('/account/delete/deleted');
  expect(removals).toBe(1);
});
