import {httpResource} from '@angular/common/http';
import {inject} from '@angular/core';

import type {JsonQuery} from './json-query';

import {API_ORIGIN} from './api-origin';
import {SKIP_AUTH_HEADER} from './api.service';
import {jsonQueryParams} from './json-query';

// Public JSON reads share the same response across accounts and can use the SSR HTTP transfer cache.
export function publicApiResource<T>(request: () => undefined | {params?: JsonQuery; url: string}) {
  const origin = inject(API_ORIGIN);
  return httpResource<T>(() => {
    const value = request();
    return (
      value && {
        params: jsonQueryParams(value.params ?? {}),
        url: origin + '/api/v3/' + value.url,
        headers: {[SKIP_AUTH_HEADER]: '1'},
      }
    );
  });
}
