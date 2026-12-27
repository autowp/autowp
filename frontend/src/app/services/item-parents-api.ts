import type {
  GetCataloguePathRequest,
  ItemParentLanguage,
  ItemParentsRequest,
  UpdateItemParentResponse,
} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {GetCataloguePathResponse, ItemParent, ItemParents} from '@grpc/spec.pb';
import {map} from 'rxjs';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';
import * as models from './picture-json';

export type ParentChanges = Partial<Pick<ItemParent.AsProtobufJSON, 'catname' | 'type'>> & {
  translations?: Pick<ItemParentLanguage.AsProtobufJSON, 'language' | 'name'>[];
};

function parentsPath(itemId: string) {
  return 'items/' + encodeURIComponent(itemId) + '/parents';
}

function parentPath(itemId: string, parentId: string) {
  return parentsPath(itemId) + '/' + encodeURIComponent(parentId);
}

@Service()
export class ItemParentsApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3/';

  getItemParents(request: ItemParentsRequest) {
    return this.#http
      .post<ItemParents.AsProtobufJSON>(this.#base + 'item-parents/search', request.toProtobufJSON(), {
        transferCache: false,
      })
      .pipe(map((value) => new ItemParents(models.itemParents(value))));
  }

  getCataloguePath(request: GetCataloguePathRequest) {
    return this.#http
      .post<GetCataloguePathResponse.AsProtobufJSON>(this.#base + 'catalogue/paths/resolve', request.toProtobufJSON(), {
        transferCache: false,
      })
      .pipe(
        map(
          (value) =>
            new GetCataloguePathResponse({
              brand: value.brand ? models.item(value.brand) : undefined,
              path: (value.path ?? []).map(models.itemParent),
            }),
        ),
      );
  }

  getItemParent(itemId: string, parentId: string, language: string) {
    const names = {nameHtml: true, nameText: true};
    return this.#api
      .get<ItemParent.AsProtobufJSON>(parentPath(itemId, parentId), {language, fields: {item: names, parent: names}})
      .pipe(map((value) => new ItemParent(models.itemParent(value))));
  }

  createItemParent(itemId: string, parentId: string) {
    return this.#http.post(this.#base + parentsPath(itemId), {parentId});
  }

  updateItemParent(itemId: string, parentId: string, changes: ParentChanges, previous: ParentChanges) {
    return this.#http
      .patch<UpdateItemParentResponse.AsProtobufJSON>(this.#base + parentPath(itemId, parentId), {
        itemParent: changes,
        previous: {itemId, parentId, ...previous},
        updateMask: Object.keys(changes).join(','),
      })
      .pipe(
        map(({itemParent}) => {
          if (!itemParent) throw new Error('Missing saved parent relation');
          return new ItemParent(models.itemParent(itemParent));
        }),
      );
  }

  deleteParent(itemId: string, parentId: string) {
    return this.#http.delete(this.#base + parentPath(itemId, parentId));
  }
}
