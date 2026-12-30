import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

const foundTime = '2026-03-16T08:30:00Z';
const entry = {
  id: '21',
  reference: 'Archive request 21',
  names: ['Archive owner'],
  hasSourceText: true,
  hitCount: '2',
  lastHitTime: foundTime,
};

async function openObjections(page, request) {
  await signIn(page, request, '/moder/gdpr-objections', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  return page.getByRole('row').filter({hasText: entry.reference});
}

test('the suppression register retains request evidence and copies only publicly accessible photo links', async ({
  page,
  request,
}) => {
  let record;
  let submissions = 0;
  await page.route(/\/api\/v3\/gdpr\/objections(?:\?|$)/u, (route) => {
    if (route.request().method() === 'POST') {
      const body = route.request().postDataJSON();
      expect(body.names).toEqual(['Archive owner', 'Alternate spelling']);
      if (++submissions === 1) return route.fulfill({status: 503, json: {}});
      record = {...entry, ...body};
    }
    return route.fulfill({json: {items: record ? [record] : []}});
  });
  await page.route('**/objections/21/source-text', (route) => route.fulfill({json: {text: 'Remove the attribution.'}}));
  await page.route('**/objections/21/affected-pictures', (route) =>
    route.fulfill({json: {pictureIds: ['701', '702'], pictureIdentities: ['public-photo']}}),
  );
  await page.route('**/objections/21/hit-acknowledgement', (route) => {
    expect(route.request().postDataJSON()).toEqual({hitCount: '2', lastHitTime: foundTime});
    record = {...record, hitCount: '0'};
    return route.fulfill({json: {}});
  });
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], {origin: 'https://en.wheelsage.org'});
  const row = await openObjections(page, request);
  await page.getByLabel(/Names \(one spelling/).fill('Archive owner\nAlternate spelling');
  await page.getByLabel('Case reference').fill(entry.reference);
  await page.getByLabel(/Original request text/).fill('Remove the attribution.');
  await page.getByRole('button', {name: 'Add to suppression list'}).click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(page.getByLabel(/Original request text/)).toHaveValue('Remove the attribution.');
  await page.getByRole('button', {name: 'Add to suppression list'}).click();
  await row.getByRole('button', {name: 'View original request'}).click();
  await expect(row.getByText('Remove the attribution.')).toBeVisible();
  await row.getByRole('button', {name: 'View affected pictures'}).click();
  await expect(row.getByRole('link', {name: '702', exact: true})).toHaveAttribute('href', '/moder/pictures/702');
  await row.getByRole('button', {name: 'Copy public links'}).click();
  await expect
    .poll(() => page.evaluate(() => navigator.clipboard.readText()))
    .toBe('https://en.wheelsage.org/picture/public-photo');
  await row.getByRole('button', {name: 'Mark reviewed'}).click();
  await expect(row.getByRole('button', {name: 'Mark reviewed'})).toHaveCount(0);
});

test('a moderator attaches a cleanup candidate and records a decision for that specific finding', async ({
  page,
  request,
}) => {
  await page.route('**/gdpr/objections?**', (route) => route.fulfill({json: {items: [entry]}}));
  const candidates = [];
  let adds = 0,
    resolutions = 0;
  await page.route(/\/objections\/21\/cleanup-candidates(?:\?|$)/u, (route) => {
    if (route.request().method() === 'POST') {
      expect(route.request().postDataJSON()).toEqual({pictureId: '731'});
      if (++adds === 1) return route.fulfill({status: 503, json: {}});
      candidates.push({
        id: '85',
        entityId: '731',
        foundTime,
        entityType: 'GDPR_OBJECTION_CLEANUP_CANDIDATE_ENTITY_TYPE_COPYRIGHTS_TEXT_PICTURE',
      });
    }
    return route.fulfill({json: {items: candidates, nextBeforeId: '0'}});
  });
  await page.route('**/cleanup-candidates/85/resolution', (route) => {
    expect(route.request().postDataJSON()).toEqual({foundTime});
    if (++resolutions === 1) return route.fulfill({status: 409, json: {code: 10}});
    return route.fulfill({json: {}});
  });
  const row = await openObjections(page, request);
  await row.getByRole('button', {name: 'View cleanup candidates'}).click();
  await expect(row.getByText('No cleanup candidates found.')).toBeVisible();
  const id = row.getByLabel('Picture ID');
  await id.fill('731x');
  const attach = row.getByRole('button', {name: 'Attach picture'});
  await expect(attach).toBeDisabled();
  await id.fill('731');
  await attach.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(id).toHaveValue('731');
  await attach.click();
  await expect(row.getByRole('link', {name: '#731'})).toHaveAttribute('href', '/moder/pictures/731');
  await row.getByRole('button', {name: 'Mark resolved'}).click();
  await expect(page.getByRole('alert').filter({hasText: '409'})).toBeVisible();
  await row.getByRole('button', {name: 'Mark resolved'}).click();
  await expect(row.getByText('resolved', {exact: true})).toBeVisible();
});

test('a moderator can retry loading evidence and removing an objection without losing the filtered list', async ({
  page,
  request,
}) => {
  let deleted = false,
    deletions = 0,
    pictures = 0,
    source = 0;
  await page.route('**/gdpr/objections?**', (route) => route.fulfill({json: {items: deleted ? [] : [entry]}}));
  const failed = (route) => route.fulfill({status: 503, json: {}});
  await page.route('**/objections/21/source-text', (route) =>
    ++source === 1 ? failed(route) : route.fulfill({json: {text: ''}}),
  );
  await page.route('**/objections/21/affected-pictures', (route) =>
    ++pictures === 1 ? failed(route) : route.fulfill({json: {pictureIds: [], pictureIdentities: []}}),
  );
  await page.route('**/objections/21', (route) => {
    expect(route.request().method()).toBe('DELETE');
    if (++deletions === 1) return failed(route);
    deleted = true;
    return route.fulfill({json: {}});
  });
  const row = await openObjections(page, request);
  await page.getByLabel('Only show entries hit again').check();
  await expect(page).toHaveURL(/hits_only=1/);
  for (const [name, text] of [
    ['View original request', '(empty)'],
    ['View affected pictures', 'No affected pictures found.'],
  ]) {
    const button = row.getByRole('button', {name});
    const response = page.waitForResponse((r) => r.status() === 503);
    await button.click();
    await response;
    await button.click();
    await expect(row).toContainText(text);
  }
  const remove = row.getByRole('button', {name: 'Delete', exact: true});
  await remove.click();
  await expect.poll(() => deletions).toBe(1);
  await remove.click();
  await expect(row).toHaveCount(0);
  expect(deleted).toBe(true);
});

test('a concurrent suppression review reloads the latest hit count before acknowledging again', async ({
  page,
  request,
}) => {
  let record = {...entry};
  const counts = [];
  await page.route('**/gdpr/objections?**', (r) => r.fulfill({json: {items: [record]}}));
  await page.route('**/objections/21/hit-acknowledgement', (r) => {
    counts.push(r.request().postDataJSON().hitCount);
    record = {...record, hitCount: counts.length === 1 ? '3' : '0'};
    return counts.length === 1 ? r.fulfill({status: 409, json: {code: 10}}) : r.fulfill({json: {}});
  });
  const row = await openObjections(page, request);
  const review = row.getByRole('button', {name: 'Mark reviewed'});
  await review.click();
  await expect(row).toContainText('3');
  await review.click();
  await expect(review).toHaveCount(0);
  expect(counts).toEqual(['2', '3']);
});

test('the moderator can retry loading affected photographs and gets feedback if the clipboard is denied', async ({
  page,
  request,
}) => {
  let reads = 0;
  await page.route(/\/api\/v3\/gdpr\/objections(?:\?|$)/u, (r) => r.fulfill({json: {items: [entry]}}));
  await page.route('**/objections/21/affected-pictures', (r) =>
    ++reads === 1
      ? r.fulfill({status: 503, json: {}})
      : r.fulfill({json: {pictureIds: ['701'], pictureIdentities: ['public-photo']}}),
  );
  const row = await openObjections(page, request);
  const load = row.getByRole('button', {name: 'View affected pictures'});
  await load.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await load.click();
  await page.evaluate(() =>
    Object.defineProperty(navigator, 'clipboard', {
      value: {writeText: () => Promise.reject(new DOMException('Denied', 'NotAllowedError'))},
    }),
  );
  await row.getByRole('button', {name: 'Copy public links'}).click();
  await expect(page.getByText('Could not copy to clipboard.')).toBeVisible();
  await expect(row.getByRole('link', {name: '701', exact: true})).toBeVisible();
  expect(reads).toBe(2);
});

test('cleanup candidates keep the objection and restore the preceding page when navigating back', async ({
  page,
  request,
}) => {
  await page.route('**/gdpr/objections?**', (r) => r.fulfill({json: {items: [entry]}}));
  const pages = [];
  await page.route('**/objections/21/cleanup-candidates?**', (r) => {
    const cursor = new URL(r.request().url()).searchParams.get('beforeId');
    pages.push(cursor);
    const second = cursor === '85';
    return r.fulfill({
      json: {
        nextBeforeId: second ? '0' : '85',
        items: [
          {
            id: second ? '84' : '86',
            entityId: second ? '732' : '731',
            foundTime,
            entityType: 'GDPR_OBJECTION_CLEANUP_CANDIDATE_ENTITY_TYPE_COPYRIGHTS_TEXT_PICTURE',
          },
        ],
      },
    });
  });
  const row = await openObjections(page, request);
  await row.getByRole('button', {name: 'View cleanup candidates'}).click();
  await expect(row.getByRole('link', {name: '#731'})).toHaveAttribute('href', '/moder/pictures/731');
  await row.getByRole('button', {name: 'Next'}).click();
  await expect(row.getByRole('link', {name: '#732'})).toHaveAttribute('href', '/moder/pictures/732');
  await row.getByRole('button', {name: 'Previous'}).click();
  await expect(row.getByRole('link', {name: '#731'})).toBeVisible();
  expect(pages).toHaveLength(3);
  expect(pages[2]).toBe(pages[0]);
});

test('a moderator reviews linked comments and resolves one finding without changing its neighbour', async ({
  page,
  request,
}) => {
  const comments = [
    {id: '75', preview: 'First archive reference', route: ['/forums', 'topic', '31']},
    {id: '76', preview: 'Second archive reference', route: ['/forums', 'topic', '32']},
  ];
  await page.route('**/gdpr/objections?**', (r) => r.fulfill({json: {items: [entry]}}));
  await page.route('**/objections/21/cleanup-candidates?**', (r) =>
    r.fulfill({
      json: {
        nextBeforeId: '0',
        items: comments.map((comment, i) => ({
          id: String(85 + i),
          entityId: comment.id,
          foundTime,
          entityType: 'GDPR_OBJECTION_CLEANUP_CANDIDATE_ENTITY_TYPE_COMMENT',
        })),
      },
    }),
  );
  await page.route('**/api/v3/comments?**', (r) => r.fulfill({json: {items: comments}}));
  await page.route('**/cleanup-candidates/86/resolution', (r) => {
    expect(r.request().postDataJSON()).toEqual({foundTime});
    return r.fulfill({json: {}});
  });
  const row = await openObjections(page, request);
  await row.getByRole('button', {name: 'View cleanup candidates'}).click();
  for (const comment of comments) {
    await expect(row.getByRole('link', {name: comment.preview})).toHaveAttribute(
      'href',
      comment.route.join('/') + '#msg' + comment.id,
    );
  }
  const findings = row.locator('li');
  await findings.filter({hasText: comments[1].preview}).getByRole('button', {name: 'Mark resolved'}).click();
  await expect(findings.filter({hasText: comments[1].preview}).getByText('resolved', {exact: true})).toBeVisible();
  await expect(
    findings.filter({hasText: comments[0].preview}).getByRole('button', {name: 'Mark resolved'}),
  ).toBeEnabled();
});
