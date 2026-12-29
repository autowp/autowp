import type {
  CreateItemRequest,
  GetItemVehicleTypesResponse,
  GetSpecificationsResponse,
  Item,
  ItemID,
  ItemLanguages,
  ItemLinks,
  NewItemsResponse,
  PathRequest,
  PathResponse,
  SaveItemLanguagesRequest,
  SaveItemLanguagesResponse,
  SaveItemLinksRequest,
  SaveItemLinksResponse,
  TreeItem,
} from '@grpc/models';

import {HttpClient, httpResource} from '@angular/common/http';
import {inject, Service} from '@angular/core';

import type {JsonQuery} from './json-query';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';
import {publicApiResource} from './public-api-resource';

@Service()
export class CatalogueDetailsApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #apiRoot = inject(API_ORIGIN) + '/api/v3/';
  readonly #base = this.#apiRoot + 'items/';
  createItem(request: Omit<CreateItemRequest, 'item'> & {item: Partial<Item>}) {
    return this.#http.post<ItemID>(this.#apiRoot + 'items', request);
  }
  updateItem(id: string, changes: Partial<Item>, previousVehicleTypeIds: string[] = []) {
    return this.#http.patch(this.#base + encodeURIComponent(id), changes, {params: {previousVehicleTypeIds}});
  }
  getPath(request: PathRequest) {
    return this.#http.post<PathResponse>(this.#apiRoot + 'categories/paths/resolve', request, {
      transferCache: false,
    });
  }
  newItems(id: string, language: string) {
    return this.#api.get<NewItemsResponse>('items/' + encodeURIComponent(id) + '/new-items', {language});
  }
  private childSpecificationsUrl(id: string) {
    return 'items/' + encodeURIComponent(id) + '/child-specifications';
  }
  specifications(id: string, language: string) {
    return this.#api.getPublic<GetSpecificationsResponse>('items/' + encodeURIComponent(id) + '/specifications', {
      language,
    });
  }
  childSpecifications(id: string, language: string) {
    return this.#api.getPublic<GetSpecificationsResponse>(this.childSpecificationsUrl(id), {language});
  }
  childSpecificationsResource(itemId: () => string | undefined, language: string) {
    return publicApiResource<GetSpecificationsResponse>(() => {
      const id = itemId();
      return id ? {url: this.childSpecificationsUrl(id), params: {language}} : undefined;
    });
  }
  private vehicleTypesUrl(id: string) {
    return this.#base + encodeURIComponent(id) + '/vehicle-types';
  }
  vehicleTypes(id: string) {
    return this.#http.get<GetItemVehicleTypesResponse>(this.vehicleTypesUrl(id), {transferCache: false});
  }
  vehicleTypesResource(itemId: () => string | undefined) {
    return httpResource<GetItemVehicleTypesResponse>(() => {
      const id = itemId();
      return id ? {url: this.vehicleTypesUrl(id), transferCache: false} : undefined;
    });
  }
  links(options: JsonQuery) {
    return this.#api.getPublic<ItemLinks>('catalogue/links', {options});
  }
  saveLinks(id: string, changes: SaveItemLinksRequest.Change[]) {
    return this.#http.patch<SaveItemLinksResponse>(this.#base + encodeURIComponent(id) + '/links', changes);
  }
  translations(id: string) {
    return this.#api.get<ItemLanguages>('items/' + encodeURIComponent(id) + '/translations');
  }
  saveTranslations(id: string, changes: SaveItemLanguagesRequest.Change[]) {
    return this.#http.patch<SaveItemLanguagesResponse>(this.#base + encodeURIComponent(id) + '/translations', changes);
  }
  tree(id: string, language: string) {
    return this.#api.get<TreeItem>('items/' + encodeURIComponent(id) + '/tree', {language});
  }
  subscribe(id: string, subscribed: boolean) {
    return this.#http.put(this.#base + encodeURIComponent(id) + '/subscription', {subscribed});
  }
  refreshInheritance(id: string) {
    return this.#http.post(this.#base + encodeURIComponent(id) + '/inheritance-refresh', null);
  }
}
