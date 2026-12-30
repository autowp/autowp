import {expect} from '@playwright/test';

const keycloak = process.env.UI_KEYCLOAK_ORIGIN ?? 'http://127.0.0.1:8180';
const realmPath = '/auth/realms/autowp';

export async function routeTestRealm(context) {
  // Keep the browser's real cookie, CORS and redirect origins while serving a disposable realm.
  await context.route('https://auth.wheelsage.org/**', async (route) => {
    const url = new URL(route.request().url());
    const response = await route.fetch({
      url: keycloak + url.pathname + url.search,
      headers: {
        ...(await route.request().allHeaders()),
        'x-forwarded-proto': 'https',
        'x-forwarded-host': url.host,
        'x-forwarded-port': '443',
      },
      maxRedirects: 0,
    });
    try {
      const {location, 'set-cookie': cookies} = response.headers();
      if (route.request().isNavigationRequest() && location && [302, 303].includes(response.status())) {
        // Chromium follows HTTP redirects outside Playwright's route handlers. Start a fresh
        // navigation so both the silent SSO iframe and the main callback reach the local stand.
        const target = new URL(location, url);
        expect([url.origin, 'https://en.wheelsage.org']).toContain(target.origin);
        await route.fulfill({
          contentType: 'text/html',
          headers: {refresh: '0; url=' + target.href, ...(cookies && {'set-cookie': cookies})},
          body: '<!doctype html><title>Redirecting</title>',
        });
      } else {
        await route.fulfill({response});
      }
    } finally {
      await response.dispose();
    }
  });
}

export async function signIn(page, request, path, username = 'ui-reader', openLogin) {
  // Supply the Go profile shape only for a token accepted by this realm.
  await page.route('**/api/v3/users/me*', async (route) => {
    const authorization = await route.request().headerValue('authorization');
    if (!authorization) return route.fulfill({status: 401});
    const response = await request.get(keycloak + realmPath + '/protocol/openid-connect/userinfo', {
      headers: {authorization, 'x-forwarded-proto': 'https'},
      maxRedirects: 0,
    });
    try {
      if (!response.ok()) return route.fulfill({status: response.status()});
      const {email, preferred_username: identity} = await response.json();
      const withEmail = new URL(route.request().url()).searchParams.get('fields.email') === 'true';
      return route.fulfill({
        json: {
          id: '41',
          identity,
          name: identity,
          route: ['/users', identity],
          contacts: [],
          contactsRevision: '1',
          contactsPublic: false,
          specsWeight: 1,
          language: 'en',
          timezone: 'UTC',
          termsAcceptanceRequired: false,
          email: withEmail ? email : '',
        },
      });
    } finally {
      await response.dispose();
    }
  });
  await page.route('**/api/v3/forums/me/summary', (route) => route.fulfill({json: {subscriptionsCount: 0}}));
  await page.route('**/api/v3/account/picture-summary', (route) =>
    route.fulfill({json: {acceptedCount: 0, inboxCount: 0}}),
  );
  await page.route('**/api/v3/messaging/messages-summary', (route) =>
    route.fulfill({json: {inboxCount: 0, inboxNewCount: 0, sentCount: 0, systemCount: 0, systemNewCount: 0}}),
  );
  if (openLogin) await openLogin();
  else await page.goto(path, {waitUntil: 'domcontentloaded'});
  await expect(page).toHaveURL(
    /^https:\/\/auth\.wheelsage\.org\/auth\/realms\/autowp\/protocol\/openid-connect\/auth\?/,
    {timeout: 30000},
  );
  await page.locator('#username').fill(username);
  await page.locator('#password').fill('ui-test-only');
  // The redirect carries the code in its fragment until the new Angular app initializes Keycloak.
  const [exchange] = await Promise.all([
    page.waitForResponse(
      (response) =>
        response.url() === 'https://auth.wheelsage.org' + realmPath + '/protocol/openid-connect/token' &&
        response.request().method() === 'POST' &&
        new URLSearchParams(response.request().postData()).get('grant_type') === 'authorization_code',
      {timeout: 30000},
    ),
    page.getByRole('button', {name: 'Sign In', exact: true}).click(),
  ]);
  expect(exchange.status()).toBe(200);
  const {access_token: token} = await exchange.json();
  // AuthService keys private resources and moderator routes by the access token subject.
  const claims = JSON.parse(Buffer.from(token.split('.')[1], 'base64url').toString('utf8'));
  expect(typeof claims.sub === 'string' && claims.sub.length > 0).toBe(true);
  await expect(page).toHaveURL(new URL(path, 'https://en.wheelsage.org').href, {timeout: 30000});
}
