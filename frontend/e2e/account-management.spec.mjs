import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test.describe.configure({timeout: 75000});

const person = {id: '84', identity: 'test-photographer', name: 'Test Photographer', deleted: false};

for (const [section, endpoint, row, action] of [
  ['contacts', 'contacts', {contactUserId: person.id, user: person}, 'Remove from contacts'],
  ['blacklist', 'account/blacklist', person, 'Remove from blacklist'],
]) {
  test('removing the final entry from ' + section + ' shows the empty state', async ({page, request}) => {
    await page.route('**/api/v3/' + endpoint, (route) => route.fulfill({json: {items: [row]}}));
    await page.route('**/api/v3/' + endpoint + '/84', (route) => {
      expect(route.request().method()).toBe('DELETE');
      return route.fulfill({json: {}});
    });
    await signIn(page, request, '/account/' + section);
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    await expect(page.getByRole('heading', {name: person.name})).toBeVisible();
    await page.getByRole('button', {name: action}).click();
    await expect(
      page.getByText(section === 'blacklist' ? 'Your blacklist is empty' : 'Nothing found', {exact: true}),
    ).toBeVisible();
    await expect(page.getByRole('button', {name: action})).toHaveCount(0);
  });
}

test('removing a linked identity protects the last remaining login', async ({page, request}) => {
  const identity = {id: '21', name: 'External identity', canRemove: true};
  await page.route('**/api/v3/account/identities', (route) =>
    route.fulfill({json: {canRemoveLast: false, items: [identity, {...identity, id: '22', name: 'Primary login'}]}}),
  );
  await page.route('**/api/v3/account/identities/21', (route) => {
    expect(route.request().method()).toBe('DELETE');
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/accounts');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'Remove', exact: true}).first().click();
  await expect(page.getByText('External identity', {exact: true})).toHaveCount(0);
  await expect(page.getByText('Primary login', {exact: true})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Remove', exact: true})).toHaveCount(0);
});

test('account deletion requires fresh authentication after opening access control', async ({page, request}) => {
  await signIn(page, request, '/account/access');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'Delete account'}).click();
  await expect(page.getByRole('heading', {name: 'Account delete'})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Sign in'})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Confirm deletion'})).toHaveCount(0);
});

test('pasting a social URL selects its platform and duplicate links are flagged on the matching row', async ({
  page,
  request,
}) => {
  await signIn(page, request, '/account/profile');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const editor = page.locator('app-account-contacts-editor');
  const add = editor.getByRole('button', {name: 'Add profile'});
  await add.click();
  const inputs = editor.getByLabel('link or username');
  await inputs.first().fill('https://t.me/photographer');
  await expect(inputs.first()).toHaveValue('photographer');
  await expect(editor.getByRole('combobox').first()).toHaveValue('USER_CONTACT_PLATFORM_TELEGRAM');
  await add.click();
  await inputs.nth(1).fill('https://t.me/another_author');
  await expect(inputs.nth(1)).toHaveAttribute('aria-invalid', 'true');
  await expect(inputs.first()).toHaveAttribute('aria-invalid', 'false');
  await editor.getByRole('button', {name: 'Remove'}).nth(1).click();
  await expect(inputs).toHaveCount(1);
});

test('blocked conversations keep message history readable and hide the reply action', async ({page, request}) => {
  let items = [{id: '21', authorId: '84', text: 'Original message', canReply: true, canDelete: true}];
  await page.route('**/api/v3/messaging/messages?**', (route) => route.fulfill({json: {items, sendingBlocked: true}}));
  await page.route('**/api/v3/messaging/messages/21?**', (route) => {
    expect(route.request().method()).toBe('DELETE');
    items = [];
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/messages?folder=dialog&user_id=84');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await expect(page.getByText('Original message')).toBeVisible();
  await expect(page.getByText(/This user does not accept messages/)).toBeVisible();
  await expect(page.getByRole('button', {name: 'reply', exact: true})).toHaveCount(0);
  await page.getByRole('button', {name: 'delete', exact: true}).click();
  await expect(page.getByText('No messages')).toBeVisible();
});

test('conflict filters reset the previous page and display an empty result', async ({page, request}) => {
  await page.route('**/api/v3/attrs/conflicts?**', (route) => route.fulfill({json: {items: []}}));
  await signIn(page, request, '/account/specs-conflicts?page=4');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'I disagree'}).click();
  await expect(page).toHaveURL(/specs-conflicts\?filter=-1$/);
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
});
