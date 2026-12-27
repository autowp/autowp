import type {
  GetItemVehicleTypesResponse,
  ItemLanguages,
  ItemLinks,
  SaveItemLanguagesRequest,
  SaveItemLanguagesResponse,
  SaveItemLinksRequest,
  SaveItemLinksResponse,
  TreeItem,
} from '@grpc/spec.pb';

import {HttpClient, httpResource} from '@angular/common/http';
import {inject, Service} from '@angular/core';

import type {JsonQuery} from './json-query';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';

@Service()
export class CatalogueDetailsApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3/items/';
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
  deleteParent(itemId: string, parentId: string) {
    return this.#http.delete(this.#base + encodeURIComponent(itemId) + '/parents/' + encodeURIComponent(parentId));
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
