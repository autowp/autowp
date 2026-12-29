import type {Item, ItemFields, ItemList, ItemRequest, ItemsRequest} from '@grpc/models';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';

import {API_ORIGIN} from './api-origin';
import {SKIP_AUTH_HEADER} from './api.service';
import {JsonApi} from './json-api';

type ScalarItemFields = {
  [K in keyof ItemFields as ItemFields[K] extends boolean | number | string ? K : never]?: ItemFields[K];
};

@Service()
export class ItemsApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #search = inject(API_ORIGIN) + '/api/v3/items/search';

  item({id, language, fields}: Pick<ItemRequest, 'id' | 'language'> & {fields?: ScalarItemFields}) {
    return this.#api.get<Item>('items/' + encodeURIComponent(id), {language, fields});
  }

  list(request: ItemsRequest, {anonymous = false} = {}) {
    return this.#http.post<ItemList>(this.#search, request, {
      ...(anonymous ? {headers: {[SKIP_AUTH_HEADER]: '1'}} : {}),
      transferCache: false,
    });
  }
}
