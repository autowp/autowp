import {expect} from '@playwright/test';

import {gotoPage, test} from './browser.mjs';
import {inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

async function open(page, request, path) {
  await signIn(page, request, path, 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
}

test('moderator can ban and unban one address and remove its whitelist entry', async ({page, request}) => {
  const ip = '192.0.2.83';
  let ban = null;
  let listed = false;
  const attempted = new Set();
  await page.route('**/api/v3/traffic/top', (route) =>
    route.fulfill({json: {items: [{ipAddress: ip, count: 75, ban, inWhitelist: listed}]}}),
  );
  await page.route('**/api/v3/traffic/blacklist', (route) => {
    expect(route.request().postDataJSON()).toMatchObject({ipAddress: ip, period: 240});
    if (!attempted.has('ban')) {
      attempted.add('ban');
      return route.fulfill({status: 503, json: {}});
    }
    ban = {reason: 'Traffic review'};
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/traffic/blacklist/' + ip, (route) => {
    expect(route.request().method()).toBe('DELETE');
    if (!attempted.has('unban')) {
      attempted.add('unban');
      return route.fulfill({status: 502, json: {}});
    }
    ban = null;
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/traffic/whitelist*', (route) => {
    if (route.request().method() === 'POST') {
      expect(route.request().postDataJSON().ipAddress).toBe(ip);
      if (!attempted.has('whitelist')) {
        attempted.add('whitelist');
        return route.fulfill({status: 504, json: {}});
      }
      listed = true;
    }
    return route.fulfill({json: {items: listed ? [{ipAddress: ip, description: 'Test archive'}] : []}});
  });
  await page.route('**/api/v3/traffic/whitelist/' + ip, (route) => {
    expect(route.request().method()).toBe('DELETE');
    listed = false;
    return route.fulfill({json: {}});
  });
  await open(page, request, '/moder/traffic');
  await page.getByRole('button', {name: 'Ban', exact: true}).click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await page.getByRole('button', {name: 'Ban', exact: true}).click();
  await expect(page.getByText('Traffic review', {exact: false})).toBeVisible();
  await page.getByRole('button', {name: 'unban', exact: true}).click();
  await expect(page.getByRole('alert').filter({hasText: '502'})).toBeVisible();
  await page.getByRole('button', {name: 'unban', exact: true}).click();
  await expect(page.getByRole('button', {name: 'Ban', exact: true})).toBeVisible();
  await page.getByRole('button', {name: 'Whitelist'}).click();
  await expect(page.getByRole('alert').filter({hasText: '504'})).toBeVisible();
  await page.getByRole('button', {name: 'Whitelist'}).click();
  await expect(page.getByRole('button', {name: 'Whitelist'})).toHaveCount(0);
  await page.getByRole('link', {name: 'Whitelist', exact: true}).click();
  await page.getByRole('row').filter({hasText: ip}).getByRole('button', {name: 'Delete'}).click();
  await expect(page.getByRole('cell', {name: 'Nothing found'})).toBeVisible();
});

test('a concurrent perspective edit reloads the winning value before the moderator retries', async ({
  page,
  request,
}) => {
  const item = {itemId: '42', pictureId: '731', type: 'PICTURE_ITEM_CONTENT', item: {id: '42', nameHtml: 'Delta'}};
  let perspectiveId = 1;
  const previous = [];
  await page.route('**/api/v3/pictures/perspectives', (route) =>
    route.fulfill({json: {items: [1, 2, 3].map((id) => ({id, name: 'perspective/test-' + id}))}}),
  );
  await page.route('**/api/v3/pictures/lookup', (route) =>
    route.fulfill({json: {...inboxPicture('731'), pictureItems: {items: [{...item, perspectiveId}]}}}),
  );
  await page.route('**/api/v3/pictures/731/items/PICTURE_ITEM_CONTENT/42?**', (route) => {
    previous.push(new URL(route.request().url()).searchParams.get('expectedPerspectiveId'));
    if (previous.length === 1) {
      perspectiveId = 3;
      return route.fulfill({status: 409, json: {code: 10, message: 'Perspective changed'}});
    }
    perspectiveId = route.request().postDataJSON().perspectiveId;
    return route.fulfill({json: {}});
  });
  await open(page, request, '/moder/pictures/731');
  const select = page.getByRole('combobox', {name: 'Perspective', exact: true});
  await expect(select).toHaveValue('1');
  await select.selectOption('2');
  await expect(select).toHaveValue('3');
  await select.selectOption('2');
  await expect.poll(() => perspectiveId).toBe(2);
  expect(previous).toEqual(['1', '3']);
});

test('the alphabetical vehicle list and large groups link to the corresponding editor', async ({page, request}) => {
  const car = {id: '42', nameHtml: 'Lancia Delta', childsCount: 127};
  await page.route('**/api/v3/catalogue/vehicle-initials', (route) =>
    route.fulfill({json: {latin: ['L'], cyrillic: [], han: [], numbers: [], other: []}}),
  );
  await page.route('**/api/v3/items/search', (route) => {
    const {options, order} = route.request().postDataJSON();
    return route.fulfill({json: {items: options?.nameFirstChar === 'L' || order === 'CHILDS_COUNT' ? [car] : []}});
  });
  await open(page, request, '/moder/items/alpha');
  await page.getByRole('link', {name: 'L', exact: true}).click();
  await expect(page.getByRole('link', {name: 'Lancia Delta'})).toHaveAttribute('href', '/moder/items/item/42');
  await gotoPage(page, '/moder/items/too-big');
  await expect(page.getByRole('row').filter({hasText: 'Lancia Delta'})).toContainText('127');
});

test('moderation statistics expose both the measured count and the population', async ({page, request}) => {
  await page.route('**/api/v3/catalogue/statistics', (route) =>
    route.fulfill({json: {values: [{name: 'moder/statistics/vehicles-with-4-or-more-photos', value: 24, total: 92}]}}),
  );
  await open(page, request, '/moder/stat');
  await expect(page.getByRole('heading', {name: 'Vehicles with 4 or more photos'})).toBeVisible();
  await expect(page.getByText('24 / 92')).toBeVisible();
});

test('a custom moderator vote keeps its reason after a failed save and can become a reusable template', async ({
  page,
  request,
}) => {
  const picture = {...inboxPicture('731'), moderVoted: false};
  const votes = [];
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/731/moderator-votes/me', (route) => {
    if (route.request().method() === 'DELETE') {
      picture.moderVoted = false;
      return route.fulfill({json: {}});
    }
    const body = route.request().postDataJSON();
    votes.push(body);
    if (votes.length === 1) return route.fulfill({status: 503, json: {message: 'Try again'}});
    picture.moderVoted = true;
    return route.fulfill({json: {template: {id: '94', message: body.reason, vote: body.vote}}});
  });
  await open(page, request, '/moder/pictures/731');
  const vote = page.locator('app-picture-moder-vote');
  await vote.getByRole('button', {name: 'Want accept'}).click();
  await vote.getByRole('button', {name: 'Custom …'}).click();
  const dialog = page.getByRole('dialog');
  const send = dialog.getByRole('button', {name: 'Send'});
  await expect(send).toBeDisabled();
  await dialog.getByLabel('Reason').fill('Archive verified');
  await dialog.getByLabel('Save as template').check();
  await send.click();
  await expect.poll(() => votes.length).toBe(1);
  await send.click();
  await expect(dialog).toHaveCount(0);
  expect(votes[1]).toEqual({vote: 1, reason: 'Archive verified', save: true});
  await vote.getByRole('button', {name: 'Cancel my vote'}).click();
  await vote.getByRole('button', {name: 'Want accept'}).click();
  await expect(vote.getByRole('button', {name: 'Archive verified'})).toBeVisible();
});

test('bulk photo acceptance retains just the failed selection for retry', async ({page, request}) => {
  const photos = ['731', '732'].map(inboxPicture);
  await page.route('**/api/v3/pictures/search', (route) => route.fulfill({json: {items: photos}}));
  const attempts = [];
  await page.route(/\/api\/v3\/pictures\/73[12]$/u, (route) => {
    const id = route.request().url().split('/').pop();
    expect(route.request().postDataJSON()).toEqual({status: 'PICTURE_STATUS_ACCEPTED'});
    attempts.push(id);
    return id === '732' && attempts.filter((it) => it === id).length === 1
      ? route.fulfill({status: 503, json: {message: 'Try again'}})
      : route.fulfill({json: {}});
  });
  await open(page, request, '/moder/pictures');
  const buttons = page.locator('app-thumbnail button[aria-pressed]');
  await buttons.nth(0).click();
  await buttons.nth(1).click();
  const accept = page.getByRole('button', {name: 'Accept', exact: true});
  await accept.click();
  await expect(buttons.nth(0)).toHaveAttribute('aria-pressed', 'false');
  await expect(buttons.nth(1)).toHaveAttribute('aria-pressed', 'true');
  await accept.click();
  await expect(accept).toBeDisabled();
  await expect(buttons.nth(1)).toHaveAttribute('aria-pressed', 'false');
  expect(attempts.filter((id) => id === '731')).toHaveLength(1);
  expect(attempts.filter((id) => id === '732')).toHaveLength(2);
});

test('bulk attribution can replace an existing credit and add a missing one without losing sources', async ({
  page,
  request,
}) => {
  const photos = ['731', '732'].map(inboxPicture);
  photos[0].pictureItems = {items: [{itemId: '80'}]};
  const author = {id: '83', nameHtml: 'Ada Rossi', nameText: 'Ada Rossi'};
  await page.route('**/api/v3/pictures/search', (r) => r.fulfill({json: {items: photos}}));
  await page.route('**/api/v3/items/search', (r) => r.fulfill({json: {items: [author]}}));
  const links = [];
  await page.route('**/pictures/731/items/PICTURE_ITEM_AUTHOR/80/transfer', (r) => {
    links.push(r.request().postDataJSON().newItemId);
    return r.fulfill({json: {}});
  });
  await page.route('**/pictures/732/items', (r) => {
    links.push(r.request().postDataJSON().itemId);
    return r.fulfill({json: {}});
  });
  await open(page, request, '/moder/pictures');
  const buttons = page.locator('app-thumbnail button[aria-pressed]');
  await buttons.nth(0).click();
  await buttons.nth(1).click();
  await page.getByRole('button', {name: /Set licence, source, author/}).click();
  const dialog = page.getByRole('dialog');
  const search = dialog.getByLabel('Person');
  await search.fill('Ada');
  await dialog.getByRole('option', {name: 'Ada Rossi'}).click();
  await expect(dialog.getByRole('alert')).toContainText('1');
  await dialog.getByRole('button', {name: 'leave as is instead'}).click();
  await search.fill('Rossi');
  await dialog.getByRole('option', {name: 'Ada Rossi'}).click();
  await dialog.getByRole('button', {name: /Apply/}).click();
  await expect(dialog).toHaveCount(0);
  expect(links).toEqual(['83', '83']);
});

test('moderator menu retries unavailable counters and reuses fresh results on reopening', async ({page, request}) => {
  let reads = 0;
  await page.route('**/api/v3/moderation/summary', (route) => {
    reads++;
    if (reads === 1) return route.fulfill({status: 503, json: {message: 'Counting unavailable'}});
    return route.fulfill({json: {inbox: reads === 2 ? 17 : 18, reports: 2, attention: 0, objections: 3}});
  });
  await open(page, request, '/account/email');
  const menu = page.locator('app-moder-menu');
  const toggle = menu.getByRole('button', {name: 'Moderator menu'});
  expect(reads).toBe(0);
  await toggle.click();
  await expect(menu.getByRole('alert')).toContainText('Counting unavailable');
  await menu.getByRole('button', {name: 'Refresh'}).click();
  await expect(menu.getByRole('link', {name: 'Inbox 17'})).toBeVisible();
  await expect(menu.getByRole('link', {name: 'Content reports 2'})).toHaveAttribute('href', '/moder/content-reports');
  await toggle.click();
  await toggle.click();
  await expect(menu.getByRole('link', {name: 'Inbox 17'})).toBeVisible();
  expect(reads).toBe(2);
  await toggle.click();
  await page.clock.setFixedTime(new Date(Date.now() + 61000));
  await toggle.click();
  await expect(menu.getByRole('link', {name: 'Inbox 18'})).toBeVisible();
  expect(reads).toBe(3);
});

test('a moderator lifts individual IPv4 and IPv6 bans without lifting the surrounding network ban', async ({
  page,
  request,
}) => {
  const networks = ['192.0.2.0/24', '192.0.2.9/32', '2001:db8::17/128'];
  const remaining = new Set(networks);
  await page.route('**/api/v3/traffic/networks', (r) =>
    r.fulfill({
      json: {
        items: [
          {
            network: networks[0],
            addresses: 2,
            count: 11,
            bans: Array.from(remaining, (network) => ({network, ban: {reason: 'Reviewed'}})),
          },
        ],
      },
    }),
  );
  await page.route('**/api/v3/traffic/blacklist/*', (r) => {
    expect(r.request().method()).toBe('DELETE');
    const ip = decodeURIComponent(new URL(r.request().url()).pathname.split('/').pop());
    remaining.delete(ip + (ip.includes(':') ? '/128' : '/32'));
    return r.fulfill({json: {}});
  });
  await open(page, request, '/moder/traffic?view=networks');
  for (const network of networks.slice(1)) {
    const entry = page.locator('.mb-2').filter({has: page.getByText(network, {exact: true})});
    await entry.getByRole('button', {name: 'unban'}).click();
    await expect(page.locator('code').filter({hasText: network})).toHaveCount(0);
    await expect(page.getByText(networks[0], {exact: true}).last()).toBeVisible();
  }
  expect([...remaining]).toEqual([networks[0]]);
});

test('a reviewer records a removal recommendation while preserving drafts on the photo card', async ({
  page,
  request,
}) => {
  const picture = {
    ...inboxPicture('731'),
    takenDate: {year: 1987, month: 7, day: 1},
    pictureModerVotes: {items: [{userId: '84', vote: 1, reason: 'Original print checked'}]},
  };
  await page.route('**/api/v3/pictures/lookup', (r) => r.fulfill({json: picture}));
  await page.route('**/api/v3/users?**', (r) =>
    r.fulfill({
      json: {
        items: [
          {id: '84', name: 'Print historian', identity: 'historian'},
          {id: '41', name: 'Current reviewer', identity: 'reviewer'},
        ],
      },
    }),
  );
  await page.route('**/api/v3/moderation/vote-templates', (r) =>
    r.fulfill({json: {items: [{id: '95', message: 'Duplicate scan', vote: -1}]}}),
  );
  await page.route('**/api/v3/pictures/731/moderator-votes/me', (r) => {
    const {vote, reason} = r.request().postDataJSON();
    expect({vote, reason}).toEqual({vote: -1, reason: 'Duplicate scan'});
    picture.moderVoted = true;
    picture.pictureModerVotes.items.push({userId: '41', vote, reason});
    return r.fulfill({json: {}});
  });
  await open(page, request, '/moder/pictures/731');
  const votes = page.locator('app-picture-moder-vote');
  await expect(votes.getByRole('link', {name: 'Print historian'})).toHaveAttribute('href', '/users/historian');
  const name = page.getByLabel('Special name');
  const year = page.getByLabel('Date of photo');
  const source = page.getByLabel('Source', {exact: true});
  const licence = page.getByLabel('Licence', {exact: true});
  const credit = page.locator('app-markdown-edit textarea');
  await name.fill('Museum acquisition');
  await year.fill('1988');
  await source.fill('https://archive.example/scan');
  await licence.selectOption('PICTURE_LICENSE_CC_BY');
  await credit.fill('From the Turin collection');
  await votes.getByRole('button', {name: 'Want delete'}).click();
  await votes.getByRole('button', {name: 'Duplicate scan'}).click();
  await expect(votes.getByRole('listitem').filter({hasText: 'Duplicate scan'})).toContainText('Current reviewer');
  await expect(votes.getByText('Original print checked')).toBeVisible();
  await expect(name).toHaveValue('Museum acquisition');
  await expect(year).toHaveValue('1988');
  await expect(source).toHaveValue('https://archive.example/scan');
  await expect(licence).toHaveValue('PICTURE_LICENSE_CC_BY');
  await expect(credit).toHaveValue('From the Turin collection');
});
