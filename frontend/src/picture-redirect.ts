import type {Request} from 'express';

import {DefaultUrlSerializer, PRIMARY_OUTLET, UrlSegment, UrlSegmentGroup, UrlTree} from '@angular/router';
import {SSR_REQUEST_ID_HEADER} from '@utils/ssr-request';

// Match the guard's createUrlTree(commands) without bootstrapping components.
// The first command can contain slashes (e.g. '/category'); later commands are single segments.
function canonicalUrl(commands: string[]): null | string {
  const [first, ...rest] = commands;
  if (!first) return null;
  const parts = [...first.split('/').filter(Boolean), ...rest];
  if (parts.some((part) => !part || part === '.' || part === '..')) {
    return null;
  }

  const segments = parts.map((part) => new UrlSegment(part, {}));
  const root = new UrlSegmentGroup([], {[PRIMARY_OUTLET]: new UrlSegmentGroup(segments, {})});

  return new DefaultUrlSerializer().serialize(new UrlTree(root));
}

/** HTTP-only shortcut. The Angular guard still handles navigation in an already loaded app. */
export function createPictureRedirect(apiOrigin: string): (request: Request) => Promise<null | Response> {
  return async (request) => {
    if (request.method !== 'GET' && request.method !== 'HEAD') {
      return null;
    }
    const match = /^\/picture\/([^/;]+)\/?$/.exec(request.path);
    if (!match?.[1]) {
      return null;
    }

    try {
      const identity = decodeURIComponent(match[1]);
      const response = await fetch(
        apiOrigin + '/api/v3/pictures/' + encodeURIComponent(identity) + '/canonical-route',
        {
          headers: {
            [SSR_REQUEST_ID_HEADER]: request.get(SSR_REQUEST_ID_HEADER) ?? '',
            'x-forwarded-for': request.get('x-forwarded-for') ?? '',
          },
          redirect: 'error',
          signal: AbortSignal.timeout(2000),
        },
      );
      if (!response.ok) return null;
      const canonical: unknown = await response.json();
      if (
        !canonical ||
        typeof canonical !== 'object' ||
        !('route' in canonical) ||
        !Array.isArray(canonical.route) ||
        !canonical.route.every((part: unknown): part is string => typeof part === 'string')
      )
        return null;
      const location = canonicalUrl(canonical.route);
      if (!location || location === request.path) {
        return null;
      }

      // Like the guard, discard query parameters. A relative Location keeps the current locale host.
      return new Response(null, {status: 302, headers: {Location: location}});
    } catch {
      // Includes missing/hidden pictures, transport failures, timeouts and malformed identities.
      // Let the existing guard and picture component produce the normal SSR/404 response.
      return null;
    }
  };
}
