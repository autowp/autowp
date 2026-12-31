import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';

test('article list renders on the server and opens the article without fetching the list again', async ({page}) => {
  const listRequests = [];
  page.on('request', (req) => {
    if (new URL(req.url()).pathname === '/api/v3/articles') listRequests.push(req.url());
  });
  const document = await openPage(page, '/articles');
  expect(document.status()).toBe(200);
  const serverTitle = await page.evaluate(
    (html) => {
      const rendered = new globalThis.DOMParser().parseFromString(html, 'text/html');
      return rendered.querySelector('a[href="/articles/test-drive"]')?.textContent.trim();
    },
    await document.text(),
  );
  expect(serverTitle).toBe('Road test');
  const comments = page.waitForRequest((req) => new URL(req.url()).pathname === '/api/v3/comments');
  const detail = page.waitForResponse((response) => new URL(response.url()).pathname === '/api/v3/articles/test-drive');
  await page.getByRole('link', {name: 'Road test', exact: true}).click();
  expect((await detail).status()).toBe(200);
  await expect(page.getByRole('heading', {name: 'Road test'})).toBeVisible();
  await expect(page.getByText('The prototype drove 400 kilometres.')).toBeVisible();
  const query = new URL((await comments).url()).searchParams;
  expect(query.get('itemId')).toBe('9007199254740993');
  expect(query.get('typeId')).toBe('ARTICLES_TYPE_ID');
  expect(query.get('fields.replies')).toBe('true');
  expect(listRequests).toEqual([]);
});

test('article can be reopened locally after a temporary API failure', async ({page}) => {
  await openPage(page, '/articles');
  await page.route(
    '**/api/v3/articles/test-drive',
    (route) => route.fulfill({status: 503, json: {message: 'Unavailable'}}),
    {times: 1},
  );
  await page.getByRole('link', {name: 'Road test', exact: true}).click();
  await page.getByRole('button', {name: 'Refresh'}).click();
  await expect(page.getByRole('heading', {name: 'Road test'})).toBeVisible();
});

test('feedback validates required fields, submits JSON and shows confirmation', async ({page}) => {
  await openPage(page, '/tos');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'More', exact: true}).click();
  await page.locator('#main-nav').getByRole('link', {name: 'Feedback', exact: true}).click();
  const submit = page.getByRole('button', {name: 'Submit'});
  await expect(submit).toBeDisabled();
  await page.getByLabel('Your name').fill('Test reader');
  await page.getByLabel('E-mail').fill('reader@example.org');
  await page.getByLabel('Message', {exact: true}).fill('The photograph is missing.');
  const posted = page.waitForRequest(
    (req) => req.method() === 'POST' && new URL(req.url()).pathname === '/api/v3/feedback',
  );
  await submit.click();
  const request = await posted;
  expect(request.postDataJSON()).toEqual({
    name: 'Test reader',
    email: 'reader@example.org',
    message: 'The photograph is missing.',
    captcha: '',
  });
  expect(new URL(request.url()).searchParams.get('requestId')).toBeTruthy();
  await expect(page.getByRole('heading', {name: 'Message sent'})).toBeVisible();
});

test('a direct link to a missing article returns HTTP 404 and shows the not-found page', async ({page}) => {
  const document = await openPage(page, '/articles/missing');
  expect(document.status()).toBe(404);
  await expect(page.getByRole('heading', {name: 'Page not found'})).toBeVisible();
});

test('server feedback validation preserves the message and starts a fresh request after correction', async ({page}) => {
  const sends = [];
  await page.route('**/api/v3/feedback?**', (route) => {
    sends.push({
      body: route.request().postDataJSON(),
      key: new URL(route.request().url()).searchParams.get('requestId'),
    });
    return sends.length === 1
      ? route.fulfill({
          status: 400,
          json: {
            code: 3,
            details: [
              {
                '@type': 'type.googleapis.com/google.rpc.BadRequest',
                fieldViolations: [{field: 'email', description: 'Use a contactable address'}],
              },
            ],
          },
        })
      : route.fulfill({json: {}});
  });
  await openPage(page, '/feedback');
  await page.getByLabel('Your name').fill('Archivist');
  const email = page.getByLabel('E-mail'),
    message = page.getByLabel('Message', {exact: true}),
    send = page.getByRole('button', {name: 'Submit'});
  await email.fill('old@example.test');
  await message.fill('Museum opening dates');
  await send.click();
  await expect(page.getByText('Use a contactable address')).toBeVisible();
  await expect(message).toHaveValue('Museum opening dates');
  await email.fill('new@example.test');
  await send.click();
  await expect(page.getByRole('heading', {name: 'Message sent'})).toBeVisible();
  expect(sends[1].key).toBeTruthy();
  expect(sends[1].key).not.toBe(sends[0].key);
  expect(sends[1].body.email).toBe('new@example.test');
});
