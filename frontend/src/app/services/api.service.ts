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

// gRPC method paths whose response never depends on the caller's identity (verified against the
// backend handler — none of them read auth/user context or gate on role). Sending an Authorization
// header on these defeats the SSR HttpTransferCache (Angular refuses to serve/populate the cache
// for requests carrying auth headers), forcing a duplicate fetch on hydration for every logged-in
// user even though the data is identical either way. Do not add a path here unless the backend
// handler is confirmed to never branch on caller identity — most services mix public and
// personalized/role-gated methods (e.g. items, pictures, comments, forums, users), so allowlist
// individual methods rather than a whole service prefix unless every method in it is public.
const PUBLIC_GRPC_PATH_PREFIXES = [
  '/goautowp.Articles/',
  '/goautowp.Statistics/GetAboutData',
  '/goautowp.Statistics/GetPulse',
  '/goautowp.Map/GetPoints',
  '/goautowp.Donations/GetVODData',
  '/goautowp.Donations/GetTransactions',
  '/goautowp.Attrs/GetSpecifications',
  '/goautowp.Attrs/GetChildSpecifications',
  '/goautowp.Attrs/GetChartParameters',
  '/goautowp.Attrs/GetChartData',
  '/goautowp.Attrs/GetAttributeTypes',
  '/goautowp.Attrs/GetUnits',
  '/goautowp.Attrs/GetZoneAttributes',
  '/goautowp.Attrs/GetZones',
  '/goautowp.Achievements/GetUserAchievements',
  '/goautowp.Achievements/GetAchievementStats',
  '/goautowp.Pictures/GetPerspectives',
  '/goautowp.Pictures/GetPerspectivePages',
  '/goautowp.Pictures/GetCanonicalRoute',
  '/goautowp.Map/GetPicturePoints',
  '/goautowp.Mosts/GetMenu',
  '/goautowp.Comments/GetMessagePage',
  '/goautowp.Votings/GetVotingVariantVotes',
  // The whole service, unlike the rule above: all eight Rating methods are ratings over public
  // data, and not one of them calls auth.ValidateGRPC.
  '/goautowp.Rating/',
  // Items mixes public and moderator-gated methods (Item, ArticleList, GetItemParents and friends all
  // branch on roles), so these are listed one by one - each of their handlers takes no user
  // context at all.
  '/goautowp.Items/GetItemOfDay',
  '/goautowp.Items/GetItemLinks',
  '/goautowp.Items/GetBrandIcons',
  '/goautowp.Items/GetBrandSections',
  '/goautowp.Items/GetBrandVehicleTypes',
  '/goautowp.Items/GetBrands',
  '/goautowp.Items/GetContentLanguages',
  '/goautowp.Items/GetSpecs',
  '/goautowp.Items/GetTopBrandsList',
  '/goautowp.Items/GetTopCategoriesList',
  '/goautowp.Items/GetTopFactoriesList',
  '/goautowp.Items/GetTopPersonsList',
  '/goautowp.Items/GetTopTwinsBrandsList',
  '/goautowp.Items/GetTwinsBrandsList',
];

function isPublicGrpcPath(path: string): boolean {
  return PUBLIC_GRPC_PATH_PREFIXES.some((prefix) => path.includes(prefix));
}

// Per-call opt-out for methods that CAN be personalized but where the caller wants the
// cache-eligible anonymous response anyway (e.g. rendering a public preview of an endpoint that
// would otherwise vary by caller identity). Pass to a generated gRPC client method's
// requestMetadata parameter, e.g. `picturesClient.getPicture(request, skipAuthMetadata())`.
// Unlike PUBLIC_GRPC_PATH_PREFIXES above (an always-safe default for methods that never vary by
// identity), this is opt-in per call site: the caller is asserting that, at this particular call
// site, an anonymous-equivalent response is acceptable even for a logged-in user.
export const SKIP_AUTH_HEADER = 'x-skip-auth';

export function skipAuthMetadata(): GrpcMetadata {
  return new GrpcMetadata({[SKIP_AUTH_HEADER]: '1'});
}

export function authInterceptor$(req: HttpRequest<unknown>, next: HttpHandlerFn): Observable<HttpEvent<unknown>> {
  const keycloak = inject(Keycloak);

  if (req.headers.has(SKIP_AUTH_HEADER)) {
    return next(req.clone({headers: req.headers.delete(SKIP_AUTH_HEADER)}));
  }

  if (!keycloak.token || isPublicGrpcPath(req.url)) {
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
