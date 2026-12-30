import {expect} from '@playwright/test';

import {test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

test('a guest signs in with Keycloak and returns to their private email page', async ({page, request}) => {
  test.setTimeout(60000);
  await signIn(page, request, '/account/email');
  await expect(page.getByRole('heading', {name: 'My e-mail'})).toBeVisible();
  await expect(page.getByRole('link', {name: 'ui-reader@example.test'})).toHaveAttribute(
    'href',
    'mailto:ui-reader@example.test',
  );
});
