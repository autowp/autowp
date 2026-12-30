import {expect} from '@playwright/test';

import {gotoPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

const sections = [
  {id: '14', name: 'Research', subthemes: []},
  {id: '15', name: 'Collections', disableTopics: true, subthemes: [{id: '16', name: 'Restorations', subthemes: []}]},
];

async function openMove(page, request, path) {
  await page.route('**/api/v3/forums/sections?**', (route) => route.fulfill({json: {items: sections}}));
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, path);
}

test('a topic can move to a nested destination that accepts topics', async ({page, request}) => {
  const attempts = [];
  let topic = {id: '57', themeId: '14', status: 'open', name: 'Prototype chronology'};
  await page.route('**/api/v3/forums/topics/57*', (route) => {
    if (route.request().method() === 'PATCH') {
      const expected = new URL(route.request().url()).searchParams.get('expectedThemeId');
      attempts.push(expected);
      if (attempts.length === 1) {
        topic = {...topic, themeId: '15'};
        return route.fulfill({status: 409, json: {code: 10, message: 'Topic has moved'}});
      }
      expect(expected).toBe('15');
      expect(route.request().postDataJSON()).toEqual({themeId: '16'});
      topic = {...topic, themeId: '16'};
      return route.fulfill({json: {}});
    }
    return route.fulfill({json: topic});
  });
  await openMove(page, request, '/forums/move-topic?topic_id=57');
  await expect(page.getByRole('button', {name: 'Research'})).toBeDisabled();
  await expect(page.getByRole('button', {name: 'Collections', exact: true})).toHaveCount(0);
  await page.getByRole('button', {name: 'Collections / Restorations'}).click();
  await expect(page.getByRole('button', {name: 'Research'})).toBeEnabled();
  await page.getByRole('button', {name: 'Collections / Restorations'}).click();
  await expect(page).toHaveURL(/\/forums\/topic\/57$/);
  expect(topic.themeId).toBe('16');
});

test('moving an individual forum reply opens its new topic at the message anchor', async ({page, request}) => {
  await page.route('**/api/v3/forums/topics?**', (route) => {
    const params = new URL(route.request().url()).searchParams;
    expect(params.get('openOnly')).toBe('true');
    return route.fulfill({json: {items: [{id: '57', name: 'Prototype chronology'}]}});
  });
  let moves = 0;
  await page.route('**/api/v3/comments/91/discussion', (route) => {
    expect(route.request().postDataJSON()).toMatchObject({expectedTopicId: '55', itemId: '57'});
    if (++moves === 1) return route.fulfill({status: 503, json: {message: 'Move temporarily unavailable'}});
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/comments/91/page?**', (route) =>
    route.fulfill({json: {itemId: '57', typeId: 'FORUMS_TYPE_ID', page: 2}}),
  );
  await openMove(page, request, '/forums/move-message?source_topic_id=55&message_id=91');
  await page.getByRole('link', {name: 'Collections / Restorations'}).click();
  await page.getByRole('button', {name: 'Prototype chronology'}).click();
  await expect(page.getByRole('alert').filter({hasText: 'Move temporarily unavailable'})).toBeVisible();
  await page.getByRole('button', {name: 'Prototype chronology'}).click();
  await expect(page).toHaveURL(/\/forums\/topic\/57\?page=2#msg91/);
});
