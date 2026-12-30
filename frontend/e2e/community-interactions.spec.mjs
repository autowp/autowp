import {expect} from '@playwright/test';

import {gotoPage, openPage, test} from './browser.mjs';
import {image, inboxPicture} from './photo-fixtures.mjs';
import {signIn} from './sign-in.mjs';

test('a report on a comment retains its details and request ID when the first response is lost', async ({
  page,
  request,
}) => {
  const text =
    'Source: www.example.org and https://en.wheelsage.org/users/test-photographer\nPhoto: https://www.autowp.ru/picture/000701';
  const picture = {...inboxPicture('701'), identity: 'tx7abc', nameText: 'Referenced prototype'};
  await page.route('**/api/v3/comments?**', (route) =>
    route.fulfill({json: {items: [{id: '76', authorId: '84', text, replies: []}]}}),
  );
  await page.route('**/api/v3/pictures/lookup', (route) =>
    route.request().postDataJSON().options.id === '701' ? route.fulfill({json: picture}) : route.fallback(),
  );
  const reports = [];
  await page.route('**/api/v3/content-reports', (route) => {
    reports.push(route.request().postDataJSON());
    return reports.length === 1
      ? route.fulfill({status: 503, json: {message: 'Try again'}})
      : route.fulfill({status: 400, json: {code: 9, message: 'Already open'}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/articles/test-drive');
  const comment = page.locator('#msg76');
  await expect(comment.getByRole('link', {name: 'https://www.example.org'})).toHaveAttribute(
    'href',
    'https://www.example.org',
  );
  await expect(comment.getByRole('img', {name: 'Referenced prototype'})).toBeVisible();
  await expect(comment.locator('app-user-text').getByRole('link', {name: 'Test Photographer'})).toBeVisible();
  await comment.getByRole('button', {name: 'Report'}).click();
  await comment.getByLabel('Reason').selectOption({label: 'Spam or advertising'});
  await comment.getByLabel('Details').fill('Repeats the same advertisement');
  const send = comment.getByRole('button', {name: 'Send report'});
  await send.click();
  await expect(comment.getByLabel('Details')).toHaveValue('Repeats the same advertisement');
  await send.click();
  await expect(comment.getByText('Your report is already open.')).toBeVisible();
  expect(reports).toHaveLength(2);
  expect(reports[0].requestId).toBeTruthy();
  expect(reports[1]).toEqual(reports[0]);
});

test('removing the last subscription on the last page returns to the preceding topics', async ({page, request}) => {
  const topic = {id: '57', name: 'Prototype chronology', themeId: '14', status: 'normal', subscription: true};
  let removed = false;
  await page.route('**/api/v3/forums/topics?**', (route) => {
    const params = new URL(route.request().url()).searchParams;
    if (params.get('subscription') !== 'true') return route.fallback();
    const current = Number(params.get('page'));
    return route.fulfill({
      json: {
        items: [current === 2 ? topic : {...topic, id: '56', name: 'Earlier discussion'}],
        paginator: {
          current,
          pageCount: removed ? 1 : 2,
          totalItemCount: removed ? 1 : 2,
          pagesInRange: removed ? [1] : [1, 2],
        },
      },
    });
  });
  await page.route('**/discussions/*/57/subscription', (route) => {
    expect(route.request().method()).toBe('DELETE');
    removed = true;
    return route.fulfill({json: {}});
  });
  await signIn(page, request, '/forums/subscriptions?page=2');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page
    .getByRole('row')
    .filter({hasText: 'Prototype chronology'})
    .getByRole('button', {name: 'Unsubscribe'})
    .click();
  await expect(page.getByRole('link', {name: 'Earlier discussion'})).toBeVisible();
  expect(new URL(page.url()).searchParams.get('page')).not.toBe('2');
});

test('gallery keyboard navigation, full frame and voting operate on the active photograph', async ({page, request}) => {
  const items = ['tx7abc', 'tx7abd'].map((identity, index) => ({
    ...inboxPicture(String(701 + index)),
    identity,
    nameHtml: 'Prototype ' + (index + 1),
    image: {...image, cropWidth: 1200, cropHeight: 800, cropLeft: 100, cropTop: 50},
    imageGallery: image,
    imageGalleryFull: image,
    votes: {positive: 2, negative: 0, value: 0},
  }));
  await page.route('**/api/v3/pictures/gallery', (route) =>
    route.fulfill({json: {items, count: 2, page: 1, pages: 1, status: 'PICTURE_STATUS_ACCEPTED'}}),
  );
  let voteAttempts = 0;
  await page.route('**/api/v3/pictures/702/votes/me', (route) => {
    expect(route.request().postDataJSON()).toEqual({value: 1});
    if (++voteAttempts === 1) return route.fulfill({status: 503, json: {}});
    return route.fulfill({json: {positive: 3, negative: 0, value: 1}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/lancia/delta/gallery/tx7abc');
  const slide = page.locator('.carousel-item.active');
  await expect(slide).toContainText('Prototype 1');
  const full = slide.getByRole('button', {name: 'Show full image'});
  await full.click();
  await expect(full).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('ArrowRight');
  await expect(slide).toContainText('Prototype 2');
  const like = slide.getByRole('button', {name: /^Like/});
  await like.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(like).toHaveAttribute('aria-pressed', 'false');
  await expect(like).toContainText('2');
  await like.click();
  await expect(like).toHaveAttribute('aria-pressed', 'true');
  await expect(like).toContainText('3');
  await page.keyboard.press('ArrowLeft');
  await expect(slide).toContainText('Prototype 1');
  const viewed = page.waitForResponse(
    (response) => response.url().endsWith('/pictures/9007199254740997/views') && response.request().method() === 'POST',
  );
  await page.keyboard.press('Escape');
  expect((await viewed).ok()).toBe(true);
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
  await expect(page).toHaveURL(/\/lancia\/delta\/pictures\/tx7abc$/);
});

test('dateless catalogue cards link to the vehicle even with empty preview slots', async ({page}) => {
  await page.route('**/api/v3/items/search', (route) => {
    const {options} = route.request().postDataJSON();
    if (options?.dateless !== true || options.typeId !== 'ITEM_TYPE_VEHICLE') return route.fallback();
    return route.fulfill({
      json: {
        items: [
          {
            id: '42',
            nameHtml: 'Lancia Delta',
            itemTypeId: 'ITEM_TYPE_VEHICLE',
            route: ['/lancia', 'delta'],
            specsRoute: [],
            childsCounts: [],
            hasText: true,
            previewPictures: {pictures: [{}]},
          },
        ],
      },
    });
  });
  await openPage(page, '/cars/dateless');
  const card = page.locator('app-item');
  await expect(card).toContainText('Lancia Delta');
  await expect(card.locator('a[href="/lancia/delta"]').first()).toBeVisible();
  await expect(card.locator('img')).toHaveCount(0);
});

test('the dateless catalogue retains its query when jumping to the last and previous pages', async ({page}) => {
  await page.route('**/api/v3/items/search', (route) => {
    const {options, page: current} = route.request().postDataJSON();
    if (!options?.dateless) return route.fallback();
    return route.fulfill({json: {items: [], paginator: {pageCount: 120, current}}});
  });
  await openPage(page, '/cars/dateless?page=60&from=archive');
  const pages = page.locator('app-paginator');
  await expect(pages.locator('.current-page')).toHaveText('060');
  await expect(pages.getByRole('link', {name: '001'})).toBeVisible();
  await pages.getByRole('link', {name: '120'}).click();
  await expect(pages.locator('.current-page')).toHaveText('120');
  await expect(pages.getByRole('link', {name: /next/})).toHaveCount(0);
  await pages.getByRole('link', {name: /previous/}).click();
  await expect(pages.locator('.current-page')).toHaveText('119');
  expect(new URL(page.url()).searchParams.get('from')).toBe('archive');
});

test('a reporter can correct a rejected detail and receive confirmation on the same comment', async ({
  page,
  request,
}) => {
  await page.route('**/api/v3/comments?**', (route) =>
    route.fulfill({json: {items: [{id: '76', authorId: '84', text: 'Repeated advertisement', replies: []}]}}),
  );
  const messages = [];
  await page.route('**/api/v3/content-reports', (route) => {
    messages.push(route.request().postDataJSON().message);
    if (messages.length > 1) return route.fulfill({json: {}});
    return route.fulfill({
      status: 400,
      json: {
        code: 3,
        details: [
          {
            '@type': 'type.googleapis.com/google.rpc.BadRequest',
            fieldViolations: [{field: 'message', description: 'Give an example'}],
          },
        ],
      },
    });
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/articles/test-drive');
  const comment = page.locator('#msg76');
  await comment.getByRole('button', {name: 'Report'}).click();
  await comment.getByLabel('Reason').selectOption({label: 'Spam or advertising'});
  const details = comment.getByLabel('Details');
  await details.fill('Duplicate post');
  const send = comment.getByRole('button', {name: 'Send report'});
  await send.click();
  await expect(comment.getByText('Give an example')).toBeVisible();
  await expect(details).toHaveValue('Duplicate post');
  await details.fill('The advertisement repeats comment 75.');
  await send.click();
  await expect(comment.getByText(/your report has been sent/i)).toBeVisible();
  await expect(details).toHaveCount(0);
  expect(messages).toEqual(['Duplicate post', 'The advertisement repeats comment 75.']);
});

test('subscriptions distinguish recent replies from older topics and show their exact dates', async ({
  page,
  request,
}) => {
  const now = Date.now();
  const ago = (seconds) => new Date(now - seconds * 1000).toISOString();
  const topics = [
    ['Two weeks', 14 * 86400, '2 weeks ago'],
    ['Two days', 2 * 86400, '2 days ago'],
    ['Two hours', 2 * 3600, '2 hours ago'],
    ['Six minutes', 6 * 60, '6 minutes ago'],
  ];
  await page.route('**/api/v3/forums/topics?**', (route) =>
    route.fulfill({
      json: {
        items: topics.map(([name, seconds], i) => ({
          id: String(60 + i),
          name,
          themeId: '14',
          status: 'normal',
          subscription: true,
          createTime: ago(seconds),
          lastMessage: {id: String(700 + i), createTime: ago(10)},
        })),
      },
    }),
  );
  await signIn(page, request, '/forums/subscriptions');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  for (const [name, seconds, relative] of topics) {
    const row = page.getByRole('row').filter({has: page.getByRole('link', {name, exact: true})});
    const created = row.locator('app-past-time-indicator').first();
    await expect(created).toContainText(relative);
    await expect(created.locator(seconds >= 86400 ? '.bi-calendar' : '.bi-clock')).toBeVisible();
    await expect(row.locator('app-past-time-indicator').last()).toContainText(/seconds ago/);
  }
  await page.locator('app-past-time-indicator > span').first().hover();
  await expect(page.getByRole('tooltip')).toContainText(String(new Date(ago(14 * 86400)).getFullYear()));
});
