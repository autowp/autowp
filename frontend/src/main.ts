/// <reference types="@angular/localize" />

import type {HttpRequest} from '@angular/common/http';

import {FetchBackend, HttpBackend, HttpXhrBackend} from '@angular/common/http';
import {inject, provideZonelessChangeDetection} from '@angular/core';
import {bootstrapApplication} from '@angular/platform-browser';

import {App} from './app/app';
import {appConfig} from './app/app.config';

class PictureUploadBackend extends FetchBackend {
  readonly #xhr = inject(HttpXhrBackend);

  override handle(request: HttpRequest<unknown>) {
    if (request.method === 'POST' && request.url === '/api/picture' && request.reportUploadProgress) {
      return this.#xhr.handle(request);
    }
    return super.handle(request);
  }
}

bootstrapApplication(App, {
  ...appConfig,
  providers: [
    provideZonelessChangeDetection(),
    ...appConfig.providers,
    HttpXhrBackend,
    {provide: HttpBackend, useFactory: () => new PictureUploadBackend()},
  ],
}).catch((error: unknown) => {
  console.error(error);
});
