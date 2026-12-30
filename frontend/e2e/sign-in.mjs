import {expect} from '@playwright/test';

const keycloak = process.env.UI_KEYCLOAK_ORIGIN ?? 'http://127.0.0.1:8180';
const realmPath = '/auth/realms/autowp';
const realmUrl = 'https://auth.wheelsage.org' + realmPath;
const authorizationUrl = realmUrl + '/protocol/openid-connect/auth';

// Playwright workers are separate processes. Keep only the realm cookies in worker memory.
const sessionCookies = new Map();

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

async function routeAccount(page, request) {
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
}

function isCodeExchange(response) {
  return (
    response.url() === realmUrl + '/protocol/openid-connect/token' &&
    response.request().method() === 'POST' &&
    new URLSearchParams(response.request().postData()).get('grant_type') === 'authorization_code'
  );
}

async function submitLoginForm(page, username) {
  await expect(page).toHaveURL((url) => url.origin + url.pathname === authorizationUrl, {timeout: 30000});
  await page.locator('#username').fill(username);
  await page.locator('#password').fill('ui-test-only');
  const [exchange] = await Promise.all([
    page.waitForResponse(isCodeExchange),
    page.getByRole('button', {name: 'Sign In', exact: true}).click(),
  ]);
  return exchange;
}

async function verifyLogin(page, exchange, username, path) {
  expect(exchange.status()).toBe(200);
  const {access_token: token} = await exchange.json();
  const claims = JSON.parse(Buffer.from(token.split('.')[1], 'base64url').toString('utf8'));
  expect(typeof claims.sub === 'string' && claims.sub.length > 0).toBe(true);
  expect(claims.preferred_username).toBe(username);
  await expect(page).toHaveURL(new URL(path, 'https://en.wheelsage.org').href, {timeout: 30000});
  // With silent SSO the URL already matches while Angular is still accepting the token.
  await expect(page.locator('#main-nav a[href="/account/messages"]')).toBeAttached();
}

// Login, logout and reauthentication scenarios need their own server-side session.
export async function signInWithForm(page, request, path, username = 'ui-reader', openLogin) {
  await routeAccount(page, request);
  if (openLogin) await openLogin();
  else await page.goto(path, {waitUntil: 'domcontentloaded'});
  await verifyLogin(page, await submitLoginForm(page, username), username, path);
}

export async function signIn(page, request, path, username = 'ui-reader') {
  const cookies = sessionCookies.get(username);
  if (cookies) {
    await routeAccount(page, request);
    await page.context().addCookies(cookies);
    // Silent SSO issues a fresh token. An expired session returns the interactive login document.
    const [response] = await Promise.all([
      page.waitForResponse((response) => {
        if (isCodeExchange(response)) return true;
        const req = response.request();
        return (
          req.isNavigationRequest() &&
          req.frame() === page.mainFrame() &&
          response.url().startsWith(authorizationUrl + '?') &&
          response.status() === 200 &&
          !response.headers().refresh
        );
      }),
      page.goto(path, {waitUntil: 'domcontentloaded'}),
    ]);
    const exchange = isCodeExchange(response) ? response : await submitLoginForm(page, username);
    await verifyLogin(page, exchange, username, path);
  } else {
    await signInWithForm(page, request, path, username);
  }
  const realmCookies = await page.context().cookies(authorizationUrl);
  sessionCookies.set(
    username,
    realmCookies.filter((cookie) => cookie.domain === 'auth.wheelsage.org'),
  );
}
