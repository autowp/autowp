import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';

import type {JsonQuery} from './json-query';

import {API_ORIGIN} from './api-origin';
import {SKIP_AUTH_HEADER} from './api.service';
import {jsonQueryParams} from './json-query';

@Service()
export class JsonApi {
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3/';

  public patch<T>(path: string, body: object, query: JsonQuery = {}) {
    return this.#http.patch<T>(this.#base + path, body, {params: jsonQueryParams(query)});
  }

  public getPublic<T>(path: string, query: JsonQuery = {}) {
    return this.#http.get<T>(this.#base + path, {params: jsonQueryParams(query), headers: {[SKIP_AUTH_HEADER]: '1'}});
  }

  public get<T>(path: string, query: JsonQuery = {}) {
    return this.#http.get<T>(this.#base + path, {params: jsonQueryParams(query), transferCache: false});
  }
}
