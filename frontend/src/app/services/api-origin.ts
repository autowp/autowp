import {DOCUMENT, inject, InjectionToken} from '@angular/core';

export const API_ORIGIN = new InjectionToken<string>('API origin', {
  providedIn: 'root',
  factory: () => inject(DOCUMENT).location.origin,
});
