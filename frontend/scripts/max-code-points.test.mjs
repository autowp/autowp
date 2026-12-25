import '@angular/compiler';
import {enableProdMode, signal} from '@angular/core';
import {form, MAX_LENGTH} from '@angular/forms/signals';
import {createApplication} from '@angular/platform-browser';
import assert from 'node:assert/strict';
import test from 'node:test';

import {maxCodePoints} from '../src/app/utils/max-code-points.ts';

test('text fields use the same Unicode limit as Go without setting a native UTF-16 limit', async (t) => {
  enableProdMode();
  const app = await createApplication();
  t.after(() => app.destroy());
  const text = signal('a'.repeat(1999) + '🚗');
  const field = form(text, (path) => maxCodePoints(path, 2000), {injector: app.injector});

  assert.equal(field().valid(), true);
  assert.equal(field().metadata(MAX_LENGTH)?.(), undefined);
  text.update((value) => value + '!');
  assert.equal(field().errors()[0]?.kind, 'maxLength');
  text.set('🚗'.repeat(2000));
  assert.equal(field().valid(), true);
});
