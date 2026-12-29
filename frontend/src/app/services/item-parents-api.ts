import type {
  GetCataloguePathRequest,
  GetCataloguePathResponse,
  ItemParent,
  ItemParentLanguage,
  ItemParents,
  ItemParentsRequest,
  UpdateItemParentResponse,
} from '@grpc/models';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {textRevision} from '@utils/text-revision';
import {map} from 'rxjs';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';

export type ParentChanges = Partial<Pick<ItemParent, 'catname' | 'type'>> & {
  translations?: Pick<ItemParentLanguage, 'language' | 'name'>[];
};

export async function parentRevisionParams(previous: ParentChanges) {
  const values: [string, string][] = [];
  if (previous.type !== undefined) values.push(['type', previous.type]);
  if (previous.catname !== undefined) values.push(['catname', previous.catname]);
  for (const {language, name} of previous.translations ?? []) values.push(['translations.' + language, name]);
  return Object.fromEntries(
    await Promise.all(
      values.map(async ([key, value]) => [`expectedRevisions[${key}]`, await textRevision(value)] as const),
    ),
  );
}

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
    return this.#http.post<ItemParents>(this.#base + 'item-parents/search', request, {
      transferCache: false,
    });
  }

  getCataloguePath(request: GetCataloguePathRequest) {
    return this.#http.post<GetCataloguePathResponse>(this.#base + 'catalogue/paths/resolve', request, {
      transferCache: false,
    });
  }

  getItemParent(itemId: string, parentId: string, language: string) {
    const names = {nameHtml: true, nameText: true};
    return this.#api.get<ItemParent>(parentPath(itemId, parentId), {language, fields: {item: names, parent: names}});
  }

  createItemParent(itemId: string, parentId: string) {
    return this.#http.post(this.#base + parentsPath(itemId), {parentId});
  }

  updateItemParent(itemId: string, parentId: string, changes: ParentChanges, params: Record<string, string>) {
    return this.#http
      .patch<UpdateItemParentResponse>(this.#base + parentPath(itemId, parentId), changes, {params})
      .pipe(
        map(({itemParent}) => {
          if (!itemParent) throw new Error('Missing saved parent relation');
          return itemParent;
        }),
      );
  }

  deleteParent(itemId: string, parentId: string) {
    return this.#http.delete(this.#base + parentPath(itemId, parentId));
  }
}
