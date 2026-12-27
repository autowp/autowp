import type {HttpEvent, HttpHandlerFn, HttpRequest} from '@angular/common/http';
import type {Observable} from 'rxjs';

import {inject} from '@angular/core';
import Keycloak from 'keycloak-js';
import {catchError, from, switchMap} from 'rxjs';

// Passed to Keycloak#updateToken() on every authenticated request, rather than trusting the
// cached token's freshness: keycloak-js's own background refresh is driven by a TokenExpired
// event scheduled via setTimeout against the token's expiry, which browsers throttle or pause
// entirely in inactive tabs. Without this, the first request after returning to a long-backgrounded
// tab races ahead of that catch-up refresh and goes out with an already-expired token, surfacing
// as a "token is expired" error from the backend. updateToken() is a no-op (no network call) when
// the cached token is already valid for longer than this, so this costs nothing on the common path.
const MIN_TOKEN_VALIDITY_SECONDS = 20;

// Mark requests that explicitly use the anonymous response, including during SSR hydration.
export const SKIP_AUTH_HEADER = 'x-skip-auth';

export function authInterceptor$(req: HttpRequest<unknown>, next: HttpHandlerFn): Observable<HttpEvent<unknown>> {
  const keycloak = inject(Keycloak);

  if (req.headers.has(SKIP_AUTH_HEADER)) {
    return next(req.clone({headers: req.headers.delete(SKIP_AUTH_HEADER)}));
  }

  if (!keycloak.token) {
    return next(req);
  }

  return from(keycloak.updateToken(MIN_TOKEN_VALIDITY_SECONDS)).pipe(
    // Refresh failure (e.g. the refresh token itself expired) isn't this interceptor's job to
    // resolve - fall through and send whatever token is still cached, same as before this fix,
    // and let the backend's response drive re-auth.
    catchError(() => [false]),
    switchMap(() =>
      next(
        req.clone({
          headers: req.headers.set('Authorization', 'Bearer ' + (keycloak.token ?? '')),
        }),
      ),
    ),
  );
}
