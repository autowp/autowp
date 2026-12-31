import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';

for (const [path, heading, link, href] of [
  ['/legal-notice', 'Legal Notice', 'Copyright and content complaints', '/copyright'],
  ['/tos', 'Terms of Service', 'feedback form', '/feedback'],
  ['/policy', 'Privacy Policy', 'account deletion page', '/account/delete'],
  ['/licenses', 'Licenses', 'GitHub', 'https://github.com/autowp/autowp'],
  ['/telegram', 'Telegram', '@autowp_bot', 'https://t.me/autowp_bot'],
]) {
  test(heading + ' gives readers a working destination for ' + link, async ({page}) => {
    const response = await openPage(page, path);
    expect(response.status()).toBe(200);
    await expect(page.getByRole('heading', {name: heading, exact: true})).toBeVisible();
    await expect(page.locator('remark').getByRole('link', {name: link, exact: true}).first()).toHaveAttribute(
      'href',
      href,
    );
  });
}

test('a visitor submits a site search scoped to the current language domain', async ({page}) => {
  await page.route('https://www.google.com/search?**', (route) =>
    route.fulfill({contentType: 'text/html', body: '<title>Google Search</title>'}),
  );
  await openPage(page, '/brands');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const search = page.getByRole('textbox', {name: 'Search', exact: true});
  const query = 'Lancia Delta & HF';
  await search.fill(query);
  await search.press('Enter');
  await expect(page).toHaveURL(
    (url) =>
      url.origin === 'https://www.google.com' &&
      url.pathname === '/search' &&
      url.searchParams.get('q') === query &&
      url.searchParams.get('sitesearch') === 'en.wheelsage.org',
  );
});

test('a donor can open the project on Boosty and submit the PayPal donation form', async ({page}) => {
  const boosty = 'https://boosty.to/autowp/donate';
  const paypal = 'https://www.paypal.com/cgi-bin/webscr';
  for (const destination of [boosty, paypal]) {
    await page.route(destination, (route) =>
      route.fulfill({contentType: 'text/html', body: '<title>Donation</title>'}),
    );
  }
  await openPage(page, '/donate');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.getByRole('link', {name: 'Boosty'}).click();
  await expect(page).toHaveURL(boosty);
  await page.goBack();
  const submitted = page.waitForRequest(paypal);
  await page.getByRole('button', {name: 'PayPal'}).click();
  await expect(page).toHaveURL(paypal);
  const request = await submitted;
  expect(request.method()).toBe('POST');
  expect(request.postDataJSON()).toMatchObject({cmd: '_s-xclick', hosted_button_id: 'JND8ZMAHY63VQ'});
});

test('the donation widget returns to the public site after payment', async ({page}) => {
  const response = await openPage(page, '/donate');
  expect(await response.text()).toContain(encodeURIComponent('https://en.wheelsage.org/donate/success'));
  const widget = page.locator('iframe[title="YooMoney"]');
  const url = new URL(await widget.getAttribute('src'));
  expect(url.hostname).toBe('yoomoney.ru');
  expect(url.searchParams.get('successURL')).toBe('https://en.wheelsage.org/donate/success');
  await openPage(page, new URL(url.searchParams.get('successURL')).pathname);
  await expect(page.getByText('Thank you for your support.')).toBeVisible();
});

test('analytics strips query parameters and forgets the referrer when consent is withdrawn', async ({page}) => {
  await page.route('https://www.googletagmanager.com/gtag/js?**', (route) =>
    route.fulfill({contentType: 'text/javascript', body: ''}),
  );
  const views = () =>
    page.evaluate(() =>
      Array.from(globalThis.dataLayer ?? [], (entry) => Array.from(entry))
        .filter(([command, event]) => command === 'event' && event === 'page_view')
        .map(([, , page]) => [page.page_location, page.page_referrer]),
    );
  await openPage(page, '/rules?private=123');
  expect(await views()).toEqual([]);
  await page.getByRole('button', {name: 'Accept all'}).click();
  const origin = 'https://en.wheelsage.org';
  await expect.poll(views).toEqual([[origin + '/rules', '']]);
  const footer = page.locator('footer');
  await footer.locator('[href="/policy"]').click();
  await expect.poll(views).toEqual([
    [origin + '/rules', ''],
    [origin + '/policy', origin + '/rules'],
  ]);
  await footer.getByRole('button', {name: 'Cookie settings'}).click();
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await footer.locator('[href="/licenses"]').click();
  await expect(page.getByRole('heading', {name: 'Licenses', exact: true})).toBeVisible();
  expect(await views()).toHaveLength(2);
  await footer.getByRole('button', {name: 'Cookie settings'}).click();
  await page.getByRole('button', {name: 'Accept all'}).click();
  await expect.poll(views).toEqual([
    [origin + '/rules', ''],
    [origin + '/policy', origin + '/rules'],
    [origin + '/licenses', ''],
  ]);
});

test('the specification directory shows the hierarchy and descriptions for its nested entries', async ({page}) => {
  await openPage(page, '/info/spec');
  await expect(page.getByRole('heading', {name: 'Specs', exact: true})).toBeVisible();
  const tree = page.locator('app-info-spec-row').first();
  await expect(tree).toContainText('European specification');
  await expect(tree.locator('app-info-spec-row')).toContainText('Italian specification');
});

test('withdrawing analytics consent in another tab stops tracking in the already-open tab', async ({page, context}) => {
  await context.route('https://www.googletagmanager.com/gtag/js?**', (route) =>
    route.fulfill({contentType: 'text/javascript', body: ''}),
  );
  await openPage(page, '/rules');
  const accept = page.getByRole('button', {name: 'Accept all'});
  await accept.click();
  const views = () =>
    page.evaluate(() => Array.from(globalThis.dataLayer ?? []).filter((entry) => entry[1] === 'page_view').length);
  await expect.poll(views).toBe(1);
  const settings = await context.newPage();
  try {
    await settings.goto('/policy');
    await settings.locator('footer').getByRole('button', {name: 'Cookie settings'}).click();
    await expect(accept).toBeVisible();
    await settings.getByRole('button', {name: 'Reject non-essential'}).click();
    await expect(accept).toHaveCount(0);
    await page.locator('footer a[href="/licenses"]').click();
    await expect(page.getByRole('heading', {name: 'Licenses'})).toBeVisible();
    expect(await views()).toBe(1);
  } finally {
    await settings.close();
  }
});
