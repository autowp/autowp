import type {
  CreateItemRequest,
  GetItemVehicleTypesResponse,
  Item,
  ItemID,
  ItemLanguages,
  ItemLinks,
  NewItemsResponse,
  PathRequest,
  SaveItemLanguagesRequest,
  SaveItemLanguagesResponse,
  SaveItemLinksRequest,
  SaveItemLinksResponse,
  TreeItem,
} from '@grpc/spec.pb';

import {HttpClient, httpResource} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {PathResponse} from '@grpc/spec.pb';
import {map} from 'rxjs';

import type {JsonQuery} from './json-query';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';
import {item as itemFromJson} from './picture-json';

@Service()
export class CatalogueDetailsApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #apiRoot = inject(API_ORIGIN) + '/api/v3/';
  readonly #base = this.#apiRoot + 'items/';
  createItem(request: Omit<CreateItemRequest.AsProtobufJSON, 'item'> & {item: Partial<Item.AsProtobufJSON>}) {
    return this.#http.post<ItemID.AsProtobufJSON>(this.#apiRoot + 'items', request);
  }
  updateItem(id: string, changes: Partial<Item.AsProtobufJSON>, previousVehicleTypeIds: string[] = []) {
    return this.#http.patch(this.#base + encodeURIComponent(id), changes, {params: {previousVehicleTypeIds}});
  }
  getPath(request: PathRequest) {
    return this.#http
      .post<PathResponse.AsProtobufJSON>(this.#apiRoot + 'categories/paths/resolve', request.toProtobufJSON(), {
        transferCache: false,
      })
      .pipe(
        map(
          (response) =>
            new PathResponse({
              path: (response.path ?? []).map((entry) => ({
                ...entry,
                item: entry.item ? itemFromJson(entry.item) : undefined,
              })),
            }),
        ),
      );
  }
  newItems(id: string, language: string) {
    return this.#api.get<NewItemsResponse.AsProtobufJSON>('items/' + encodeURIComponent(id) + '/new-items', {language});
  }
  private vehicleTypesUrl(id: string) {
    return this.#base + encodeURIComponent(id) + '/vehicle-types';
  }
  vehicleTypes(id: string) {
    return this.#http.get<GetItemVehicleTypesResponse.AsProtobufJSON>(this.vehicleTypesUrl(id), {transferCache: false});
  }
  vehicleTypesResource(itemId: () => string | undefined) {
    return httpResource<GetItemVehicleTypesResponse.AsProtobufJSON>(() => {
      const id = itemId();
      return id ? {url: this.vehicleTypesUrl(id), transferCache: false} : undefined;
    });
  }
  links(options: JsonQuery) {
    return this.#api.getPublic<ItemLinks.AsProtobufJSON>('catalogue/links', {options});
  }
  saveLinks(id: string, changes: SaveItemLinksRequest.Change.AsProtobufJSON[]) {
    return this.#http.patch<SaveItemLinksResponse.AsProtobufJSON>(this.#base + encodeURIComponent(id) + '/links', {
      changes,
    });
  }
  translations(id: string) {
    return this.#api.get<ItemLanguages.AsProtobufJSON>('items/' + encodeURIComponent(id) + '/translations');
  }
  saveTranslations(id: string, changes: SaveItemLanguagesRequest.Change.AsProtobufJSON[]) {
    return this.#http.patch<SaveItemLanguagesResponse.AsProtobufJSON>(
      this.#base + encodeURIComponent(id) + '/translations',
      {changes},
    );
  }
  tree(id: string, language: string) {
    return this.#api.get<TreeItem.AsProtobufJSON>('items/' + encodeURIComponent(id) + '/tree', {language});
  }
  subscribe(id: string, subscribed: boolean) {
    return this.#http.put(this.#base + encodeURIComponent(id) + '/subscription', {subscribed});
  }
  refreshInheritance(id: string) {
    return this.#http.post(this.#base + encodeURIComponent(id) + '/inheritance-refresh', null);
  }
}
