import {expect} from '@playwright/test';

import {gotoPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test('a forum moderator can reopen a topic and remove it from the section, updating its totals', async ({
  page,
  request,
}) => {
  const topic = {id: '57', themeId: '14', name: 'Identify this prototype', status: 'closed'};
  const changes = [];
  await page.route('**/api/v3/forums/topics?**', (r) =>
    r.fulfill({json: {items: topic.status === 'deleted' ? [] : [topic]}}),
  );
  await page.route('**/api/v3/forums/sections/14*', (r) =>
    r.fulfill({
      json: {
        id: '14',
        name: 'Vehicle identification',
        topicsCount: topic.status === 'deleted' ? 0 : 1,
        messagesCount: 0,
      },
    }),
  );
  await page.route('**/api/v3/forums/topics/57?**', (r) => {
    expect(new URL(r.request().url()).searchParams.get('expectedStatus')).toBe(topic.status);
    topic.status = r.request().postDataJSON().status;
    changes.push(topic.status);
    return r.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/forums/14');
  const row = page.getByRole('row').filter({hasText: topic.name});
  await row.getByRole('button', {name: 'open', exact: true}).click();
  await expect(row.getByRole('button', {name: 'close', exact: true})).toBeVisible();
  await row.getByRole('button', {name: /delete/i}).click();
  await expect(row).toHaveCount(0);
  await expect(page.getByText('Nothing found', {exact: true})).toBeVisible();
  expect(changes).toEqual(['normal', 'deleted']);
});

test('the specifications administrator retries inheritance refresh without leaving the vehicle', async ({
  page,
  request,
}) => {
  let attempts = 0,
    reads = 0;
  await page.route('**/api/v3/items/42?**', (r) => {
    reads++;
    return r.fulfill({json: {id: '42', nameHtml: 'Delta', itemTypeId: 'ITEM_TYPE_VEHICLE', engineItemId: '0'}});
  });
  await page.route('**/api/v3/items/42/inheritance-refresh', (r) =>
    ++attempts === 1 ? r.fulfill({status: 503, json: {}}) : r.fulfill({json: {}}),
  );
  await signIn(page, request, '/account/email', 'ui-admin');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/cars/specifications-editor?item_id=42&tab=admin');
  const refresh = page.getByRole('button', {name: 'Refresh inheritance'});
  await refresh.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  const before = reads;
  await refresh.click();
  await expect.poll(() => reads).toBeGreaterThan(before);
  await expect(refresh).toBeEnabled();
});

test('blocking and unblocking a profile can recover from a failed preference update', async ({page, request}) => {
  const changes = [];
  await page.route('**/api/v3/users/84/preferences', (r) =>
    r.fulfill({json: {blacklist: false, blockedByTarget: false, disableCommentsNotifications: false}}),
  );
  await page.route('**/api/v3/account/blacklist/84', (r) => {
    changes.push(r.request().method());
    return changes.length === 1 ? r.fulfill({status: 503, json: {}}) : r.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/users/test-photographer');
  const block = page.getByRole('button', {name: 'Add to blacklist'});
  await block.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await block.click();
  await page.getByRole('button', {name: 'Remove from blacklist'}).click();
  await expect(block).toBeVisible();
  expect(changes).toHaveLength(3);
});

test('cancelling an engine and enabling inheritance keep the two choices distinct', async ({page, request}) => {
  const car = {id: '42', nameHtml: 'Delta', itemTypeId: 'ITEM_TYPE_VEHICLE', engineItemId: '74', engineInherit: false};
  const changes = [];
  await page.route(/\/api\/v3\/items\/42(?:\?|$)/u, (r) => {
    if (r.request().method() === 'PATCH') {
      const change = r.request().postDataJSON();
      changes.push(change);
      if (changes.length === 1) return r.fulfill({status: 503, json: {}});
      Object.assign(car, change);
      return r.fulfill({json: {}});
    }
    return r.fulfill({json: car});
  });
  await page.route('**/api/v3/items/74?**', (r) => r.fulfill({json: {id: '74', nameHtml: 'Fire 1.2'}}));
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/cars/specifications-editor?item_id=42&tab=engine');
  const cancel = page.getByRole('button', {name: 'Cancel engine'});
  await cancel.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await cancel.click();
  await expect(page.getByText('[not selected]', {exact: true})).toBeVisible();
  const inherit = page.getByRole('button', {name: 'Inherit engine', exact: true});
  await inherit.click();
  await expect(inherit).toHaveCount(0);
  expect(changes).toEqual([
    {engineItemId: '0', engineInherit: false},
    {engineItemId: '0', engineInherit: false},
    {engineItemId: '0', engineInherit: true},
  ]);
});

test('a topic subscription can be retried without hiding its discussion', async ({page, request}) => {
  const calls = [];
  await page.route('**/discussions/*/57/subscription', (r) => {
    calls.push(r.request().method());
    return calls.length === 1 ? r.fulfill({status: 503, json: {}}) : r.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/forums/topic/57');
  const subscribe = page.getByRole('button', {name: 'Subscribe to new replies notifications'});
  await subscribe.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await subscribe.click();
  await page.getByRole('button', {name: 'Unsubscribe from notifications'}).click();
  await expect(subscribe).toBeVisible();
  expect(calls).toEqual(['PUT', 'PUT', 'DELETE']);
});

test('upload distinguishes permanent validation failures from files that can be retried or dismissed', async ({
  page,
  request,
}) => {
  const attempts = [];
  await page.route('**/api/picture', (r) => {
    const body = r.request().postData();
    attempts.push(body);
    return body.includes('broken.jpg')
      ? r.fulfill({status: 400, json: {invalid_params: {file: ['Unsupported picture data']}}})
      : r.fulfill({status: 503, json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload?item_id=42');
  await page
    .getByLabel('Image file')
    .setInputFiles(
      ['broken.jpg', 'pending.jpg'].map((name) => ({name, mimeType: 'image/jpeg', buffer: Buffer.from('fixture')})),
    );
  await page.getByRole('button', {name: 'send', exact: true}).click();
  await expect(page.getByText('Unsupported picture data', {exact: false})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Retry upload'})).toHaveCount(1);
  await page.getByRole('button', {name: 'Remove', exact: true}).click();
  await expect(page.getByRole('button', {name: 'Retry upload'})).toHaveCount(0);
  expect(attempts).toHaveLength(2);
});
