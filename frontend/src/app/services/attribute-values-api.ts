import type {
  AttrConflictsRequest,
  AttrConflictsResponse,
  AttrUserValue,
  AttrUserValuesResponse,
  DeleteAttrUserValuesRequest,
  MoveAttrUserValuesRequest,
} from '@grpc/models';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {validID} from '@utils/route-param';
import {notFoundError} from 'app/api-error';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';

@Service()
export class AttributeValuesApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3/attrs';
  userValues(params: {
    excludeUserId?: string | undefined;
    fields?: {valueText: boolean};
    itemId: string;
    language: string;
    userId?: string | undefined;
    zoneId?: string | undefined;
  }) {
    if (!validID(params.itemId)) return notFoundError();
    return this.#api.get<AttrUserValuesResponse>('attrs/user-values', {...params});
  }
  save(items: AttrUserValue[]) {
    return this.#http.put(this.#base + '/user-values', {items});
  }
  remove(params: DeleteAttrUserValuesRequest) {
    return this.#http.delete(this.#base + '/user-values', {params: {...params}});
  }
  move(body: MoveAttrUserValuesRequest) {
    return this.#http.post(this.#base + '/user-value-transfers', body);
  }
  conflicts(filter: AttrConflictsRequest.Filter, language: string, page: number) {
    return this.#api.get<AttrConflictsResponse>('attrs/conflicts', {
      filter,
      language,
      page,
    });
  }
}
