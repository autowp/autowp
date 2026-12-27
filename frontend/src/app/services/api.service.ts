import type {HttpEvent, HttpHandlerFn, HttpRequest} from '@angular/common/http';
import type {GrpcEvent, GrpcMessage, GrpcRequest} from '@ngx-grpc/common';
import type {GrpcHandler, GrpcInterceptor} from '@ngx-grpc/core';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {environment} from '@environment/environment';
import {GrpcDataEvent, GrpcMetadata} from '@ngx-grpc/common';
import {ssrRequestLabel} from '@utils/ssr-request';
import {StatusCode} from 'grpc-web-client/statuscode';
import Keycloak from 'keycloak-js';
import {catchError, from, switchMap, tap} from 'rxjs';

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

export function skipAuthMetadata(): GrpcMetadata {
  return new GrpcMetadata({[SKIP_AUTH_HEADER]: '1'});
}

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

@Service()
export class GrpcLogInterceptor implements GrpcInterceptor {
  readonly #dataStyle = 'color: #5c7ced;';
  readonly #errorStyle = 'color: red;';
  readonly #statusOkStyle = 'color: #0ffcf5;';

  // Captured here because reading REQUEST needs an injection context, and intercept() runs outside
  // one. Null in the browser, which is also what decides whether the production branch below logs.
  readonly #ssrLabel = ssrRequestLabel();

  intercept<Q extends GrpcMessage, S extends GrpcMessage>(
    request: GrpcRequest<Q, S>,
    next: GrpcHandler,
  ): Observable<GrpcEvent<S>> {
    const start = Date.now();

    if (environment.production) {
      // Into a local so it stays narrowed to a string inside the callbacks below.
      const ssrLabel = this.#ssrLabel;

      // Silent in the browser: the network panel says all of this and more, to someone who is
      // there to look at it.
      if (ssrLabel === null) {
        return next.handle(request);
      }

      // During a server-side render nobody is watching and there is no network panel, so a failed
      // call has to say so in the pod log or it is invisible - as it was until now. Failures only,
      // one line each: request and response payloads are large and can carry personal data.
      return next.handle(request).pipe(
        tap({
          error: (error: unknown) => {
            console.error(`[ssr] ${ssrLabel} grpc ${request.path} threw after ${Date.now() - start}ms`, error);
          },
          next: (event) => {
            if (event instanceof GrpcDataEvent || Object.is(event.statusCode, StatusCode.OK)) {
              return;
            }

            console.error(
              `[ssr] ${ssrLabel} grpc ${request.path} failed status=${event.statusCode} message=${JSON.stringify(event.statusMessage)} ${Date.now() - start}ms`,
            );
          },
        }),
      );
    }

    return next.handle(request).pipe(
      tap((event) => {
        let style = this.#dataStyle;
        if (!(event instanceof GrpcDataEvent)) {
          style = Object.is(event.statusCode, StatusCode.OK) ? this.#statusOkStyle : this.#errorStyle;
        }

        console.groupCollapsed(`%c${Date.now() - start}ms -> ${request.path}`, style);
        console.log('%csc', style, request.client.getSettings());
        console.log('%c>>', style, request.requestData);
        console.log('%c**', style, request.requestMetadata.toObject());
        console.log('%c<<', style, event instanceof GrpcDataEvent ? event.data.toObject() : event);
        console.groupEnd();
      }),
    );
  }
}
