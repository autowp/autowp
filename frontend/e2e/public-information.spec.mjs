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
