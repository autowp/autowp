import {expect} from '@playwright/test';

import {openPage, test} from './browser.mjs';
import {signIn} from './sign-in.mjs';

const location = {latitude: 50, longitude: 20};
const thumb = {src: '/favicons/favicon-32x32.png', width: 32, height: 32};

test('switching map modes clears old markers and a failed photo search can be retried', async ({page}) => {
  let failed = false;
  await page.route('**/api/v3/map/objects?**', (route) => {
    expect(new URL(route.request().url()).searchParams.get('language')).toBe('en');
    return route.fulfill({json: {points: [{name: 'Transport museum', url: '/museum', location}]}});
  });
  await page.route('**/api/v3/map/pictures?**', (route) => {
    if (!failed) {
      failed = true;
      return route.fulfill({status: 503, json: {message: 'Map temporarily unavailable'}});
    }
    return route.fulfill({json: {points: [{picture: {identity: 'museum-exterior', location, thumb}}]}});
  });
  await openPage(page, '/map');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('.leaflet-marker-icon').click();
  await expect(page.getByRole('heading', {name: 'Transport museum'})).toBeVisible();
  await page.getByRole('link', {name: 'Pictures', exact: true}).and(page.locator('.btn')).click();
  await expect(page.locator('.leaflet-marker-icon')).toHaveCount(0);
  await page.getByRole('button', {name: 'Refresh', exact: true}).click();
  await expect(page.locator('.map-picture-marker')).toHaveAttribute('href', '/picture/museum-exterior');
});

test('a photo cluster at maximum zoom opens individual accessible photo links', async ({page}) => {
  let attempts = 0;
  await page.route('**/api/v3/map/pictures?**', (route) => {
    const individual = new URL(route.request().url()).searchParams.get('individual');
    if (individual === 'true' && ++attempts === 1) return route.fulfill({status: 503, json: {}});
    const points =
      individual === 'true'
        ? ['exterior', 'interior'].map((identity) => ({picture: {identity, location, thumb}}))
        : [{cluster: {count: 2, location}}];
    return route.fulfill({json: {points}});
  });
  await openPage(page, '/map?mode=pictures&zoom=18&lat=50&lng=20');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const cluster = page.locator('.map-cluster').getByText('2');
  await cluster.click();
  await expect(page.getByRole('alert').filter({hasText: '503'})).toBeVisible();
  await expect(page.locator('.leaflet-popup')).toHaveCount(0);
  await cluster.click();
  const popup = page.locator('.leaflet-popup');
  await expect(popup.getByRole('link', {name: /exterior/})).toHaveAttribute('href', '/picture/exterior');
  await expect(popup.getByRole('link', {name: /interior/})).toHaveAttribute('href', '/picture/interior');
});

test('zooming into a cluster updates the shareable map position and exposes the underlying photograph', async ({
  page,
}) => {
  await page.route('**/api/v3/map/pictures?**', (route) => {
    const [west, , east] = new URL(route.request().url()).searchParams.get('bounds').split(',').map(Number);
    return route.fulfill({
      json: {
        points: east - west < 0.05 ? [{picture: {location, identity: 'tx7abc'}}] : [{cluster: {location, count: 17}}],
      },
    });
  });
  await openPage(page, '/map?mode=pictures&zoom=14&lat=50&lng=20');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await page.locator('.map-cluster').click();
  await expect.poll(() => new URL(page.url()).searchParams.get('zoom')).toBe('16');
  const link = page.getByRole('link', {name: /tx7abc/});
  await expect(link.locator('img')).toHaveAttribute('src', 'assets/marker-icon.png');
  await link.click();
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
});

test('the fullscreen control reflects entry and exit without changing map mode', async ({page}) => {
  await openPage(page, '/map?mode=pictures');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  const control = page.getByRole('button', {name: 'Fullscreen map'});
  await control.click();
  await expect(control).toHaveAttribute('aria-pressed', 'true');
  await control.click();
  await expect(control).toHaveAttribute('aria-pressed', 'false');
  await expect(page).toHaveURL(/mode=pictures/);
});

test('a contributor finds a photograph without a thumbnail at a busy map location', async ({page, request}) => {
  await page.route('**/api/v3/map/pictures?**', (route) => {
    const resolve = new URL(route.request().url()).searchParams.get('individual') === 'true';
    return route.fulfill({
      json: {
        points: resolve
          ? [{picture: {location, identity: 'tx7abc'}}, {picture: {location, identity: 'tx7abd', thumb}}]
          : [{cluster: {location, count: 105}}],
      },
    });
  });
  await signIn(page, request, '/account/email');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/map?mode=pictures&zoom=18&lat=50&lng=20');
  await page.locator('.map-cluster').getByText('105').click();
  const link = page.getByRole('link', {name: /tx7abc/});
  await expect(link).toHaveAttribute('href', '/picture/tx7abc');
  await expect(link.locator('img')).toHaveCount(0);
  await expect(page.getByRole('link', {name: /tx7abd/}).locator('img')).toHaveAttribute('src', thumb.src);
  await link.click();
  await expect(page.getByRole('heading', {name: 'Lancia Delta at Turin'})).toBeVisible();
});

test('a curator compares two nearby catalogue sites on the map and opens the selected museum', async ({
  page,
  request,
}) => {
  await page.route('**/api/v3/map/objects?**', (r) =>
    r.fulfill({
      json: {
        points: [
          {name: 'Assembly works', url: '/factories/61', location: {latitude: 50, longitude: 19.97}},
          {name: 'Transport museum', url: '/museums/62', location: {latitude: 50, longitude: 20.03}, image: thumb},
        ],
      },
    }),
  );
  await signIn(page, request, '/account/email', 'ui-curator');
  await page.getByRole('button', {name: 'Reject non-essential'}).click();
  await openPage(page, '/map?zoom=13&lat=50&lng=20');
  const markers = page.locator('.leaflet-marker-icon');
  await expect(markers).toHaveCount(2);
  await markers.first().click();
  const popup = page.locator('.leaflet-popup');
  await expect(popup.getByRole('heading', {name: 'Assembly works'})).toBeVisible();
  await markers.last().click();
  await expect(popup.getByRole('heading', {name: 'Transport museum'})).toBeVisible();
  await expect(popup.locator('img')).toHaveAttribute('src', thumb.src);
  await popup.getByRole('link', {name: 'more…'}).click();
  await expect(page).toHaveURL(new URL('/museums/62', page.url()).href);
  await expect(page.getByText('Historic prototypes on display', {exact: true})).toBeVisible();
});
