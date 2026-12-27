import {HttpClient, HttpParams} from '@angular/common/http';
import {inject, Service} from '@angular/core';

import {API_ORIGIN} from './api-origin';
import {SKIP_AUTH_HEADER} from './api.service';

type Param = boolean | number | string;
type Query = Record<string, Param | readonly Param[] | undefined>;

function queryParams(query: Query): HttpParams {
  let params = new HttpParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined) params = params.appendAll({[key]: value});
  }
  return params;
}

@Service()
export class JsonApi {
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3/';

  public getPublic<T>(path: string, query: Query = {}) {
    return this.#http.get<T>(this.#base + path, {params: queryParams(query), headers: {[SKIP_AUTH_HEADER]: '1'}});
  }

  public get<T>(path: string, query: Query = {}) {
    return this.#http.get<T>(this.#base + path, {params: queryParams(query), transferCache: false});
  }
}
