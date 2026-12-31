import {expect} from '@playwright/test';

import {gotoPage, test} from './browser.mjs';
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
  await gotoPage(page, '/articles/test-drive');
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
  let submissions = 0;
  await page.route('**/api/v3/forums/topics', (route) => {
    const body = route.request().postDataJSON();
    expect(body.message).toBe('Which year is this prototype?');
    expect(body.topic).toMatchObject({subscription: true, themeId: '14'});
    submissions++;
    if (submissions === 1)
      return route.fulfill({
        status: 400,
        json: {
          code: 3,
          details: [
            {
              '@type': 'type.googleapis.com/google.rpc.BadRequest',
              fieldViolations: [{field: 'name', description: 'Choose a more specific subject'}],
            },
          ],
        },
      });
    if (submissions === 2) return route.fulfill({status: 503, json: {}});
    topic = {...body.topic, id: '58', status: 'open'};
    return route.fulfill({json: {id: '58'}});
  });
  await page.route('**/api/v3/forums/topics/58', (route) => route.fulfill({json: topic}));
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/forums');
  await page.getByRole('link', {name: 'Vehicle identification'}).click();
  await page.getByRole('link', {name: 'Create new topic'}).click();
  const submit = page.getByRole('button', {name: 'send', exact: true});
  await expect(submit).toBeDisabled();
  await page.getByLabel('Subject').fill('Prototype');
  await page.getByLabel('Message', {exact: true}).fill('Which year is this prototype?');
  await page.getByLabel('Subscribe to new messages').check();
  await submit.click();
  await expect(page.getByText('Choose a more specific subject')).toBeVisible();
  await page.getByLabel('Subject').fill('Dating the prototype');
  await submit.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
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

test('deleting a comment after cancelling an edit removes the comment after the server confirms', async ({
  page,
  request,
}) => {
  let writes = 0;
  await page.route(/\/comments\/76(?:\?|$)/u, (route) => {
    expect(route.request().postDataJSON()).toEqual({deleted: true});
    ++writes;
    return route.fulfill({json: {removed: true, topicDeleted: false}});
  });
  const row = await signedInDiscussion(page, request, '41');
  await row.getByRole('button', {name: 'Edit'}).click();
  await row.getByRole('textbox', {name: 'Comment'}).fill('Unsaved edit');
  await row.getByRole('button', {name: 'Cancel'}).click();
  await row.getByRole('button', {name: 'Delete'}).click();
  await expect(row).toHaveCount(0);
  expect(writes).toBe(1);
  await expect(page.getByRole('heading', {name: 'Road test', exact: true})).toBeVisible();
});

test('the comment vote list separates supporters and opponents after a retriable error', async ({page, request}) => {
  let tries = 0;
  await page.route('**/api/v3/comments/76/votes', (route) =>
    ++tries === 1
      ? route.fulfill({status: 503, json: {}})
      : route.fulfill({
          json: {
            items: [
              {value: 'POSITIVE', user: {id: '81', name: 'Ada', identity: 'ada'}},
              {value: 'NEGATIVE', user: {id: '82', name: 'Nora', identity: 'nora'}},
            ],
          },
        }),
  );
  const row = await signedInDiscussion(page, request, '84');
  await row.getByRole('button', {name: /Votes/}).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', {name: 'Refresh'}).click();
  await expect(dialog.locator('p').filter({hasText: '+1'}).getByRole('link', {name: 'Ada'})).toHaveAttribute(
    'href',
    '/users/ada',
  );
  await expect(dialog.locator('p').filter({hasText: '-1'}).getByRole('link', {name: 'Nora'})).toHaveAttribute(
    'href',
    '/users/nora',
  );
});

test('after posting a new root comment the author is sent to its page and anchor', async ({page, request}) => {
  let posted = false;
  await page.route('**/api/v3/comments?**', (route) => {
    const params = new URL(route.request().url()).searchParams;
    return route.fulfill({
      json: {
        items: posted && params.get('page') === '2' ? [{...message, id: '93', text: 'Identified model year'}] : [],
      },
    });
  });
  await page.route('**/api/v3/comments', (route) => {
    expect(route.request().postDataJSON().message).toBe('Identified model year');
    posted = true;
    return route.fulfill({json: {id: '93'}});
  });
  await page.route('**/api/v3/comments/93/page?**', (route) => route.fulfill({json: {page: 2}}));
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/articles/test-drive');
  await page.getByRole('textbox', {name: 'Comment'}).fill('Identified model year');
  await page.getByRole('button', {name: 'Send', exact: true}).click();
  await expect(page).toHaveURL(/=2#msg93$/);
  await expect(page.locator('#msg93')).toContainText('Identified model year');
});
test('a remote comment anchor can retry independently while the current discussion stays visible', async ({
  page,
  request,
}) => {
  let tries = 0;
  await page.route('**/api/v3/users?**', (route) =>
    route.fulfill({json: {items: [{id: '41', identity: 'reader', name: 'Reader'}]}}),
  );
  await page.route('**/api/v3/comments?**', (route) => {
    const params = new URL(route.request().url()).searchParams;
    if (params.get('ids') === '94') {
      if (++tries === 1) return route.fulfill({status: 503, json: {message: 'Anchor unavailable'}});
      return route.fulfill({json: {items: [{...message, id: '94', text: 'Focused comment'}]}});
    }
    return route.fulfill({json: {items: [message]}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/articles/test-drive#msg94');
  const discussion = page.locator('app-comments');
  await expect(discussion.locator('#msg76')).toContainText('Original identification');
  await expect(discussion.getByRole('alert').filter({hasText: 'Anchor unavailable'})).toBeVisible();
  await discussion.getByRole('button', {name: 'Refresh', exact: true}).click();
  await expect(discussion.locator('#msg94')).toContainText('Focused comment');
});

test('moderator comment searches can combine and independently clear an author and a catalogue object', async ({
  page,
  request,
}) => {
  const author = {id: '84', name: 'Test Photographer', identity: 'test-photographer'};
  await page.route('**/api/v3/users?**', (route) => route.fulfill({json: {items: [author]}}));
  await page.route('**/api/v3/users/84?**', (route) => route.fulfill({json: author}));
  await page.route('**/api/v3/items/search', (route) =>
    route.fulfill({json: {items: [{id: '42', nameText: 'Lancia Delta', nameHtml: 'Lancia Delta'}]}}),
  );
  await signIn(page, request, '/moder/comments?page=3', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByLabel('User №').fill('Photographer');
  await page.getByRole('option', {name: /Photographer/}).click();
  await expect(page).toHaveURL(/user_id=84/);
  await page.getByLabel('Item', {exact: true}).fill('Delta');
  await page.getByRole('option', {name: /Lancia Delta/}).click();
  await expect(page).toHaveURL(/pictures_of_item_id=42/);
  expect(new URL(page.url()).searchParams.has('page')).toBe(false);
  await page.getByRole('button', {name: 'Clear user filter'}).click();
  await expect.poll(() => new URL(page.url()).searchParams.has('user_id')).toBe(false);
  await expect(page.getByLabel('Item', {exact: true})).toHaveValue('Lancia Delta');
  await page.getByRole('button', {name: /^Remove\s*Item$/}).click();
  await expect(page).toHaveURL(/\/moder\/comments$/);
});

test('deleting a comment with replies retains its thread and closes the open reply form', async ({page, request}) => {
  const child = {...message, id: '77', authorId: '84', parentId: '76', text: 'Surviving reply'};
  await page.route('**/api/v3/comments?**', (r) =>
    r.fulfill({json: {items: [{...message, deleted: false, replies: [child]}]}}),
  );
  let tries = 0;
  await page.route(/\/comments\/76(?:\?|$)/u, (r) =>
    ++tries === 1
      ? r.fulfill({status: 503, json: {message: 'Change unavailable'}})
      : r.fulfill({json: {removed: false, deletedAt: '2026-12-01T10:00:00Z'}}),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/articles/test-drive');
  const comment = page.locator('#msg76');
  await comment.getByRole('button', {name: 'reply', exact: true}).first().click();
  await comment.getByRole('button', {name: 'Delete', exact: true}).click();
  await expect(page.getByRole('alert').filter({hasText: 'Change unavailable'})).toBeVisible();
  await comment.getByRole('button', {name: 'Delete', exact: true}).click();
  await expect(comment.getByText('Deleted', {exact: true})).toBeVisible();
  await expect(page.locator('#msg77')).toContainText('Surviving reply');
  await expect(comment.getByRole('textbox')).toHaveCount(0);
});

test('a nested reply survives validation and network errors and appears only under its own parent', async ({
  page,
  request,
}) => {
  const child = {...message, id: '78', authorId: '84', parentId: '76', text: 'Related model'};
  await page.route('**/api/v3/comments?**', (r) =>
    r.fulfill({
      json: {
        items: [
          {...message, id: '71', text: 'Other topic'},
          {...message, id: '72', replies: [{...child, id: '73', parentId: '72'}]},
          {...message, replies: [child]},
        ],
      },
    }),
  );
  let attempts = 0,
    reply;
  await page.route('**/api/v3/comments', (r) => {
    const {parentId, itemId, typeId, message: text} = r.request().postDataJSON();
    expect(parentId).toBe('78');
    attempts++;
    if (attempts === 1)
      return r.fulfill({
        status: 400,
        json: {
          code: 3,
          details: [
            {
              '@type': 'type.googleapis.com/google.rpc.BadRequest',
              fieldViolations: [{field: 'message', description: 'Give the model year'}],
            },
          ],
        },
      });
    if (attempts === 2) return r.fulfill({status: 503, json: {message: 'Reply temporarily unavailable'}});
    reply = {...message, id: '79', parentId, itemId, typeId, text};
    return r.fulfill({json: {id: '79'}});
  });
  await page.route('**/api/v3/comments/79?**', (r) => r.fulfill({json: reply}));
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/articles/test-drive');
  const row = page.locator('#msg78');
  const respond = row.getByRole('button', {name: 'reply', exact: true});
  await respond.click();
  await row.getByRole('button', {name: 'Cancel'}).click();
  await respond.click();
  const draft = row.getByRole('textbox', {name: 'Comment'});
  await draft.fill('Confirmed prototype');
  const send = row.getByRole('button', {name: 'Send'});
  await send.click();
  await expect(row.getByText('Give the model year')).toBeVisible();
  await draft.fill('Confirmed 1988 prototype');
  await send.click();
  await expect(page.getByRole('alert').filter({hasText: 'Reply temporarily unavailable'})).toBeVisible();
  await expect(draft).toHaveValue('Confirmed 1988 prototype');
  await send.click();
  await expect(row.locator('#msg79')).toContainText('Confirmed 1988 prototype');
  await expect(page.locator('#msg72 #msg79')).toHaveCount(0);
});

test('deleting the final message in a forum topic returns the reader to the forum index', async ({page, request}) => {
  await page.route('**/api/v3/comments?**', (route) =>
    route.fulfill({json: {items: [{...message, itemId: '57', typeId: 'FORUMS_TYPE_ID'}]}}),
  );
  await page.route(/\/api\/v3\/comments\/76(?:\?|$)/u, (route) => {
    expect(route.request().postDataJSON()).toEqual({deleted: true});
    return route.fulfill({json: {removed: true, topicDeleted: true}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/forums/topic/57');
  await page.locator('#msg76').getByRole('button', {name: 'Delete'}).click();
  await expect(page).toHaveURL(/\/forums$/);
});

test('a saved reply is recovered from the discussion if the individual comment cannot be loaded', async ({
  page,
  request,
}) => {
  let reply;
  await page.route('**/api/v3/comments?**', (route) =>
    route.fulfill({json: {items: [{...message, authorId: '84', replies: reply ? [reply] : []}]}}),
  );
  await page.route('**/api/v3/comments', (route) => {
    const {parentId, itemId, typeId, message: text} = route.request().postDataJSON();
    expect(parentId).toBe('76');
    reply = {...message, parentId, itemId, typeId, text, id: '77'};
    return route.fulfill({json: {id: '77'}});
  });
  await page.route('**/api/v3/comments/77?**', (route) => route.fulfill({status: 503, json: {}}));
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/articles/test-drive');
  const row = page.locator('#msg76');
  await row.getByRole('button', {name: 'reply', exact: true}).click();
  await row.getByRole('textbox', {name: 'Comment'}).fill('Match confirmed in the archive');
  await row.getByRole('button', {name: 'Send'}).click();
  await expect(row.locator('#msg77')).toContainText('Match confirmed in the archive');
  await expect(row.getByRole('textbox')).toHaveCount(0);
});

for (const failPageLookup of [true, false]) {
  test(
    'a posted comment stays in its discussion ' +
      (failPageLookup ? 'when its page lookup fails' : 'when already on its page'),
    async ({page, request}) => {
      const posted = [];
      await page.route('**/api/v3/comments?**', (route) => route.fulfill({json: {items: [message, ...posted]}}));
      await page.route('**/api/v3/comments', (route) => {
        const body = route.request().postDataJSON();
        expect(body).toMatchObject({parentId: '0', moderatorAttention: true});
        posted.push({...message, id: '93', text: body.message});
        return route.fulfill({json: {id: '93'}});
      });
      await page.route('**/api/v3/comments/93/page?**', (route) =>
        failPageLookup ? route.fulfill({status: 503, json: {}}) : route.fulfill({json: {page: 1}}),
      );
      await signIn(page, request, '/account/email');
      await page.getByRole('button', {name: 'Reject non-essential'}).click();
      await gotoPage(page, '/articles/test-drive');
      const draft = page.getByRole('textbox', {name: 'Comment'});
      const attention = page.getByRole('checkbox', {name: 'It requires attention of moderators'});
      await draft.fill('Please verify the date');
      await attention.check();
      await page.getByRole('button', {name: 'Send', exact: true}).click();
      await expect(page.locator('#msg93')).toContainText('Please verify the date');
      await expect(page.locator('#msg76')).toBeVisible();
      await expect(draft).toHaveValue('');
      await expect(attention).not.toBeChecked();
      await expect(page).toHaveURL(/\/articles\/test-drive$/);
      expect(posted).toHaveLength(1);
    },
  );
}

test('switching a moderator reply between plain and resolved preserves typed text and removes only the suggested reply', async ({
  page,
  request,
}) => {
  await page.route('**/api/v3/comments?**', (route) =>
    route.fulfill({json: {items: [{...message, authorId: '84', moderatorAttention: 'REQUIRED'}]}}),
  );
  await signIn(page, request, '/account/email', 'ui-moder');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/articles/test-drive');
  const row = page.locator('#msg76');
  const resolve = row.getByRole('button', {name: 'reply & resolve'});
  const plain = row.getByRole('button', {name: 'reply', exact: true});
  const draft = row.getByRole('textbox', {name: 'Comment'});
  await resolve.click();
  await expect(draft).toHaveValue('Fixed');
  await plain.click();
  await expect(draft).toHaveValue('');
  await draft.fill('The year is correct; checking the source.');
  await resolve.click();
  await expect(draft).toHaveValue('The year is correct; checking the source.');
  await plain.click();
  await expect(draft).toHaveValue('The year is correct; checking the source.');
});

test('a contributor credits another member and embeds two referenced photographs in a comment', async ({
  page,
  request,
}) => {
  const text = [
    'Source: https://en.wheelsage.org/users/test-photographer',
    '',
    'First https://www.autowp.ru/picture/000701 and second https://en.wheelsage.org/picture/tx7abd in the archive.',
    'More at www.example.test/archive',
  ].join('\n');
  await page.route('**/api/v3/pictures/lookup', (route) => {
    const ref = route.request().postDataJSON().options;
    const identity = ref.id === '701' ? 'tx7abc' : ref.identity;
    expect(['tx7abc', 'tx7abd']).toContain(identity);
    return route.fulfill({
      json: {
        id: identity === 'tx7abc' ? '701' : '702',
        identity,
        nameText: 'Archive ' + identity,
        thumbMedium: {src: '/favicons/favicon-32x32.png'},
      },
    });
  });
  await page.route('**/api/v3/comments/76?**', (route) => {
    expect(route.request().postDataJSON().text).toBe(text);
    return route.fulfill({json: {text, updateTime: '2025-01-04T13:00:00Z'}});
  });
  const row = await signedInDiscussion(page, request, '41');
  await row.getByRole('button', {name: 'Edit'}).click();
  await row.getByRole('textbox', {name: 'Comment'}).fill(text);
  await row.getByRole('button', {name: 'Save'}).click();
  const content = row.locator('app-user-text');
  await expect(content.getByRole('link', {name: 'Test Photographer'})).toHaveAttribute(
    'href',
    '/users/test-photographer',
  );
  for (const identity of ['tx7abc', 'tx7abd']) {
    await expect(content.getByRole('link', {name: 'Archive ' + identity})).toHaveAttribute(
      'href',
      '/picture/' + identity,
    );
  }
  await expect(content).toContainText('in the archive.');
  await expect(content.getByRole('link', {name: 'https://www.example.test/archive'})).toHaveAttribute(
    'href',
    'https://www.example.test/archive',
  );
});
