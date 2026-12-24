import assert from 'node:assert/strict';
import test from 'node:test';

import {createPageTracker} from '../src/app/services/google-analytics.ts';

function fixture() {
  const win = {location: {origin: 'https://example.org'}};
  const scripts = [];
  const track = createPageTracker('G-TEST', win, {
    createElement: () => new EventTarget(),
    head: {append: (script) => scripts.push(script)},
  });
  const views = () =>
    Array.from(win.dataLayer ?? [])
      .filter((command) => command[0] === 'event')
      .map((command) => command[2]);
  return {track, win, scripts, views};
}

test('consent gates page views, strips private URL components and resets the referrer', () => {
  const {track, win, scripts, views} = fixture();
  track(null);
  assert.equal(scripts.length, 0);
  track('/cars?search=private#top');
  scripts[0].dispatchEvent(new Event('load'));
  track('/cars?search=other');
  track('/brands#fragment');
  assert.deepEqual(
    views().map((page) => [page.page_location, page.page_referrer]),
    [
      ['https://example.org/cars', ''],
      ['https://example.org/brands', 'https://example.org/cars'],
    ],
  );
  assert.doesNotMatch(JSON.stringify(win.dataLayer), /search|fragment|private/u);
  track(null);
  assert.equal(win['ga-disable-G-TEST'], true);
  track('/next');
  assert.equal(win['ga-disable-G-TEST'], false);
  assert.equal(views().length, 3);
  assert.equal(views().at(-1).page_referrer, '');
  assert.equal(scripts.length, 1);
});

test('revoking consent while loading discards pending navigation', () => {
  const {track, win, scripts, views} = fixture();
  track('/one');
  track('/two');
  track(null);
  scripts[0].dispatchEvent(new Event('load'));
  assert.deepEqual(win.dataLayer, []);
  track('/three');
  assert.deepEqual(
    views().map((page) => page.page_location),
    ['https://example.org/three'],
  );
});
