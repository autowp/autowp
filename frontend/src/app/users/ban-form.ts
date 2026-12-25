import {signal} from '@angular/core';
import {form, required} from '@angular/forms/signals';
import {maxCodePoints} from '@utils/max-code-points';

export const banPeriods = [
  {name: $localize`hour`, value: 1},
  {name: $localize`2 hours`, value: 2},
  {name: $localize`4 hours`, value: 4},
  {name: $localize`8 hours`, value: 8},
  {name: $localize`16 hours`, value: 16},
  {name: $localize`day`, value: 24},
  {name: $localize`2 days`, value: 48},
];

export function createBanForm() {
  return form(signal({period: '1', reason: ''}), (path) => {
    required(path.period);
    maxCodePoints(path.reason, 50);
  });
}
