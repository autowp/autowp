import {expect} from '@playwright/test';

import {gotoPage, test} from './browser.mjs';
import {inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

test('retrying a thumbnail card after a successful upload never reposts the accepted file', async ({page, request}) => {
  const uploads = [];
  let reads = 0;
  await page.route('**/api/picture', (route) => {
    uploads.push(route.request().postData());
    return uploads.length === 1
      ? route.fulfill({status: 503, json: {message: 'Storage unavailable'}})
      : route.fulfill({status: 201, json: {id: '731'}});
  });
  await page.route('**/api/v3/pictures/lookup', (route) => {
    reads++;
    return reads === 1
      ? route.fulfill({status: 503, json: {message: 'Preview unavailable'}})
      : route.fulfill({json: inboxPicture('731')});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload?item_id=42');
  await page.getByLabel('Note', {exact: true}).fill('Taken in Turin');
  await page
    .getByLabel('Image file')
    .setInputFiles({name: 'turin.jpg', mimeType: 'image/jpeg', buffer: Buffer.from('fixture')});
  await page.getByRole('button', {name: 'send', exact: true}).click();
  await page.getByRole('button', {name: 'Retry upload'}).click();
  const file = page.locator('.my-2').filter({has: page.getByRole('alert'), hasText: 'turin.jpg'});
  await expect(file).toContainText('Preview unavailable');
  await file.getByRole('button').click();
  await expect(page.locator('app-inbox-pictures-grid')).toContainText('Test photo 731');
  expect(uploads).toHaveLength(2);
  const keys = uploads.map((body) => body.match(/name="request_id"\r\n\r\n([^\r]+)/u)?.[1]);
  expect(keys[0]).toBeTruthy();
  expect(keys[1]).toBe(keys[0]);
  expect(uploads[1]).toContain('Taken in Turin');
});

test('photo file maintenance refreshes the repaired image and can retry a server failure', async ({page, request}) => {
  const picture = {...inboxPicture('731'), rights: {crop: true, flop: true, normalize: true}};
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  const actions = [
    ['Normalize', 'normalization'],
    ['Flop', 'horizontal-flip'],
    ['Repair all files', 'repair'],
    ['Rebuild files names', 'filename-correction'],
  ];
  const attempts = {};
  for (const [, endpoint] of actions) {
    await page.route('**/api/v3/pictures/731/' + endpoint, (route) => {
      expect(route.request().method()).toBe('POST');
      attempts[endpoint] = (attempts[endpoint] ?? 0) + 1;
      if (attempts[endpoint] === 1) return route.fulfill({status: 503, json: {message: 'File unavailable'}});
      picture.image = {...picture.image, src: '/favicons/favicon-32x32.png?revision=' + endpoint};
      return route.fulfill({json: {}});
    });
  }
  await signIn(page, request, '/moder/pictures/731', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  for (const [name, endpoint] of actions) {
    const button = page.getByRole('button', {name, exact: true});
    await button.click();
    await expect.poll(() => attempts[endpoint]).toBe(1);
    await expect(button).toBeEnabled();
    await button.click();
    await expect(
      page.getByRole('link', {name: '/favicons/favicon-32x32.png?revision=' + endpoint, exact: true}),
    ).toBeVisible();
  }
});

test('included and excluded catalogue filters can be selected and cleared independently', async ({page, request}) => {
  const models = [
    {id: '42', nameHtml: 'Lancia Delta', nameText: 'Lancia Delta'},
    {id: '43', nameHtml: 'Saab 600', nameText: 'Saab 600'},
  ];
  await page.route('**/api/v3/items/search', (route) => {
    const {options} = route.request().postDataJSON();
    return route.fulfill({
      json: {items: models.filter((item) => item.id === options.id || options.name?.includes(item.nameText))},
    });
  });
  let options;
  await page.route('**/api/v3/pictures/search', (route) => {
    options = route.request().postDataJSON().options;
    return route.fulfill({json: {items: []}});
  });
  await signIn(page, request, '/moder/pictures', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('combobox', {name: 'Item', exact: true}).fill('#42');
  await page.getByRole('option', {name: 'Lancia Delta'}).click();
  await page.getByRole('combobox', {name: 'Exclude item'}).fill('Saab 600');
  await page.getByRole('option', {name: 'Saab 600'}).click();
  await expect
    .poll(() => options?.pictureItem)
    .toMatchObject({itemParentCacheAncestor: {parentId: '42'}, excludeAncestorOrSelfId: '43'});
  await page.getByRole('button', {name: 'Remove Item', exact: true}).click();
  await expect.poll(() => options?.pictureItem?.itemParentCacheAncestor?.parentId).toBeUndefined();
  expect(options.pictureItem.excludeAncestorOrSelfId).toBe('43');
});

test('a stale replacement decision reloads the photo and removes both decision buttons', async ({page, request}) => {
  const picture = {
    ...inboxPicture('731'),
    takenDate: {year: 1980, month: 7, day: 1},
    replaceable: {id: '730', identity: 'original'},
    rights: {accept: true},
  };
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/731/replacement/acceptance', (route) => {
    expect(route.request().method()).toBe('PUT');
    picture.replaceable = null;
    return route.fulfill({status: 400, json: {code: 9, message: 'Already resolved'}});
  });
  await signIn(page, request, '/moder/pictures/731', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await expect(page.getByRole('link', {name: '/picture/original'})).toHaveAttribute('href', '/picture/original');
  const year = page.getByLabel('Date of photo');
  await year.fill('1981');
  await page.getByLabel('Day', {exact: true}).selectOption('9');
  await page.getByRole('button', {name: 'Accept and remove double'}).click();
  await expect(page.getByRole('button', {name: 'Cancel replacement'})).toHaveCount(0);
  await expect(page.getByRole('heading', {name: 'Replacement', exact: true})).toHaveCount(0);
  await expect(year).toHaveValue('1981');
  await expect(page.getByLabel('Day', {exact: true})).toHaveValue('9');
});

test('moderation bookmarks restore compound filters and quick links replace the whole filter set', async ({
  page,
  request,
}) => {
  let search;
  await page.route('**/api/v3/pictures/search', (route) => {
    search = route.request().postDataJSON();
    return route.fulfill({json: {items: []}});
  });
  await signIn(
    page,
    request,
    '/moder/pictures?status=custom1&comments=false&replace=false&copyrights=true&license=pd&gps=1&added_from=2026-03-15',
    'ui-moder',
  );
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await expect
    .poll(() => search?.options)
    .toMatchObject({
      hasNoComments: true,
      hasNoReplacePicture: true,
      hasCopyrights: true,
      hasPoint: true,
      licenses: ['PICTURE_LICENSE_PUBLIC_DOMAIN'],
      addedFrom: {year: 2026, month: 3, day: 15},
    });
  const quick = page.locator('app-moder-pictures .nav-pills');
  await quick.getByRole('link', {name: 'Comments', exact: true}).click();
  await expect.poll(() => search?.options.commentTopic).toMatchObject({messagesGtZero: true});
  expect(search.options.hasNoReplacePicture).toBeFalsy();
  await quick.getByRole('link', {name: 'Replaces'}).click();
  await expect.poll(() => search?.options).toMatchObject({replacePicture: {}, statuses: ['PICTURE_STATUS_INBOX']});
  await quick.getByRole('link', {name: 'Missing perspective'}).click();
  await expect.poll(() => search?.options.pictureItem).toMatchObject({hasNoPerspectiveId: true});
});

test('rejecting a false duplicate retries just the selected match and retains a pending metadata edit', async ({
  page,
  request,
}) => {
  const picture = {
    ...inboxPicture('731'),
    dfDistances: {items: [{srcPictureId: '731', dstPictureId: '732', distance: 3, dstPicture: inboxPicture('732')}]},
  };
  let attempts = 0;
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/731/similar/732', (route) => {
    expect(route.request().method()).toBe('DELETE');
    if (++attempts === 1) return route.fulfill({status: 503, json: {}});
    picture.dfDistances.items = [];
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures/731', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const draft = page.getByLabel('Special name');
  await draft.fill('Pending name');
  const reject = page.getByRole('button', {name: 'That is not similar'});
  await reject.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await reject.click();
  await expect(reject).toHaveCount(0);
  await expect(draft).toHaveValue('Pending name');
});

test('a replacement upload posts the original picture and the explicitly selected photographer', async ({
  page,
  request,
}) => {
  await page.route('**/api/v3/items/search', (route) =>
    route.fulfill({json: {items: [{id: '82', nameHtml: 'Nora Jones', nameText: 'Nora Jones'}]}}),
  );
  await page.route('**/api/v3/pictures/lookup', (route) =>
    route.fulfill({json: inboxPicture(route.request().postDataJSON().options.id)}),
  );
  let body;
  await page.route('**/api/picture', (route) => {
    body = route.request().postData();
    return route.fulfill({status: 201, json: {id: '733'}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload?replace=731');
  await expect(page.getByText('Test photo 731', {exact: true})).toBeVisible();
  const author = page.getByRole('combobox', {name: 'Person'});
  await author.fill('Nora');
  await page.getByRole('option', {name: 'Nora Jones'}).click();
  await page.getByRole('button', {name: 'change', exact: true}).click();
  await author.fill('Nora');
  await page.getByRole('option', {name: 'Nora Jones'}).click();
  await page
    .getByLabel('Image file')
    .setInputFiles({name: 'original.jpg', mimeType: 'image/jpeg', buffer: Buffer.from('test')});
  await page.getByRole('button', {name: 'send', exact: true}).click();
  await expect(page.locator('app-inbox-pictures-grid')).toContainText('Test photo 733');
  expect(body).toMatch(/name="replace_picture_id"\r\n\r\n731/);
  expect(body).toMatch(/name="author_id"\r\n\r\n82/);
  expect(body).not.toContain('name="item_id"');
});

test('moving an existing picture association to another vehicle keeps its original perspective as a precondition', async ({
  page,
  request,
}) => {
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: inboxPicture('731')}));
  await page.route('**/api/v3/items/search', (route) => route.fulfill({json: {items: []}}));
  await page.route('**/api/v3/item-parents/search', (route) => {
    const {options} = route.request().postDataJSON();
    const rows = options.item?.typeId === 'ITEM_TYPE_VEHICLE' ? [{itemId: '53', item: {nameHtml: 'HF Integrale'}}] : [];
    return route.fulfill({json: {items: rows}});
  });
  let attempts = 0;
  await page.route('**/pictures/731/items/PICTURE_ITEM_CONTENT/42/transfer', (route) => {
    expect(route.request().postDataJSON()).toEqual({newItemId: '53', expectedPerspectiveId: 7, perspectiveId: 0});
    return ++attempts === 1 ? route.fulfill({status: 503, json: {}}) : route.fulfill({json: {}});
  });
  await signIn(
    page,
    request,
    '/moder/pictures/731/move?src_item_id=42&src_type=PICTURE_ITEM_CONTENT&src_perspective=7&brand_id=41',
    'ui-moder',
  );
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const select = page.getByRole('button', {name: 'HF Integrale'});
  await select.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await select.click();
  await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
  expect(attempts).toBe(2);
});

test('moderator can place a picture on the map, retry its coordinates and explicitly clear them', async ({
  page,
  request,
}) => {
  const picture = {...inboxPicture('731'), point: null};
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  let attempts = 0;
  await page.route('**/api/v3/pictures/731', (route) => {
    if (route.request().method() === 'GET') return route.fulfill({json: picture});
    if (++attempts === 1) return route.fulfill({status: 503, json: {}});
    picture.point = route.request().postDataJSON().point;
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures/731/place', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const map = page.locator('.leaflet-container');
  await map.click({position: {x: 120, y: 90}});
  await expect(map.locator('.leaflet-marker-icon')).toBeVisible();
  const save = page.getByRole('button', {name: /save|submit/i});
  await save.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await save.click();
  await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
  expect(picture.point).toMatchObject({latitude: expect.any(Number), longitude: expect.any(Number)});
  await gotoPage(page, '/moder/pictures/731/place');
  await page.getByPlaceholder('Latitude').fill('');
  await expect(save).toBeDisabled();
  await page.getByLabel('Longitude').fill('');
  await save.click();
  await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
  expect(picture.point).toBeNull();
});
test('editing photo details can recover rejected settings, credits and licence without losing drafts', async ({
  page,
  request,
}) => {
  const picture = {...inboxPicture('731'), copyrightsTextId: '77'};
  const attempts = {};
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/731', (route) => {
    const patch = route.request().postDataJSON();
    const [key] = Object.keys(patch);
    attempts[key] = (attempts[key] ?? 0) + 1;
    if (attempts[key] === 1) return route.fulfill({status: 503, json: {}});
    Object.assign(picture, patch);
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures/731', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const credits = page.locator('app-markdown-edit textarea'),
    name = page.getByLabel('Special name'),
    source = page.getByLabel('Source', {exact: true});
  for (const [field, value, form, key] of [
    [name, 'Historic prototype', page.locator('form').filter({has: name}), 'specialName'],
    [credits, 'Museum archive', page.locator('.card').filter({has: credits}), 'copyrights'],
    [source, 'https://museum.example/credits', page.locator('.card').filter({has: source}), 'sourceUrl'],
  ]) {
    await field.fill(value);
    const save = form.getByRole('button', {name: 'Submit'});
    const failed = page.waitForResponse((r) => r.status() === 503 && r.request().method() === 'PATCH');
    await save.click();
    await failed;
    await expect(field).toHaveValue(value);
    await save.click();
    await expect.poll(() => picture[key]).toBe(value);
  }
});

test('a photo moderator can temporarily restrict the upload address and lift the restriction', async ({
  page,
  request,
}) => {
  const ip = '192.0.2.31',
    picture = {...inboxPicture('731'), ipAddress: ip};
  let bans = 0,
    blacklist = null,
    removals = 0;
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: picture}));
  await page.route('**/api/v3/traffic/ip?**', (route) =>
    route.fulfill({json: {address: ip, blacklist, rights: {addToBlacklist: true, removeFromBlacklist: true}}}),
  );
  await page.route('**/api/v3/traffic/blacklist', (route) => {
    expect(route.request().postDataJSON()).toEqual({ipAddress: ip, reason: 'Repeated duplicates', period: 2});
    if (++bans === 1) return route.fulfill({status: 503, json: {}});
    blacklist = {reason: 'Repeated duplicates', until: '2027-01-03T00:00:00Z'};
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/traffic/blacklist/' + ip, (route) => {
    if (++removals === 1) return route.fulfill({status: 502, json: {}});
    blacklist = null;
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures/731', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByLabel('For period').selectOption('2');
  await page.getByLabel('Reason', {exact: true}).fill('Repeated duplicates');
  const ban = page.getByRole('button', {name: 'Ban', exact: true});
  await ban.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await ban.click();
  await expect(page.getByText('That address is banned', {exact: false})).toBeVisible();
  const unban = page.getByRole('button', {name: 'unban'});
  await unban.click();
  await expect(page.getByRole('alert').filter({hasText: '502'})).toBeVisible();
  await unban.click();
  await expect(page.getByRole('button', {name: 'Ban', exact: true})).toBeVisible();
  expect(blacklist).toBeNull();
});

test('oversize images are rejected locally before an upload is sent', async ({page, request}) => {
  let uploads = 0;
  await page.route('**/api/picture', (r) => {
    uploads++;
    return r.fulfill({status: 413, json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload?item_id=42');
  await page.getByLabel('Image file').evaluate((input) => {
    const mib = new Blob([new Uint8Array(1024 * 1024)]);
    const files = new globalThis.DataTransfer();
    files.items.add(new File(Array(101).fill(mib), 'scan.jpg', {type: 'image/jpeg'}));
    input.files = files.files;
    input.dispatchEvent(new Event('change', {bubbles: true}));
  });
  await page.getByRole('button', {name: 'send', exact: true}).click();
  await expect(page.getByText('The maximum file size is 100 MiB.', {exact: false})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Retry upload'})).toHaveCount(0);
  expect(uploads).toBe(0);
});

test('upload distinguishes an unavailable destination from a missing or ambiguous one', async ({page, request}) => {
  let reads = 0;
  await page.route('**/api/v3/items/9876?**', (route) =>
    ++reads === 1
      ? route.fulfill({status: 503, json: {message: 'Destination temporarily unavailable'}})
      : route.fulfill({status: 404, json: {code: 5, message: 'No such vehicle'}}),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload?item_id=9876');
  await page.getByRole('alert').getByRole('button', {name: 'Refresh'}).click();
  await expect(page.getByRole('heading', {name: 'Page not found'})).toBeVisible();
  expect(reads).toBe(2);
  await gotoPage(page, '/upload?item_id=42&perspective_id=-1');
  await expect(page.getByRole('heading', {name: 'Page not found'})).toBeVisible();
  await expect(page.getByLabel('Image file')).toHaveCount(0);
});

test('retrying a missing upload receipt retains the chosen perspective and request ID', async ({page, request}) => {
  const transfers = [];
  await page.route('**/api/picture', (route) => {
    transfers.push(route.request().postData());
    return route.fulfill({status: 201, json: transfers.length === 1 ? {} : {id: '731'}});
  });
  await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: inboxPicture('731')}));
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload?item_id=42&perspective_id=7');
  await page
    .getByLabel('Image file')
    .setInputFiles({name: 'front.jpg', mimeType: 'image/jpeg', buffer: Buffer.from('test')});
  await page.getByRole('button', {name: 'send', exact: true}).click();
  await expect(page.getByRole('alert').filter({hasText: 'Missing picture ID'})).toBeVisible();
  await page.getByRole('button', {name: 'Retry upload'}).click();
  await expect(page.locator('app-inbox-pictures-grid')).toContainText('Test photo 731');
  const ids = transfers.map((body) => body.match(/name="request_id"\r\n\r\n([^\r]+)/u)?.[1]);
  expect(ids[0]).toBeTruthy();
  expect(ids).toEqual([ids[0], ids[0]]);
  expect(transfers[1]).toContain('name="perspective_id"\r\n\r\n7');
});

test('moderator can add a concept link by choosing its brand and expanding prototypes', async ({page, request}) => {
  const writes = [];
  await page.route('**/api/v3/pictures/lookup', (r) => r.fulfill({json: inboxPicture('731')}));
  await page.route('**/api/v3/item-parents/search', (r) => r.fulfill({json: {items: []}}));
  await page.route('**/api/v3/items/search', (r) => {
    const {options} = r.request().postDataJSON();
    const rows =
      options.typeId === 'ITEM_TYPE_BRAND'
        ? [{id: '41', nameHtml: 'Lancia', nameOnly: 'Lancia', nameText: 'Lancia'}]
        : options.isConcept
          ? [{id: '53', nameHtml: 'Stratos Zero'}]
          : [];
    return r.fulfill({json: {items: rows}});
  });
  await page.route('**/api/v3/pictures/731/items', (r) => {
    writes.push(r.request().postDataJSON());
    return r.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures/731/move', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'Lancia', exact: true}).click();
  const concepts = page.getByRole('button', {name: 'Concepts & prototypes'});
  await expect(page.getByRole('button', {name: 'Stratos Zero'})).toHaveCount(0);
  await concepts.click();
  await page.getByRole('button', {name: 'Stratos Zero'}).click();
  await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({itemId: '53', type: 'PICTURE_ITEM_CONTENT'});
});

test('a moderator records an archive photo date as precisely as the source allows', async ({page, request}) => {
  const picture = {
    ...inboxPicture('731'),
    identity: 'test-731',
    status: 'PICTURE_STATUS_ACCEPTED',
    takenDate: {year: 0, month: 0, day: 0},
  };
  const writes = [];
  await page.route('**/api/v3/pictures/lookup', (r) => r.fulfill({json: picture}));
  await page.route('**/api/v3/pictures/731', (r) => {
    const patch = r.request().postDataJSON();
    writes.push(patch);
    Object.assign(picture, patch);
    return r.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures/731', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const year = page.getByLabel('Date of photo');
  const save = page.locator('form').filter({has: year}).getByRole('button', {name: 'Submit'});
  for (const [month, day, display] of [
    [0, 0, '1984'],
    [2, 0, '02.1984'],
    [2, 29, '29.02.1984'],
  ]) {
    await year.fill('1984');
    if (month) await page.getByLabel('Month', {exact: true}).selectOption(String(month));
    if (day) await page.getByLabel('Day', {exact: true}).selectOption(String(day));
    await save.click();
    await expect.poll(() => writes.at(-1)).toEqual({takenDate: {year: 1984, month, day}});
    await gotoPage(page, '/picture/test-731');
    await expect(page.getByText('Date taken: ' + display, {exact: true})).toBeVisible();
    if (!day) await gotoPage(page, '/moder/pictures/731');
  }
});

for (const [decision, method, endpoint] of [
  ['Accept and remove double', 'PUT', '/replacement/acceptance'],
  ['Cancel replacement', 'DELETE', '/replacement'],
]) {
  test('a moderator resolves a proposed replacement with “' + decision + '”', async ({page, request}) => {
    const photo = {...inboxPicture('731'), rights: {accept: true}, replaceable: {id: '730', identity: 'original'}};
    const decisions = [];
    await page.route('**/api/v3/pictures/lookup', (route) => route.fulfill({json: photo}));
    await page.route('**/api/v3/pictures/731' + endpoint, (route) => {
      decisions.push(route.request().method());
      photo.replaceable = null;
      return route.fulfill({json: {}});
    });
    await signIn(page, request, '/moder/pictures/731', 'ui-moder');
    await page.getByRole('button', {name: 'Reject non-essential'}).click();
    await expect(page.getByRole('link', {name: '/picture/original'})).toHaveAttribute('href', '/picture/original');
    await page.getByRole('button', {name: decision, exact: true}).click();
    await expect(page.getByRole('heading', {name: 'Replacement', exact: true})).toHaveCount(0);
    expect(decisions).toEqual([method]);
    await expect(page.getByRole('link', {name: '/picture/test-731', exact: true})).toHaveAttribute(
      'href',
      '/picture/test-731',
    );
  });
}

for (const [relation, type, name] of [
  ['PICTURE_ITEM_AUTHOR', 'ITEM_TYPE_PERSON', 'Nora Photographer'],
  ['PICTURE_ITEM_COPYRIGHTS', 'ITEM_TYPE_COPYRIGHT', 'Turin Archive'],
]) {
  test(
    'a moderator transfers the existing ' + relation + ' credit without altering the photo subject',
    async ({page, request}) => {
      const recipient = {id: '82', nameHtml: name, nameText: name, itemTypeId: type};
      const subject = {id: '42', nameHtml: 'HF Integrale', itemTypeId: 'ITEM_TYPE_VEHICLE'};
      const links = [{itemId: '42', type: 'PICTURE_ITEM_CONTENT', item: subject}];
      await page.route('**/api/v3/items/search', (route) =>
        route.fulfill({json: {items: route.request().postDataJSON().options.typeId === type ? [recipient] : []}}),
      );
      await page.route('**/api/v3/pictures/lookup', (route) =>
        route.fulfill({json: {...inboxPicture('731'), pictureItems: {items: links}}}),
      );
      await page.route('**/pictures/731/items/' + relation + '/81/transfer', (route) => {
        expect(route.request().postDataJSON()).toEqual({newItemId: '82', perspectiveId: 0, expectedPerspectiveId: 0});
        links.push({itemId: '82', type: relation, item: recipient});
        return route.fulfill({json: {}});
      });
      await signIn(page, request, '/moder/pictures/731/move?src_item_id=81&src_type=' + relation, 'ui-moder');
      await page.getByRole('button', {name: 'Reject non-essential'}).click();
      await page.getByRole('button', {name, exact: true}).click();
      await expect(page).toHaveURL(/\/moder\/pictures\/731$/);
      for (const title of [name, 'HF Integrale'])
        await expect(page.getByRole('row').getByRole('link', {name: title, exact: true})).toBeVisible();
    },
  );
}

test('after uploading a replacement its owner can correct the inherited photographer while keeping the vehicle', async ({
  page,
  request,
}) => {
  const original = inboxPicture('731');
  const replacement = inboxPicture('733');
  const subject = {
    itemId: '42',
    type: 'PICTURE_ITEM_CONTENT',
    perspectiveId: 7,
    item: {id: '42', nameHtml: 'HF Integrale'},
  };
  const credit = {itemId: '81', type: 'PICTURE_ITEM_AUTHOR', item: {id: '81', nameHtml: 'Original photographer'}};
  replacement.pictureItems.items = [subject, credit];
  await page.route('**/api/v3/pictures/lookup', (route) =>
    route.fulfill({json: route.request().postDataJSON().options.id === '733' ? replacement : original}),
  );
  await page.route('**/api/picture', (route) => route.fulfill({status: 201, json: {id: '733'}}));
  await page.route('**/api/v3/items/search', (route) =>
    route.fulfill({json: {items: [{id: '82', nameHtml: 'Archive photographer', nameText: 'Archive photographer'}]}}),
  );
  const edits = [];
  await page.route('**/pictures/733/items/PICTURE_ITEM_AUTHOR/81/transfer', (route) => {
    edits.push(route.request().postDataJSON().newItemId);
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/upload?replace=731');
  await page
    .getByLabel('Image file')
    .setInputFiles({name: 'scan.jpg', mimeType: 'image/jpeg', buffer: Buffer.from('scan')});
  await page.getByRole('button', {name: 'send', exact: true}).click();
  const grid = page.locator('app-inbox-pictures-grid');
  await expect(grid.getByText('Original photographer', {exact: true})).toBeVisible();
  const author = grid.locator('.small').filter({hasText: 'Original photographer'});
  await author.getByRole('button', {name: 'change', exact: true}).click();
  await grid.getByRole('combobox', {name: 'Person'}).fill('Archive');
  await grid.getByRole('option', {name: 'Archive photographer'}).click();
  await expect(grid.getByText('Archive photographer', {exact: true})).toBeVisible();
  await expect(grid.getByText('Original photographer', {exact: true})).toHaveCount(0);
  expect(edits).toEqual(['82']);
});

for (const [tab, itemType, name, relation] of [
  ['Factories', 'ITEM_TYPE_FACTORY', 'Chivasso plant', 'PICTURE_ITEM_CONTENT'],
  ['Museums', 'ITEM_TYPE_MUSEUM', 'Turin museum', 'PICTURE_ITEM_CONTENT'],
  ['Persons (content)', 'ITEM_TYPE_PERSON', 'Ada Archivist', 'PICTURE_ITEM_CONTENT'],
  ['Persons (author)', 'ITEM_TYPE_PERSON', 'Ada Archivist', 'PICTURE_ITEM_AUTHOR'],
  ['Copyright holders', 'ITEM_TYPE_COPYRIGHT', 'Turin Archive', 'PICTURE_ITEM_COPYRIGHTS'],
]) {
  test(
    'a reviewer attaches a photo from the ' + tab + ' picker with the selected relationship',
    async ({page, request}) => {
      const item = {id: '82', nameHtml: name, nameText: name, itemTypeId: itemType};
      const picture = inboxPicture('731');
      await page.route('**/api/v3/pictures/lookup', (r) => r.fulfill({json: picture}));
      await page.route('**/api/v3/items/search', (r) => {
        const {options} = r.request().postDataJSON();
        const matches = options.typeId === itemType && (!tab.startsWith('Persons') || options.name === '%Ada%');
        return r.fulfill({json: {items: matches ? [item] : []}});
      });
      let selected;
      await page.route('**/api/v3/pictures/731/items', (r) => {
        selected = r.request().postDataJSON();
        picture.pictureItems.items.push({...selected, item});
        return r.fulfill({json: {}});
      });
      await signIn(page, request, '/moder/pictures/731/move', 'ui-moder');
      await page.getByRole('button', {name: 'Reject non-essential'}).click();
      await page.getByRole('link', {name: tab, exact: true}).click();
      if (tab.startsWith('Persons'))
        await page.getByRole('textbox', {name: tab.includes('author') ? 'Author' : 'Person', exact: true}).fill('Ada');
      await page.getByRole('button', {name, exact: true}).click();
      await expect(page).toHaveURL(new URL('/moder/pictures/731', page.url()).href);
      expect(selected).toMatchObject({itemId: item.id, type: relation});
      await expect(page.getByRole('link', {name, exact: true}).first()).toBeVisible();
    },
  );
}

test('a reviewer places a photograph on the sports modification inside a model family', async ({page, request}) => {
  const child = (itemId, nameHtml, childsCount, type) => ({itemId, type, item: {id: itemId, nameHtml, childsCount}});
  await page.route('**/api/v3/item-parents/search', (r) => {
    const {options} = r.request().postDataJSON();
    const rows =
      options.parentId === '42'
        ? [child('53', 'HF Rally', 0, 'ITEM_TYPE_SPORT')]
        : options.item?.typeId === 'ITEM_TYPE_VEHICLE'
          ? [child('42', 'Delta family', 1, 'ITEM_TYPE_DEFAULT')]
          : [];
    return r.fulfill({json: {items: rows}});
  });
  let selected;
  await page.route('**/api/v3/pictures/lookup', (r) => r.fulfill({json: inboxPicture('731')}));
  await page.route('**/api/v3/pictures/731/items', (r) => {
    selected = r.request().postDataJSON();
    return r.fulfill({json: {}});
  });
  await signIn(page, request, '/moder/pictures/731/move?brand_id=41', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'Delta family'}).click();
  const childRow = page
    .locator('app-moder-picture-move-item app-moder-picture-move-item')
    .filter({hasText: 'HF Rally'});
  await expect(childRow).toContainText('Sport');
  await childRow.getByRole('button', {name: 'HF Rally'}).click();
  await expect(page).toHaveURL(new URL('/moder/pictures/731', page.url()).href);
  expect(selected).toMatchObject({itemId: '53', type: 'PICTURE_ITEM_CONTENT'});
});
