import type {HttpInterceptorFn} from '@angular/common/http';

import {isPlatformBrowser} from '@angular/common';
import {HttpErrorResponse} from '@angular/common/http';
import {inject, PLATFORM_ID, RESPONSE_INIT, Service} from '@angular/core';
import {Router} from '@angular/router';
import {tap} from 'rxjs';

import {API_ORIGIN} from './api-origin';

export const jsonBannedInterceptor: HttpInterceptorFn = (req, next) => {
  const origin = inject(API_ORIGIN);
  if (!req.url.startsWith(origin + '/api/v3/')) return next(req);
  const handler = inject(BanHandler);
  return next(req).pipe(
    tap({
      error: (error: unknown) => {
        if (!(error instanceof HttpErrorResponse) || error.status !== 403) return;
        const body: unknown = error.error;
        if (body && typeof body === 'object' && 'message' in body && body.message === 'banned') handler.denied();
      },
    }),
  );
};

// Browser calls navigate to the explanation page. SSR also receives bans for the forwarded
// visitor address, so its response must stay out of every shared HTML cache.
@Service()
class BanHandler {
  readonly #router = inject(Router);
  readonly #isBrowser = isPlatformBrowser(inject(PLATFORM_ID));
  readonly #response = inject(RESPONSE_INIT);

  denied(): void {
    if (this.#response) {
      this.#response.status = 403;
      this.#response.statusText = 'Forbidden';
      const headers = new Headers(this.#response.headers);
      headers.set('Cache-Control', 'private, no-store');
      this.#response.headers = headers;
    }

    if (this.#isBrowser) {
      void this.#router.navigate(['/error-403']);
    }
  }
}
