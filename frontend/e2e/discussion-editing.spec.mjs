import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test.use({actionTimeout: 10000});

const message = {
  id: '76',
  parentId: '0',
  authorId: '41',
  text: 'Original identification',
  replies: [],
  vote: 0,
  createTime: '2025-01-03T13:00:00Z',
};

async function signedInDiscussion(page, request, authorId) {
  await page.route('**/api/v3/comments?**', (route) => route.fulfill({json: {items: [{...message, authorId}]}}));
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.goto('/articles/test-drive');
  return page.locator('#msg76');
}

test('editing a stale comment preserves the draft until its author accepts the current revision', async ({
  page,
  request,
}) => {
  let conflict = true,
    text = 'Revised identification';
  await page.route('**/api/v3/comments/76?**', (route) => {
    if (route.request().method() === 'GET') return route.fulfill({json: {...message, text}});
    if (conflict) {
      conflict = false;
      return route.fulfill({status: 409, json: {code: 10, message: 'Revision conflict'}});
    }
    text = route.request().postDataJSON().text;
    return route.fulfill({json: {text, updateTime: '2025-01-04T13:00:00Z'}});
  });
  const row = await signedInDiscussion(page, request, '41');
  await row.getByRole('button', {name: 'Edit'}).click();
  const draft = row.getByRole('textbox', {name: 'Comment'});
  await draft.fill('Confirmed prototype');
  const save = row.getByRole('button', {name: 'Save'});
  await save.click();
  await expect(row.getByRole('alert')).toContainText('Revised identification');
  await expect(save).toBeDisabled();
  await row.getByRole('button', {name: 'Apply'}).click();
  await expect(draft).toHaveValue('Confirmed prototype');
  await save.click();
  await expect(row).toContainText('Confirmed prototype');
  await expect(draft).toHaveCount(0);
});

test('voting and replying to a comment keeps the new reply under the selected parent', async ({page, request}) => {
  let reply;
  await page.route('**/api/v3/comments/76/votes/me', (route) => {
    expect(route.request().postDataJSON()).toEqual({vote: 1});
    return route.fulfill({json: {votes: 1}});
  });
  await page.route('**/api/v3/comments', (route) => {
    const {parentId, itemId, typeId, message: text} = route.request().postDataJSON();
    expect(parentId).toBe('76');
    reply = {...message, parentId, itemId, typeId, text, id: '77'};
    return route.fulfill({json: {id: '77'}});
  });
  await page.route('**/api/v3/comments/77?**', (route) => route.fulfill({json: reply}));
  const row = await signedInDiscussion(page, request, '84');
  const like = row.getByRole('button', {name: 'Like', exact: true});
  await like.click();
  await expect(like).toHaveAttribute('aria-pressed', 'true');
  await row.getByRole('button', {name: 'reply', exact: true}).click();
  await row.getByRole('textbox', {name: 'Comment'}).fill('Confirmed by the archive');
  await row.getByRole('button', {name: 'Send'}).click();
  await expect(row.locator('#msg77')).toContainText('Confirmed by the archive');
  await expect(row.getByRole('textbox')).toHaveCount(0);
});

test('a reader opens the newly created topic with the subscription selected on the form', async ({page, request}) => {
  let topic;
  await page.route('**/api/v3/forums/topics', (route) => {
    const body = route.request().postDataJSON();
    expect(body.message).toBe('Which year is this prototype?');
    expect(body.topic).toMatchObject({subscription: true, themeId: '14'});
    topic = {...body.topic, id: '58', status: 'open'};
    return route.fulfill({json: {id: '58'}});
  });
  await page.route('**/api/v3/forums/topics/58', (route) => route.fulfill({json: topic}));
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.goto('/forums/new-topic/14');
  const submit = page.getByRole('button', {name: 'send', exact: true});
  await expect(submit).toBeDisabled();
  await page.getByLabel('Subject').fill('Dating the prototype');
  await page.getByLabel('Message', {exact: true}).fill('Which year is this prototype?');
  await page.getByLabel('Subscribe to new messages').check();
  await submit.click();
  await expect(page.getByRole('heading', {name: 'Dating the prototype'})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Unsubscribe from notifications'})).toBeVisible();
});

test('a catalogue translator updates just one translation of a parent relation', async ({page, request}) => {
  const parent = {
    itemId: '42',
    parentId: '41',
    catname: 'delta',
    type: 'ITEM_TYPE_DEFAULT',
    item: {id: '42', nameHtml: 'Delta'},
    parent: {id: '41', nameHtml: 'Lancia'},
    translations: [
      {language: 'en', name: 'Prototype'},
      {language: 'ru', name: 'Прототип'},
    ],
  };
  await page.route('**/api/v3/catalogue/languages', (route) => route.fulfill({json: {languages: ['en', 'ru']}}));
  let patch;
  await page.route('**/api/v3/items/42/parents/41?**', (route) => {
    if (route.request().method() === 'GET') return route.fulfill({json: parent});
    patch = route.request().postDataJSON();
    expect([...new URL(route.request().url()).searchParams.keys()]).toEqual(['expectedRevisions[translations.en]']);
    return route.fulfill({
      json: {itemParent: {...parent, translations: [...patch.translations, parent.translations[1]]}},
    });
  });
  await signIn(page, request, '/moder/item-parent/42/41', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await expect(page.getByLabel('Catname')).toBeDisabled();
  await page.getByLabel('EN Name').fill('Production prototype');
  const submit = page.getByRole('button', {name: 'Submit'});
  await submit.click();
  await expect.poll(() => patch).toEqual({translations: [{language: 'en', name: 'Production prototype'}]});
  await expect(submit).toBeDisabled();
  await expect(page.getByLabel('RU Name')).toHaveValue('Прототип');
});

test('changing moderator attention keeps the item filter and returns to the first page of comments', async ({
  page,
  request,
}) => {
  await page.route('**/api/v3/comments?**', (route) => {
    const params = new URL(route.request().url()).searchParams;
    return route.fulfill({
      json: {
        items:
          params.get('moderatorAttention') === 'COMPLETE' && params.get('picturesOfItemId') === '42'
            ? [{id: '76', authorId: '0', preview: 'Identification confirmed', route: ['/picture', 'tx7abc']}]
            : [],
      },
    });
  });
  await signIn(page, request, '/moder/comments?pictures_of_item_id=42&page=3', 'ui-moder');
  await expect(page.getByLabel('Item', {exact: true})).toHaveValue('Lancia Delta');
  await page.getByLabel('Moderator attention').selectOption({label: 'Resolved'});
  await expect(page.getByRole('link', {name: 'Identification confirmed'})).toHaveAttribute(
    'href',
    '/picture/tx7abc#msg76',
  );
  expect(new URL(page.url()).searchParams.has('page')).toBe(false);
});
