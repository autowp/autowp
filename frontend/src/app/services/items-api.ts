import type {ItemFields, ItemRequest, ItemsRequest} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {Item, ItemList} from '@grpc/spec.pb';
import {map} from 'rxjs';

import {API_ORIGIN} from './api-origin';
import {SKIP_AUTH_HEADER} from './api.service';
import {JsonApi} from './json-api';
import * as models from './picture-json';

type ScalarItemFields = {
  [
    K in keyof ItemFields.AsProtobufJSON as ItemFields.AsProtobufJSON[K] extends boolean | number | string ? K : never
  ]?: ItemFields.AsProtobufJSON[K];
};

@Service()
export class ItemsApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #search = inject(API_ORIGIN) + '/api/v3/items/search';

  item({id, language, fields}: Pick<ItemRequest.AsProtobufJSON, 'id' | 'language'> & {fields?: ScalarItemFields}) {
    return this.#api
      .get<Item.AsProtobufJSON>('items/' + encodeURIComponent(id), {language, fields})
      .pipe(map((value) => new Item(models.item(value))));
  }

  list(request: ItemsRequest, {anonymous = false} = {}) {
    return this.#http
      .post<ItemList.AsProtobufJSON>(this.#search, request.toProtobufJSON(), {
        ...(anonymous ? {headers: {[SKIP_AUTH_HEADER]: '1'}} : {}),
        transferCache: false,
      })
      .pipe(
        map(
          (value) =>
            new ItemList({
              items: (value.items ?? []).map(models.item),
              paginator: value.paginator ?? undefined,
            }),
        ),
      );
  }
}
