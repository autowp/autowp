import type {HttpResourceRequest} from '@angular/common/http';

import {httpResource} from '@angular/common/http';
import {inject} from '@angular/core';

import {API_ORIGIN} from './api-origin';
import {SKIP_AUTH_HEADER} from './api.service';

// Public JSON reads share the same response across accounts and can use the SSR HTTP transfer cache.
export function publicApiResource<T>(request: () => Pick<HttpResourceRequest, 'params' | 'url'> | undefined) {
  const origin = inject(API_ORIGIN);
  return httpResource<T>(() => {
    const value = request();
    return value && {...value, url: origin + '/api/v3/' + value.url, headers: {[SKIP_AUTH_HEADER]: '1'}};
  });
}
