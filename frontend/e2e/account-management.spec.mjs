import {expect} from '@playwright/test';

import {gotoPage, test} from './browser.mjs';
import {signIn, signInWithForm} from './sign-in.mjs';

test.describe.configure({timeout: 75000});

const person = {id: '84', identity: 'test-photographer', name: 'Test Photographer', deleted: false};

for (const [section, endpoint, row, action] of [
  ['contacts', 'contacts', {contactUserId: person.id, user: person}, 'Remove from contacts'],
  ['blacklist', 'account/blacklist', person, 'Remove from blacklist'],
]) {
  test('removing the final entry from ' + section + ' shows the empty state', async ({page, request}) => {
    let deletes = 0,
      reads = 0;
    await page.route('**/api/v3/' + endpoint, (route) =>
      ++reads === 1
        ? route.fulfill({status: 503, json: {message: 'List unavailable'}})
        : route.fulfill({json: {items: [row]}}),
    );
    await page.route('**/api/v3/' + endpoint + '/84', (route) => {
      expect(route.request().method()).toBe('DELETE');
      if (++deletes === 1) return route.fulfill({status: 502, json: {}});
      return route.fulfill({json: {}});
    });
    await signIn(page, request, '/account/' + section);
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    const failure = page.getByRole('alert').filter({has: page.getByRole('button', {name: 'Refresh'})});
    await expect(failure).toContainText('List unavailable');
    await failure.getByRole('button', {name: 'Refresh'}).click();
    await expect(page.getByRole('heading', {name: person.name})).toBeVisible();
    await page.getByRole('button', {name: action}).click();
    await expect(page.getByRole('alert').filter({hasText: '502'})).toBeVisible();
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
  await signInWithForm(page, request, '/account/access');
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

test('profile contact and notification controls update independently of each other', async ({page, request}) => {
  await page.route('**/api/v3/users/84/preferences', (route) =>
    route.fulfill({json: {blacklist: false, blockedByTarget: false, disableCommentsNotifications: false}}),
  );
  await page.route('**/api/v3/contacts/84', (route) => route.fulfill({json: {}}));
  await page.route('**/api/v3/contacts', (route) => {
    expect(route.request().postDataJSON()).toEqual({contactUserId: '84'});
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/users/84/comment-notifications', (route) => {
    expect(route.request().method()).toBe('DELETE');
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/users/test-photographer');
  await page.getByRole('button', {name: 'Add to contacts'}).click();
  await expect(page.getByRole('button', {name: 'Remove from contacts'})).toBeVisible();
  await page.getByRole('button', {name: 'Disable comments notifications'}).click();
  await expect(page.getByRole('button', {name: 'Enable comments notifications'})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Remove from contacts'})).toBeEnabled();
});

test('retrying a personal message keeps its draft and reuses the initial request ID', async ({page, request}) => {
  await page.route('**/api/v3/users/84/preferences', (route) =>
    route.fulfill({json: {blacklist: false, blockedByTarget: false, disableCommentsNotifications: false}}),
  );
  const attempts = [];
  await page.route('**/api/v3/messaging/messages', (route) => {
    attempts.push(route.request().postDataJSON());
    return attempts.length === 1
      ? route.fulfill({status: 503, json: {message: 'Temporary failure'}})
      : route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/users/test-photographer');
  await page.getByRole('button', {name: 'Send personal message'}).click();
  const dialog = page.getByRole('dialog'),
    send = dialog.getByRole('button', {name: 'send', exact: true});
  await expect(send).toBeDisabled();
  await dialog.getByLabel('Message', {exact: true}).fill('  Who photographed the prototype?  ');
  await send.click();
  await expect.poll(() => attempts.length).toBe(1);
  await expect(dialog.getByLabel('Message', {exact: true})).toHaveValue('  Who photographed the prototype?  ');
  await send.click();
  await expect(dialog).toHaveCount(0);
  expect(attempts[0]).toMatchObject({
    message: {toUserId: '84', text: 'Who photographed the prototype?'},
    requestId: expect.any(String),
  });
  expect(attempts[1]).toEqual(attempts[0]);
});

test('saving social contacts advances the revision for the next visibility change', async ({page, request}) => {
  const patches = [];
  await page.route('**/api/v3/users/41?**', (route) => {
    patches.push({
      revision: new URL(route.request().url()).searchParams.get('expectedContactsRevision'),
      body: route.request().postDataJSON(),
    });
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/profile');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const editor = page.locator('app-account-contacts-editor');
  await editor.getByRole('button', {name: 'Add profile'}).click();
  await editor.getByLabel('link or username').fill('https://t.me/photographer');
  const save = editor.getByRole('button', {name: 'send'});
  await save.click();
  await expect(page.getByText('Data saved', {exact: true})).toBeVisible();
  await editor.getByRole('checkbox').check();
  await save.click();
  await expect.poll(() => patches.length).toBe(2);
  expect(patches[0]).toMatchObject({revision: '1', body: {contacts: [{platform: 'USER_CONTACT_PLATFORM_TELEGRAM'}]}});
  expect(patches[1]).toEqual({revision: '2', body: {contactsPublic: true}});
});

test('a failed avatar upload preserves the pending timezone setting', async ({page, request}) => {
  await page.route('**/api/v3/timezones', (route) => route.fulfill({json: {timezones: ['UTC', 'Europe/Rome']}}));
  await page.route('**/api/user/41/photo', (route) =>
    route.fulfill({status: 400, json: {invalid_params: {photo: {format: 'Unsupported picture format'}}}}),
  );
  let patch;
  await page.route('**/api/v3/users/41', (route) => {
    patch = route.request().postDataJSON();
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/profile');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const zone = page.getByLabel('Timezone');
  await zone.selectOption('Europe/Rome');
  await page
    .getByLabel('Photo', {exact: true})
    .setInputFiles({name: 'broken.png', mimeType: 'image/png', buffer: Buffer.from('invalid')});
  await expect(page.getByText('Unsupported picture format')).toBeVisible();
  await expect(zone).toHaveValue('Europe/Rome');
  await page.locator('form').filter({has: zone}).getByRole('button', {name: 'send'}).click();
  await expect(page.getByText('Data saved', {exact: true})).toBeVisible();
  expect(patch).toEqual({timezone: 'Europe/Rome'});
});

test('moderator can ban and unban a profile address, then remove its avatar after confirmation', async ({
  page,
  request,
}) => {
  const address = '192.0.2.84';
  const attempts = {ban: 0, unban: 0, avatar: 0};
  let blacklist = null,
    photo = {src: '/favicons/favicon-32x32.png'};
  await page.route('**/api/v3/users/lookup?**', (route) =>
    route.fulfill({
      json: {id: '84', identity: 'test-photographer', name: 'Test Photographer', lastIp: address, photo, contacts: []},
    }),
  );
  await page.route('**/api/v3/traffic/ip?**', (route) =>
    route.fulfill({json: {address, blacklist, rights: {addToBlacklist: true}}}),
  );
  await page.route('**/api/v3/traffic/blacklist', (route) => {
    expect(route.request().postDataJSON()).toEqual({ipAddress: address, period: 24, reason: 'Repeated spam'});
    if (++attempts.ban === 1) return route.fulfill({status: 503, json: {}});
    blacklist = {reason: 'Repeated spam', until: '2027-01-03T00:00:00Z'};
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/traffic/blacklist/' + address, (route) => {
    expect(route.request().method()).toBe('DELETE');
    if (++attempts.unban === 1) return route.fulfill({status: 409, json: {}});
    blacklist = null;
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/users/84/avatar', (route) => {
    expect(route.request().method()).toBe('DELETE');
    if (++attempts.avatar === 1) return route.fulfill({status: 502, json: {}});
    photo = null;
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/users/test-photographer');
  await page.getByLabel('For period').selectOption('24');
  await page.getByLabel('Reason', {exact: true}).fill('Repeated spam');
  const ban = page.getByRole('button', {name: 'Ban', exact: true});
  await ban.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(page.getByLabel('Reason', {exact: true})).toHaveValue('Repeated spam');
  await ban.click();
  await expect(page.getByText('That address is banned', {exact: false})).toContainText('Repeated spam');
  const unban = page.getByRole('button', {name: 'unban', exact: true});
  await unban.click();
  await expect(page.getByRole('alert').filter({hasText: '409'})).toBeVisible();
  await unban.click();
  await expect(page.getByRole('button', {name: 'Ban', exact: true})).toBeVisible();
  const remove = page.getByRole('button', {name: 'Delete user photo'});
  page.once('dialog', (dialog) => dialog.dismiss());
  await remove.click();
  await expect(page.locator('.user-photo img')).toBeVisible();
  page.once('dialog', (dialog) => dialog.accept());
  await remove.click();
  await expect(page.getByRole('alert').filter({hasText: '502'})).toBeVisible();
  await expect(page.locator('.user-photo img')).toBeVisible();
  page.once('dialog', (dialog) => dialog.accept());
  await remove.click();
  await expect(remove).toHaveCount(0);
  expect(photo).toBeNull();
});

test('contact validation ties a rejected username to its row even when an earlier row is blank', async ({
  page,
  request,
}) => {
  let writes = 0;
  await page.route('**/api/v3/users/41?**', (route) => {
    expect(route.request().postDataJSON().contacts).toEqual([
      {platform: 'USER_CONTACT_PLATFORM_TELEGRAM', username: writes ? 'archive_new' : 'archive_old'},
    ]);
    if (++writes === 1)
      return route.fulfill({
        status: 400,
        json: {
          code: 3,
          details: [
            {
              '@type': 'type.googleapis.com/google.rpc.BadRequest',
              fieldViolations: [{field: 'contacts[0]', description: 'Reserved handle'}],
            },
          ],
        },
      });
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/profile');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const editor = page.locator('app-account-contacts-editor');
  await editor.getByRole('button', {name: 'Add profile'}).click();
  await editor.getByRole('button', {name: 'Add profile'}).click();
  const field = editor.getByLabel('link or username').nth(1);
  await field.fill('archive_old');
  await expect(editor.getByText('Select a social network')).toBeVisible();
  await editor.getByRole('combobox').nth(1).selectOption('USER_CONTACT_PLATFORM_TELEGRAM');
  await field.fill('https://example.test/not-a-telegram-profile');
  await expect(editor.getByText('This link belongs to a different social network')).toBeVisible();
  await field.fill('https://t.me/');
  await expect(editor.getByText('This link is not a profile page')).toBeVisible();
  await field.fill('name with spaces');
  await expect(editor.getByText('This does not look like a valid username or profile link')).toBeVisible();
  await field.fill('@archive_old');
  const save = editor.getByRole('button', {name: 'send'});
  await save.click();
  await expect(editor.getByText('Reserved handle')).toBeVisible();
  await expect(field).toHaveAttribute('aria-invalid', 'true');
  await expect(editor.getByLabel('link or username').first()).toHaveAttribute('aria-invalid', 'false');
  await field.fill('//t.me/archive_new');
  await save.click();
  await expect(page.getByText('Data saved', {exact: true})).toBeVisible();
});
test('public profile renders supported social networks with accessible profile links', async ({page, request}) => {
  await page.route('**/api/v3/users/lookup?**', (route) =>
    route.fulfill({
      json: {
        id: '84',
        identity: 'test-photographer',
        name: 'Test Photographer',
        contacts: [
          {platform: 'USER_CONTACT_PLATFORM_TELEGRAM', username: 'archive'},
          {platform: 'USER_CONTACT_PLATFORM_YOUTUBE', username: '@archive'},
          {platform: 'USER_CONTACT_PLATFORM_UNSPECIFIED', username: 'obsolete'},
        ],
      },
    }),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/users/test-photographer');
  const links = page.locator('app-social-contact-list');
  await expect(links.getByRole('link')).toHaveCount(2);
  await expect(links.getByRole('link', {name: 'Telegram'})).toHaveAttribute('href', 'https://t.me/archive');
  await expect(links.getByRole('link', {name: 'YouTube'})).toHaveAttribute('href', /youtube\.com\/@archive$/);
});

test('uploading and removing a profile photo keeps unsaved settings and a rejected timezone can be corrected', async ({
  page,
  request,
}) => {
  await page.route('**/api/v3/timezones', (route) =>
    route.fulfill({json: {timezones: ['UTC', 'Europe/Rome', 'Europe/Paris']}}),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const photoPath = '/favicons/favicon-32x32.png';
  let img = null;
  await page.route('**/api/user/41/photo', async (route) => {
    const upload = route.request();
    expect(upload.method()).toBe('POST');
    const form = await new Response(upload.postDataBuffer(), {headers: upload.headers()}).formData();
    expect(form.get('photo').name).toBe('favicon-32x32.png');
    img = {src: photoPath};
    await route.fulfill({json: {}});
  });
  await page.route('**/api/v3/users/me?**', (route) => {
    if (new URL(route.request().url()).searchParams.get('fields.img') !== 'true') return route.fallback();
    return route.fulfill({json: {id: '41', name: 'ui-reader', timezone: 'UTC', language: 'en', img, contacts: []}});
  });
  await page.route('**/api/v3/users/41/avatar', (route) => {
    expect(route.request().method()).toBe('DELETE');
    img = null;
    return route.fulfill({json: {}});
  });
  const zones = [];
  await page.route('**/api/v3/users/41', (route) => {
    zones.push(route.request().postDataJSON().timezone);
    if (zones.length === 1)
      return route.fulfill({
        status: 400,
        json: {
          code: 3,
          details: [
            {
              '@type': 'type.googleapis.com/google.rpc.BadRequest',
              fieldViolations: [{field: 'timezone', description: 'Time zone unavailable'}],
            },
          ],
        },
      });
    return route.fulfill({json: {}});
  });
  await gotoPage(page, '/account/profile');
  const zone = page.getByLabel('Timezone');
  await zone.selectOption('Europe/Rome');
  const remove = page.getByRole('button', {name: 'Delete photo'});
  await expect(remove).toHaveCount(0);
  await page.getByLabel('Photo', {exact: true}).setInputFiles('src/favicons/favicon-32x32.png');
  const preview = page.locator(`app-account-profile img[src="${photoPath}"]`);
  await expect(preview).toBeVisible();
  await expect(zone).toHaveValue('Europe/Rome');
  await remove.click();
  await expect(remove).toHaveCount(0);
  await expect(preview).toHaveCount(0);
  expect(img).toBeNull();
  await expect(zone).toHaveValue('Europe/Rome');
  const save = page.locator('form').filter({has: zone}).getByRole('button', {name: 'send'});
  await save.click();
  await expect(page.getByText('Time zone unavailable')).toBeVisible();
  await zone.selectOption('Europe/Paris');
  await save.click();
  await expect.poll(() => zones).toEqual(['Europe/Rome', 'Europe/Paris']);
  await expect(page.getByText('Time zone unavailable')).toHaveCount(0);
});

for (const [folder, action] of [
  ['sent', 'Delete all sent messages'],
  ['system', 'Delete all system notifications'],
]) {
  test(
    'clearing the ' + folder + ' folder keeps its messages visible until deletion succeeds',
    async ({page, request}) => {
      let tries = 0;
      await page.route('**/api/v3/messaging/messages?**', (r) =>
        r.fulfill({
          json: {
            paginator: {totalItemCount: tries >= 2 ? 0 : 1, pageCount: 1, current: 1},
            items:
              tries >= 2
                ? []
                : [{id: '92', authorId: '0', toUserId: '0', text: 'Archive notification', canDelete: true}],
          },
        }),
      );
      await page.route('**/api/v3/messaging/folders/' + folder + '/messages?**', (r) => {
        expect(r.request().method()).toBe('DELETE');
        return ++tries === 1 ? r.fulfill({status: 503, json: {}}) : r.fulfill({json: {}});
      });
      await signIn(page, request, '/account/messages?folder=' + folder);
      await page.getByRole('button', {name: 'Reject non-essential'}).click();
      const clear = page.getByRole('button', {name: action});
      await clear.click();
      await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
      await expect(page.getByText('Archive notification', {exact: true})).toBeVisible();
      await clear.click();
      await expect(clear).toHaveCount(0);
      await expect(page.getByText('Archive notification', {exact: true})).toHaveCount(0);
    },
  );
}

test('the contact editor normalizes a bare YouTube channel ID and rejects a reserved GitHub page', async ({
  page,
  request,
}) => {
  let written;
  await page.route('**/api/v3/users/41?**', (r) => {
    written = r.request().postDataJSON().contacts;
    return r.fulfill({json: {}});
  });
  await signIn(page, request, '/account/profile');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const editor = page.locator('app-account-contacts-editor');
  await editor.getByRole('button', {name: 'Add profile'}).click();
  const field = editor.getByLabel('link or username').first();
  const platform = editor.getByRole('combobox').first();
  await platform.selectOption('USER_CONTACT_PLATFORM_GITHUB');
  await field.fill('github.com/about');
  await expect(editor.getByText('This link is not a profile page')).toBeVisible();
  await platform.selectOption('USER_CONTACT_PLATFORM_YOUTUBE');
  const id = 'UC' + 'Ab'.repeat(11);
  await field.fill(id);
  await editor.getByRole('button', {name: 'send'}).click();
  await expect(page.getByText('Data saved', {exact: true})).toBeVisible();
  expect(written).toEqual([{platform: 'USER_CONTACT_PLATFORM_YOUTUBE', username: 'channel/' + id}]);
});

test('a temporary failure preserves both visibility and the normalized profile for retry', async ({page, request}) => {
  const writes = [];
  await page.route('**/api/v3/users/41?**', (route) => {
    writes.push({body: route.request().postDataJSON(), query: new URL(route.request().url()).search});
    return writes.length === 1 ? route.fulfill({status: 503, json: {}}) : route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/profile');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const editor = page.locator('app-account-contacts-editor');
  await editor.getByRole('button', {name: 'Add profile'}).click();
  const field = editor.getByLabel('link or username');
  await field.fill('https://www.linkedin.com/in/Archive-Reader/');
  await expect(editor.getByRole('combobox')).toHaveValue('USER_CONTACT_PLATFORM_LINKEDIN');
  await expect(field).toHaveValue('archive-reader');
  const visibility = editor.getByRole('checkbox');
  await visibility.check();
  const send = editor.getByRole('button', {name: 'send'});
  await send.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(visibility).toBeChecked();
  await expect(field).toHaveValue('archive-reader');
  await send.click();
  await expect(page.getByText('Data saved', {exact: true})).toBeVisible();
  expect(writes).toHaveLength(2);
  expect(writes[1]).toEqual(writes[0]);
  expect(writes[1].body).toEqual({
    contacts: [{platform: 'USER_CONTACT_PLATFORM_LINKEDIN', username: 'archive-reader'}],
    contactsPublic: true,
  });
});

test('a reader opens a saved photographer from their contact list and removes the contact from the profile', async ({
  page,
  request,
}) => {
  const contact = {contactUserId: person.id, user: person};
  let saved = false;
  await page.route('**/api/v3/contacts', (route) => {
    if (route.request().method() === 'GET') return route.fulfill({json: {items: saved ? [contact] : []}});
    expect(route.request().method()).toBe('POST');
    expect(route.request().postDataJSON()).toEqual({contactUserId: person.id});
    saved = true;
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/contacts/84', (route) => {
    if (route.request().method() === 'DELETE') {
      saved = false;
      return route.fulfill({json: {}});
    }
    return saved ? route.fulfill({json: contact}) : route.fulfill({status: 404, json: {code: 5}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/users/test-photographer');
  const add = page.getByRole('button', {name: 'Add to contacts'});
  const remove = page.getByRole('button', {name: 'Remove from contacts'});
  await add.click();
  await expect(remove).toBeVisible();
  await gotoPage(page, '/account/contacts');
  await page.getByRole('heading', {name: person.name}).getByRole('link').click();
  await expect(page).toHaveURL(/\/users\/test-photographer$/u);
  await remove.click();
  await expect(add).toBeVisible();
  await gotoPage(page, '/account/contacts');
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
});

test('a reader opens the entire conversation from a new inbox message and replies to the same photographer', async ({
  page,
  request,
}) => {
  const incoming = {
    id: '21',
    authorId: '84',
    toUserId: '41',
    text: 'May I credit you for this photo?',
    canReply: true,
    allMessagesLink: true,
    dialogWithUserId: '84',
    dialogCount: 2,
  };
  let reply;
  await page.route('**/api/v3/messaging/messages?**', (route) => {
    const params = new URL(route.request().url()).searchParams;
    if (params.get('folder') === 'dialog') {
      expect(params.get('userId')).toBe('84');
      const earlier = {id: '20', authorId: '41', toUserId: '84', text: 'I found the original print.'};
      return route.fulfill({json: {items: reply ? [reply, incoming, earlier] : [incoming, earlier]}});
    }
    if (params.get('folder') === 'sent') return route.fulfill({json: {items: reply ? [reply] : []}});
    return route.fulfill({json: {items: [{...incoming, isNew: true}]}});
  });
  await page.route('**/api/v3/messaging/messages', (route) => {
    const {message} = route.request().postDataJSON();
    expect(message).toMatchObject({toUserId: '84', text: 'Yes, please credit the archive.'});
    reply = {...message, id: '22', authorId: '41'};
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/messages');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const row = page.locator('.message').filter({hasText: incoming.text});
  await expect(row.getByText('new', {exact: true})).toBeVisible();
  await row.getByRole('link', {name: 'entire dialog'}).click();
  await expect(page.getByText('I found the original print.', {exact: true})).toBeVisible();
  await row.getByRole('button', {name: 'reply', exact: true}).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Message', {exact: true}).fill('Yes, please credit the archive.');
  await dialog.getByRole('button', {name: 'send', exact: true}).click();
  await expect(dialog).toHaveCount(0);
  const sentReply = page.getByText('Yes, please credit the archive.', {exact: true});
  await expect(sentReply).toBeVisible();
  await page.locator('a[href="/account/messages?folder=sent"]').click();
  await expect(page.getByRole('heading', {name: /sent/i})).toBeVisible();
  await expect(sentReply).toBeVisible();
  await expect(row).toHaveCount(0);
});

test('an administrator confirms account removal and sees the updated public profile', async ({page, request}) => {
  let deleted = false;
  await page.route('**/api/v3/users/lookup?**', (route) =>
    route.fulfill({
      json: {
        id: '84',
        identity: 'test-photographer',
        name: deleted ? 'Former member' : 'Test Photographer',
        deleted,
        contacts: [],
      },
    }),
  );
  await page.route('**/api/v3/users/84/deletion', (route) => {
    expect(route.request().method()).toBe('POST');
    deleted = true;
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email', 'ui-admin');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/users/test-photographer');
  await expect(page.getByRole('button', {name: 'Send personal message'})).toBeVisible();
  page.once('dialog', async (dialog) => {
    expect(dialog.message()).toMatch(/confirm deletion/i);
    await dialog.accept();
  });
  await page.getByRole('button', {name: 'Delete user', exact: true}).click();
  await expect(page.getByRole('heading', {name: 'Former member'})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Send personal message'})).toHaveCount(0);
});

test('a reader replaces one saved social contact and keeps the remaining links private', async ({page, request}) => {
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const telegram = {platform: 'USER_CONTACT_PLATFORM_TELEGRAM', username: 'turin_archive'};
  let contacts = [telegram, {platform: 'USER_CONTACT_PLATFORM_GITHUB', username: 'archive-old'}];
  let revision = '12';
  await page.route('**/api/v3/users/me?**', (r) =>
    new URL(r.request().url()).searchParams.get('fields.contacts') === 'true'
      ? r.fulfill({
          json: {
            id: '41',
            name: 'ui-reader',
            contactsRevision: revision,
            contacts,
            contactsPublic: false,
            language: 'en',
            timezone: 'UTC',
          },
        })
      : r.fallback(),
  );
  await page.route('**/api/v3/users/41?**', (r) => {
    expect(new URL(r.request().url()).searchParams.get('expectedContactsRevision')).toBe('12');
    const body = r.request().postDataJSON();
    expect(body).toEqual({contacts: [telegram, {platform: 'USER_CONTACT_PLATFORM_YOUTUBE', username: '@archive'}]});
    contacts = body.contacts;
    revision = '13';
    return r.fulfill({json: {}});
  });
  await gotoPage(page, '/account/profile');
  const editor = page.locator('app-account-contacts-editor');
  await expect(editor.getByLabel('link or username').nth(1)).toHaveValue('archive-old');
  await editor.getByRole('button', {name: 'Remove', exact: true}).nth(1).click();
  await editor.getByRole('button', {name: 'Add profile'}).click();
  await editor.getByLabel('link or username').nth(1).fill('https://www.youtube.com/@archive');
  await editor.getByRole('button', {name: 'send'}).click();
  await expect(page.getByText('Data saved', {exact: true})).toBeVisible();
  await gotoPage(page, '/account/profile');
  await expect(editor.getByLabel('link or username').first()).toHaveValue('turin_archive');
  await expect(editor.getByLabel('link or username').nth(1)).toHaveValue('@archive');
  await expect(editor.getByRole('checkbox')).not.toBeChecked();
});
