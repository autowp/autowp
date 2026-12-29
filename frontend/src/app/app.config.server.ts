import type {ApplicationConfig} from '@angular/core';

import {HTTP_TRANSFER_CACHE_ORIGIN_MAP, provideHttpClient, withInterceptors} from '@angular/common/http';
import {inject, mergeApplicationConfig, REQUEST} from '@angular/core';
import {provideServerRendering, withRoutes} from '@angular/ssr';
import {environment} from '@environment/environment';
import {API_ORIGIN} from '@services/api-origin';
import {ssrForwardedForInterceptor} from '@utils/ssr-forwarded-for.interceptor';

import {appConfig} from './app.config';
import {serverRoutes} from './app.routes.server';

const serverConfig: ApplicationConfig = {
  providers: [
    {provide: API_ORIGIN, useValue: environment.ssrApiOrigin},
    provideServerRendering(withRoutes(serverRoutes)),
    provideHttpClient(withInterceptors([ssrForwardedForInterceptor(environment.ssrApiOrigin)])),
    {
      // Lets the HttpTransferCache recognize SSR requests to environment.ssrApiOrigin (an
      // intra-pod address) and browser requests to the public site origin as the same request,
      // so hydration reuses the SSR-fetched JSON responses instead of re-fetching them.
      provide: HTTP_TRANSFER_CACHE_ORIGIN_MAP,
      useFactory: () => {
        const request = inject(REQUEST);
        if (!request) return {};
        const url = new URL(request.url);
        // Production terminates TLS before SSR. Local browser requests use the development origin.
        const origin = environment.production ? `https://${url.host}` : url.origin;
        return {[environment.ssrApiOrigin]: origin};
      },
    },
  ],
};

export const config = mergeApplicationConfig(appConfig, serverConfig);
