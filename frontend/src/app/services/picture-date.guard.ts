import type {CanActivateFn} from '@angular/router';

import {inject} from '@angular/core';
import {Router} from '@angular/router';

export function isPictureDate(value: string): boolean {
  const day = new Date(value);
  return (
    /^\d{4}-\d{2}-\d{2}$/u.test(value) &&
    !value.startsWith('0000') &&
    Number.isFinite(day.getTime()) &&
    day.toISOString().slice(0, 10) === value
  );
}

export const pictureDateGuard: CanActivateFn = (route) => {
  return isPictureDate(route.paramMap.get('date') ?? '') || inject(Router).parseUrl('/error-404');
};
