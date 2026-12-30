import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';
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
  await page.goto('/voting/37');
  const vote = page.getByRole('button', {name: 'Vote', exact: true});
  await expect(vote).toBeDisabled();
  await page.getByRole('checkbox', {name: 'Coupe'}).check();
  await page.getByRole('checkbox', {name: 'Roadster'}).check();
  await vote.click();
  await expect(page.getByText(/Your vote was recorded/)).toBeVisible();
  await expect(vote).toHaveCount(0);
  expect(ballots).toEqual([{votingVariantVoteIds: [81, 82]}, {votingVariantVoteIds: [81, 82]}]);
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
  await page.goto('/voting/37');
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
