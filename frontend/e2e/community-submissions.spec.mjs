import {expect} from '@playwright/test';

import {gotoPage, openPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test('a guest retries a copyright appeal without changing the notice or its submission key', async ({page}) => {
  const attempts = [];
  await page.route('**/api/v3/content-reports', (route) => {
    attempts.push(route.request().postDataJSON());
    return attempts.length === 1
      ? route.fulfill({status: 503, json: {message: 'Temporary failure'}})
      : route.fulfill({json: {}});
  });
  await openPage(page, '/copyright');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('button', {name: 'Appeal a takedown'}).click();
  await page.getByLabel(/Address .* or identifier/).fill('Photo 731');
  await page.getByLabel('Why you believe the removal was a mistake').fill('I took this photograph.');
  await page.getByLabel('Your name').fill('Archive owner');
  await page.getByLabel('Your e-mail').fill('reader@example.test');
  await page.getByLabel('The information above is accurate', {exact: true}).check();
  const submit = page.locator('app-copyright button[type=submit]');
  await submit.click();
  await expect.poll(() => attempts.length).toBe(1);
  await expect(submit).toBeEnabled();
  await submit.click();
  await expect(page.getByText('Thank you — your message has been sent.')).toBeVisible();
  expect(attempts[0]).toMatchObject({
    requestId: expect.any(String),
    notice: {appeal: true, material: 'Photo 731', details: 'I took this photograph.'},
  });
  expect(attempts[1]).toEqual(attempts[0]);
});

test('a multi-choice ballot is retried intact and confirmation survives a results outage', async ({page, request}) => {
  const ballots = [];
  await page.route('**/api/v3/votings/37', (route) =>
    ballots.length === 2
      ? route.fulfill({status: 503, json: {message: 'Results unavailable'}})
      : route.fulfill({
          json: {
            id: 37,
            name: 'Choose a prototype',
            text: 'Choose two designs',
            multivariant: true,
            canVote: true,
            variants: [
              {id: 81, name: 'Coupe', votes: 0, percent: 0},
              {id: 82, name: 'Roadster', votes: 0, percent: 0},
            ],
          },
        }),
  );
  await page.route('**/api/v3/votings/37/votes', (route) => {
    ballots.push(route.request().postDataJSON());
    return ballots.length === 1
      ? route.fulfill({status: 503, json: {message: 'Temporary failure'}})
      : route.fulfill({json: {}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/voting/37');
  const vote = page.getByRole('button', {name: 'Vote', exact: true});
  await expect(vote).toBeDisabled();
  await page.getByRole('checkbox', {name: 'Coupe'}).check();
  await page.getByRole('checkbox', {name: 'Roadster'}).check();
  await vote.click();
  await expect(page.getByText(/Your vote was recorded/)).toBeVisible();
  await expect(vote).toHaveCount(0);
  expect(ballots).toEqual([{votingVariantVoteIds: [81, 82]}, {votingVariantVoteIds: [81, 82]}]);
});

test('a reader changes their single choice before submitting and finds their vote in the results', async ({
  page,
  request,
}) => {
  let voted = false;
  await page.route('**/api/v3/votings/37', (route) =>
    route.fulfill({
      json: {
        id: 37,
        name: 'Choose a prototype',
        canVote: !voted,
        variants: [
          {id: 81, name: 'Coupe', votes: 0, percent: 0},
          {id: 82, name: 'Roadster', votes: voted ? 1 : 0, percent: voted ? 100 : 0},
        ],
      },
    }),
  );
  await page.route('**/api/v3/votings/37/votes', (route) => {
    expect(route.request().postDataJSON()).toEqual({votingVariantVoteIds: [82]});
    voted = true;
    return route.fulfill({json: {}});
  });
  await page.route('**/api/v3/voting-variants/82/voters?**', (route) =>
    route.fulfill({json: {userIds: ['41'], nextAfterUserId: '0'}}),
  );
  await page.route('**/api/v3/users?**', (route) =>
    route.fulfill({json: {items: [{id: '41', identity: 'ui-reader', name: 'UI Reader'}]}}),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/voting/37');
  const coupe = page.getByRole('radio', {name: 'Coupe'});
  await coupe.check();
  await page.getByRole('radio', {name: 'Roadster'}).check();
  await expect(coupe).not.toBeChecked();
  await page.getByRole('button', {name: 'Vote', exact: true}).click();
  const result = page
    .locator('.mb-3')
    .filter({has: page.getByRole('button', {name: 'Who voted?'})})
    .filter({hasText: 'Roadster'});
  await expect(result.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '100');
  await result.getByRole('button', {name: 'Who voted?'}).click();
  await expect(page.getByRole('dialog').getByRole('link', {name: 'UI Reader'})).toHaveAttribute(
    'href',
    '/users/ui-reader',
  );
});

test('an open poll reloads its ballot at the start and its result at the end of voting', async ({page, request}) => {
  const begin = Date.now() + 120000,
    end = begin + 60000;
  let stage = 'upcoming';
  await page.route('**/api/v3/votings/37', (route) =>
    route.fulfill({
      json: {
        id: 37,
        name: 'Design poll',
        text: stage,
        beginDate: new Date(begin).toISOString(),
        endDate: new Date(end).toISOString(),
        canVote: stage === 'open',
        variants: [{id: 81, name: 'Coupe', votes: 0, percent: 0}],
      },
    }),
  );
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.clock.install({time: new Date(begin - 120000)});
  await gotoPage(page, '/voting/37');
  const text = page.locator('.voting-text'),
    vote = page.getByRole('button', {name: 'Vote', exact: true});
  await expect(text).toHaveText('upcoming');
  await expect(vote).toHaveCount(0);
  stage = 'open';
  await page.clock.fastForward(120001);
  await expect(vote).toBeVisible();
  stage = 'closed';
  await page.clock.fastForward(60001);
  await expect(text).toHaveText('closed');
  await expect(vote).toHaveCount(0);
});

test('a copyright notice retains its evidence while correcting a rejected contact address', async ({page}) => {
  const notices = [];
  await page.route('**/api/v3/content-reports', (r) => {
    notices.push(r.request().postDataJSON().notice);
    return notices.length === 1
      ? r.fulfill({
          status: 400,
          json: {
            code: 3,
            details: [
              {
                '@type': 'type.googleapis.com/google.rpc.BadRequest',
                fieldViolations: [{field: 'email', description: 'Use a monitored contact address'}],
              },
            ],
          },
        })
      : r.fulfill({json: {}});
  });
  await openPage(page, '/copyright');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByLabel('Address (URL) of the material on the Site').fill('https://en.wheelsage.org/picture/tx7abc');
  const work = page.getByLabel(/Identify the work/);
  await work.fill('The original archive photograph from 1988.');
  await page.getByLabel('Your name').fill('Archive owner');
  const email = page.getByLabel('Your e-mail');
  await email.fill('old@example.test');
  await page.getByLabel(/I believe in good faith/).check();
  await page.getByLabel(/The information above is accurate/).check();
  const submit = page.locator('app-copyright button[type=submit]');
  await submit.click();
  await expect(page.getByText('Use a monitored contact address')).toBeVisible();
  await expect(work).toHaveValue('The original archive photograph from 1988.');
  await email.fill('reader@example.test');
  await submit.click();
  await expect(page.getByText('Thank you — your message has been sent.')).toBeVisible();
  expect(notices[1].material).toBe(notices[0].material);
});

test('a rejected ballot reloads the poll and shows the winning result without resubmitting', async ({
  page,
  request,
}) => {
  let votes = 0;
  await page.route('**/api/v3/votings/37', (route) =>
    route.fulfill({
      json: {
        id: 37,
        name: 'Choose a prototype',
        canVote: votes === 0,
        variants: [{id: 81, name: 'Roadster', votes: votes ? 7 : 0, percent: votes ? 100 : 0}],
      },
    }),
  );
  await page.route('**/api/v3/votings/37/votes', (route) => {
    votes++;
    expect(route.request().postDataJSON()).toEqual({votingVariantVoteIds: [81]});
    return route.fulfill({status: 409, json: {message: 'Voting has ended'}});
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await gotoPage(page, '/voting/37');
  await page.getByRole('radio', {name: 'Roadster'}).check();
  await page.getByRole('button', {name: 'Vote', exact: true}).click();
  await expect(page.getByRole('alert').filter({hasText: '409'})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Who voted?'})).toBeVisible();
  await expect(page.getByRole('button', {name: 'Vote', exact: true})).toHaveCount(0);
  expect(votes).toBe(1);
});
