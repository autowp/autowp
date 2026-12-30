import {expect} from '@playwright/test';

import {gotoPage, reloadPage, test} from './browser.mjs';
import {image, inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

test('a Keycloak moderator filters pictures, saves a crop and reopens it after reload', async ({page, request}) => {
  test.setTimeout(90000);
  const picture = inboxPicture('731');
  let crop = {left: 100, top: 50, width: 1000, height: 700};
  await page.route('**/api/v3/pictures/search', (route) => {
    const {statuses} = route.request().postDataJSON().options;
    return route.fulfill({json: {items: statuses?.includes('PICTURE_STATUS_INBOX') ? [picture] : [], paginator: null}});
  });
  await page.route('**/api/v3/pictures/lookup', (route) => {
    expect(route.request().postDataJSON().options.id).toBe(picture.id);
    return route.fulfill({
      json: {
        ...picture,
        image: {...image, cropLeft: crop.left, cropTop: crop.top, cropWidth: crop.width, cropHeight: crop.height},
      },
    });
  });
  await page.route('**/api/v3/pictures/731?**', (route) => {
    expect(route.request().method()).toBe('PATCH');
    const params = new URL(route.request().url()).searchParams;
    for (const [field, value] of Object.entries(crop)) expect(params.get('expectedCrop.' + field)).toBe(String(value));
    const patch = route.request().postDataJSON();
    expect(patch).toEqual({crop: {...crop, width: 800}});
    crop = patch.crop;
    return route.fulfill({json: {}});
  });

  await signIn(page, request, '/moder/pictures', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('.nav-pills').getByRole('link', {name: 'Inbox', exact: true}).click();
  await expect(page).toHaveURL(/status=inbox/);
  const card = page.locator('app-thumbnail').filter({hasText: picture.nameText});
  await card.getByRole('link', {name: 'Settings'}).click();
  await page.getByRole('link', {name: 'Crop area', exact: true}).click();
  const width = page.getByRole('spinbutton', {name: 'Width (px)'});
  await expect(width).toHaveValue('1000');
  await width.fill('800');
  await width.press('Tab');
  await page.getByRole('button', {name: 'Save changes'}).click();
  await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
  await reloadPage(page);
  await page.getByRole('link', {name: 'Crop area', exact: true}).click();
  await expect(width).toHaveValue('800');
  await expect(page.getByRole('spinbutton', {name: 'Left (px)'})).toHaveValue('100');
});

test('a Keycloak user applies a batch licence only to pictures already uploaded', async ({page, request}) => {
  test.setTimeout(90000);
  let nextId = 700;
  await page.route('**/api/v3/items/42?**', (route) => route.fulfill({json: {id: '42', nameHtml: 'Delta'}}));
  await page.route('**/api/picture', (route) => route.fulfill({status: 201, json: {id: String(++nextId)}}));
  await page.route('**/api/v3/pictures/lookup', (route) =>
    route.fulfill({json: inboxPicture(route.request().postDataJSON().options.id)}),
  );
  const updated = [];
  const firstUpdate = Promise.withResolvers();
  await page.route(/\/api\/v3\/pictures\/70[123]$/u, async (route) => {
    expect(route.request().method()).toBe('PATCH');
    expect(route.request().postDataJSON()).toEqual({
      license: 'PICTURE_LICENSE_CC0',
      sourceUrl: 'https://example.test/source',
    });
    updated.push(new URL(route.request().url()).pathname.split('/').pop());
    if (updated.length === 1) await firstUpdate.promise;
    await route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload?item_id=42');
  const upload = async (...names) => {
    await page
      .getByLabel('Image file')
      .setInputFiles(names.map((name) => ({name, mimeType: 'image/png', buffer: Buffer.from('local upload fixture')})));
    await page.getByRole('button', {name: 'send', exact: true}).click();
  };
  await upload('one.png', 'two.png');
  const grid = page.locator('app-inbox-pictures-grid');
  await expect(grid.locator('app-license-badge')).toHaveCount(2);
  await grid.getByLabel('Set licence on every photo:').selectOption('PICTURE_LICENSE_CC0');
  await grid.getByLabel('Source URL').fill('https://example.test/source');
  const apply = grid.getByRole('button', {name: 'Apply to all'}).last();
  try {
    await apply.click();
    await expect.poll(() => updated.length).toBe(1);
    await upload('later.png');
    await expect(grid.locator('app-license-badge')).toHaveCount(3);
  } finally {
    firstUpdate.resolve();
  }
  await expect(apply).toBeEnabled();
  expect(updated).toEqual(['701', '702']);
  await expect(grid.locator('app-license-badge').nth(2)).toContainText('All rights reserved', {ignoreCase: true});
});

test('saving photo credits and title independently preserves the pending licence source', async ({page, request}) => {
  const picture = {...inboxPicture('731'), takenDate: {year: 1980, month: 3, day: 1}};
  const patches = [];
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/731', (route) => {
    if (route.request().method() === 'PATCH') {
      patches.push(route.request().postDataJSON());
      return route.fulfill({json: {}});
    }
    return route.fulfill({json: {...picture, copyrightsTextId: 77}});
  });
  await signIn(page, request, '/moder/pictures/731', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const source = page.getByLabel('Source', {exact: true});
  await source.fill('https://example.test/credits');
  await page.getByLabel('Special name').fill('Factory archive');
  await page
    .locator('form')
    .filter({has: page.getByLabel('Special name')})
    .getByRole('button', {name: 'Submit'})
    .click();
  const credits = page.locator('.card').filter({has: page.locator('app-markdown-edit')});
  await credits.locator('textarea').fill('Photo by the museum');
  await credits.getByRole('button', {name: 'Submit'}).click();
  await expect(credits.getByRole('link', {name: 'History'})).toHaveAttribute('href', '/info/text/77');
  await expect(source).toHaveValue('https://example.test/credits');
  await page.locator('.card').filter({has: source}).getByRole('button', {name: 'Submit'}).click();
  await expect
    .poll(() => patches)
    .toEqual([
      {specialName: 'Factory archive'},
      {copyrights: 'Photo by the museum'},
      {sourceUrl: 'https://example.test/credits'},
    ]);
});

test('the owner can credit a public photo and subscribe to its discussion', async ({page, request}) => {
  const picture = {
    ...inboxPicture('9007199254740997'),
    identity: 'tx7abc',
    ownerId: '41',
    status: 'PICTURE_STATUS_ACCEPTED',
    license: 'PICTURE_LICENSE_UNKNOWN',
    previewLarge: image,
    votes: {positive: 0, negative: 0, value: 0},
  };
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/9007199254740997', (route) => {
    expect(route.request().postDataJSON()).toEqual({
      license: 'PICTURE_LICENSE_CC0',
      sourceUrl: 'https://example.test/credits',
    });
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/pictures/9007199254740997/votes/me', (route) => {
    expect(route.request().postDataJSON()).toEqual({value: 1});
    return route.fulfill({json: {positive: 1, negative: 0, value: 1}});
  });
  await page.route('**/subscription', (route) => route.fulfill({json: {}}));
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/picture/tx7abc');
  await page.locator('#picture-fill-license').selectOption('PICTURE_LICENSE_CC0');
  await page.getByLabel('Source URL', {exact: true}).fill('https://example.test/credits');
  await page.getByRole('button', {name: 'Save', exact: true}).click();
  await expect(page.locator('#picture-fill-license')).toHaveCount(0);
  await page
    .locator('button')
    .filter({has: page.locator('.vote-up')})
    .click();
  await expect(page.locator('.vote-up')).toHaveClass(/thumbs-up-fill/);
  await page
    .locator('button')
    .filter({has: page.locator('.bi-envelope-open')})
    .click();
  await expect(page.locator('app-picture button .bi-envelope')).toBeVisible();
});

test('a photo moderator can remove an author and restore the same person through the recent-item action', async ({
  page,
  request,
}) => {
  const photographer = {id: '85', itemTypeId: 'ITEM_TYPE_PERSON', nameHtml: 'Ada Photographer'};
  const photo = {...inboxPicture('731'), rights: {move: true}};
  const relation = {pictureId: '731', itemId: '85', item: photographer, type: 'PICTURE_ITEM_AUTHOR'};
  let linked = false;
  await page.route('**/api/v3/items/search', (route) => route.fulfill({json: {items: [photographer]}}));
  await page.route('**/api/v3/items/85?**', (route) => route.fulfill({json: photographer}));
  await page.route('**/api/v3/pictures/lookup', (route) =>
    route.fulfill({json: {...photo, pictureItems: {items: linked ? [relation] : []}}}),
  );
  await page.route('**/api/v3/pictures/731/items', (route) => {
    expect(route.request().postDataJSON()).toMatchObject({itemId: '85', type: 'PICTURE_ITEM_AUTHOR'});
    linked = true;
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/pictures/731/items/PICTURE_ITEM_AUTHOR/85', (route) => {
    expect(route.request().method()).toBe('DELETE');
    linked = false;
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures/731/move?show_authors=1', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'Ada Photographer'}).click();
  await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
  const row = page.getByRole('row').filter({has: page.getByRole('link', {name: 'Ada Photographer'})});
  await row.getByRole('button', {name: 'Delete'}).click();
  await expect(row).toHaveCount(0);
  await page.getByRole('button', {name: /add to \(author\).*Ada Photographer/}).click();
  await expect(row).toBeVisible();
});

test('changing photo moderation status can be retried after failure and restored from the deletion queue', async ({
  page,
  request,
}) => {
  const picture = {...inboxPicture('731'), rights: {accept: true, unaccept: true, delete: true, restore: true}};
  const attempts = [];
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/731', (route) => {
    const {status} = route.request().postDataJSON();
    attempts.push(status);
    if (attempts.length === 1) return route.fulfill({status: 503, json: {message: 'Change unavailable'}});
    picture.status = status;
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures/731', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const panel = page
    .locator('.card')
    .filter({has: page.locator('.badge')})
    .filter({hasText: /Not accepted|In delete queue|Accepted/});
  await panel.getByRole('button', {name: 'Accept', exact: true}).click();
  await expect.poll(() => attempts.length).toBe(1);
  await panel.getByRole('button', {name: 'Accept', exact: true}).click();
  await panel.getByRole('button', {name: 'Revoke acceptance'}).click();
  await panel.getByRole('button', {name: 'Delete', exact: true}).click();
  await expect(panel.getByText('In delete queue', {exact: true})).toBeVisible();
  await panel.getByRole('button', {name: 'Restore', exact: true}).click();
  await expect(panel.getByRole('button', {name: 'Accept', exact: true})).toBeVisible();
  expect(attempts).toEqual([
    'PICTURE_STATUS_ACCEPTED',
    'PICTURE_STATUS_ACCEPTED',
    'PICTURE_STATUS_INBOX',
    'PICTURE_STATUS_REMOVING',
    'PICTURE_STATUS_INBOX',
  ]);
});

test('photo moderation quick filters combine comments, missing links and a valid lower date bound', async ({
  page,
  request,
}) => {
  let search;
  const picture = inboxPicture('731');
  await page.route('**/api/v3/pictures/search', (route) => {
    search = route.request().postDataJSON();
    return route.fulfill({json: {items: search.options.commentTopic?.messagesGtZero ? [picture] : []}});
  });
  await signIn(page, request, '/moder/pictures?page=3', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('.nav-pills').getByRole('link', {name: 'Comments', exact: true}).click();
  await expect(page.locator('app-thumbnail')).toContainText(picture.nameText);
  await page.getByRole('link', {name: 'Not linked', exact: true}).click();
  await page.getByRole('link', {name: 'With coordinates', exact: true}).click();
  const date = page.getByLabel('Added from (date)');
  await date.fill('2026-02-30');
  await date.press('Tab');
  await expect(date).toHaveAttribute('aria-invalid', 'true');
  await date.fill('2026-02-28');
  await date.press('Tab');
  await expect(page).toHaveURL(/added_from=2026-02-28/);
  await expect
    .poll(() => search)
    .toMatchObject({
      page: 1,
      order: 'ORDER_COMMENTS',
      options: {
        addedFrom: {year: 2026, month: 2, day: 28},
        commentTopic: {messagesGtZero: true},
        hasNoPictureItem: true,
        hasPoint: true,
      },
    });
});

test('a stale crop reloads the winning rectangle and accepting it does not overwrite the other moderator', async ({
  page,
  request,
}) => {
  let width = 900,
    writes = 0;
  await page.route('**/api/v3/pictures/lookup', (r) =>
    r.fulfill({
      json: {...inboxPicture('731'), image: {...image, cropLeft: 100, cropTop: 50, cropWidth: width, cropHeight: 600}},
    }),
  );
  await page.route('**/api/v3/pictures/731?**', (r) => {
    expect(new URL(r.request().url()).searchParams.get('expectedCrop.width')).toBe('900');
    writes++;
    width = 650;
    return r.fulfill({status: 409, json: {code: 10, message: 'Crop changed'}});
  });
  await signIn(page, request, '/moder/pictures/731/crop', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const field = page.getByRole('spinbutton', {name: 'Width (px)'});
  await expect(field).toHaveValue('900');
  await field.fill('800');
  await field.press('Tab');
  const save = page.getByRole('button', {name: 'Save changes'});
  await save.click();
  await expect(field).toHaveValue('650');
  await save.click();
  await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
  expect(writes).toBe(1);
});

for (const [voteFilter, expectedVote, title] of [
  ['has accept votes', {voteGtZero: true}, 'Accepted by reviewer'],
  ['has delete votes', {voteLteZero: true}, 'Marked by reviewer'],
  ['has any', {}, 'Reviewed photograph'],
]) {
  test(
    'a moderator filters the replacement queue using the vote option “' + voteFilter + '”',
    async ({page, request}) => {
      const photo = {...inboxPicture('731'), nameText: title, nameHtml: title};
      await page.route('**/api/v3/pictures/search', (route) => {
        const {options} = route.request().postDataJSON();
        const votes = options.pictureModerVote;
        const matches =
          votes &&
          !!votes.voteGtZero === !!expectedVote.voteGtZero &&
          !!votes.voteLteZero === !!expectedVote.voteLteZero &&
          options.replacePicture &&
          options.hasNoComments;
        return route.fulfill({json: {items: matches ? [photo] : []}});
      });
      await signIn(page, request, '/moder/pictures?status=inbox', 'ui-moder');
      await page.getByRole('button', {name: 'Reject non-essential'}).click();
      for (const [filter, option] of [
        ['Replacement', 'replaces'],
        ['Comments', 'has no'],
        ['Votes', voteFilter],
      ]) {
        await page.getByRole('button', {name: new RegExp('^' + filter + ':')}).click();
        await page.getByRole('link', {name: option, exact: true}).click();
      }
      await expect(page.locator('app-thumbnail')).toContainText(title);
      await reloadPage(page);
      await expect(page.locator('app-thumbnail')).toContainText(title);
      await expect(page.getByRole('button', {name: 'Votes: ' + voteFilter})).toBeVisible();
    },
  );
}

test('a moderator narrows similar pictures by publication status and licence and then resumes sorting by size', async ({
  page,
  request,
}) => {
  const names = ['Suggested pair', 'Published pair', 'Reserved pair', 'Highest resolution'];
  await page.route('**/api/v3/pictures/search', (route) => {
    const {options, order, fields} = route.request().postDataJSON();
    let name;
    if (order === 'ORDER_DF_DISTANCE_SIMILARITY') {
      expect(fields.dfDistance.limit).toBe(1);
      if (options.statuses?.includes('PICTURE_STATUS_ACCEPTED')) {
        expect(options.dfDistance.dstPicture.statuses).toEqual(options.statuses);
        name = options.licenses?.includes('PICTURE_LICENSE_ALL_RIGHTS_RESERVED') ? names[2] : names[1];
      } else name = names[0];
    } else if (order === 'ORDER_RESOLUTION_DESC') name = names[3];
    return route.fulfill({json: {items: name ? [{...inboxPicture('731'), nameText: name, nameHtml: name}] : []}});
  });
  await signIn(page, request, '/moder/pictures', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const similar = page.getByRole('link', {name: 'Similar', exact: true});
  await similar.click();
  const card = page.locator('app-thumbnail');
  await expect(card).toContainText(names[0]);
  await page.getByRole('button', {name: /Status:/}).click();
  await page.getByRole('link', {name: 'accepted', exact: true}).click();
  await expect(card).toContainText(names[1]);
  await page.getByRole('button', {name: /License:/}).click();
  await page.getByRole('link', {name: 'all rights reserved', exact: true}).click();
  await expect(card).toContainText(names[2]);
  await similar.click();
  await page.getByRole('button', {name: /Order by:/}).click();
  await page.getByRole('link', {name: 'Resolution (large)', exact: true}).click();
  await expect(card).toContainText(names[3]);
  await expect(page.getByRole('button', {name: /License: all rights reserved/i})).toBeVisible();
});

test('undoing a batch photographer choice leaves later uploads awaiting an explicit credit', async ({
  page,
  request,
}) => {
  const waiting = Promise.withResolvers();
  const links = new Set();
  let next = 700;
  await page.route('**/api/v3/items/42?**', (r) => r.fulfill({json: {id: '42', nameHtml: 'Delta'}}));
  await page.route('**/api/picture', (r) => r.fulfill({status: 201, json: {id: String(++next)}}));
  await page.route('**/api/v3/pictures/lookup', async (r) => {
    const id = r.request().postDataJSON().options.id;
    if (id === '703') await waiting.promise;
    return r.fulfill({
      json: {...inboxPicture(id), authorSuggestions: [{itemId: '85', item: {nameHtml: 'Ada Photographer'}}]},
    });
  });
  await page.route(/\/pictures\/(70[123])\/items(?:\/PICTURE_ITEM_AUTHOR\/85)?$/u, (r) => {
    const id = new URL(r.request().url()).pathname.split('/')[4];
    if (r.request().method() === 'DELETE') links.delete(id);
    else {
      expect(r.request().postDataJSON()).toMatchObject({type: 'PICTURE_ITEM_AUTHOR', itemId: '85'});
      links.add(id);
    }
    return r.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload?item_id=42');
  const grid = page.locator('app-inbox-pictures-grid');
  await page
    .getByLabel('Image file')
    .setInputFiles(
      ['one', 'two', 'three'].map((name) => ({name: name + '.jpg', mimeType: 'image/jpeg', buffer: Buffer.from(name)})),
    );
  await page.getByRole('button', {name: 'send', exact: true}).click();
  try {
    await expect(grid.locator('app-thumbnail')).toHaveCount(2);
    await grid.getByRole('button', {name: 'Ada Photographer'}).first().click();
    await expect(grid.getByText(/applied to 1 more photos/)).toBeVisible();
    await grid.getByRole('button', {name: 'Undo'}).click();
    await expect.poll(() => [...links]).toEqual(['701']);
  } finally {
    waiting.resolve();
  }
  await expect(grid.locator('app-thumbnail')).toHaveCount(3);
  await expect(grid.getByRole('button', {name: 'Ada Photographer'})).toHaveCount(2);
  expect([...links]).toEqual(['701']);
});
