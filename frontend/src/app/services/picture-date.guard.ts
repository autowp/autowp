import type {CanActivateFn} from '@angular/router';

import {inject} from '@angular/core';
import {Router} from '@angular/router';

export const pictureDateGuard: CanActivateFn = (route) => {
  const value = route.paramMap.get('date') ?? '';
  const day = new Date(value);
  const valid =
    /^\d{4}-\d{2}-\d{2}$/u.test(value) &&
    !value.startsWith('0000') &&
    Number.isFinite(day.getTime()) &&
    day.toISOString().slice(0, 10) === value;
  return valid || inject(Router).parseUrl('/error-404');
};
