import type {MostsItems, MostsItemsRequest, MostsMenu} from '@grpc/models';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {JsonApi} from '@services/json-api';
import {shareReplay} from 'rxjs';

@Service()
export class MostsService {
  readonly #jsonApi = inject(JsonApi);

  readonly #menus$ = new Map<string, Observable<MostsMenu>>();

  public getItems(query: Omit<MostsItemsRequest, 'brandId'> & {brandId: string | undefined}) {
    return this.#jsonApi.get<MostsItems>('vehicle-rankings/items', query);
  }

  public getMenu$(brandID: string | undefined): Observable<MostsMenu> {
    const key = brandID ?? '';

    const cached$ = this.#menus$.get(key);
    if (cached$) {
      return cached$;
    }

    const o$ = this.#jsonApi
      .getPublic<MostsMenu>('vehicle-rankings/menu', {brandId: brandID})
      .pipe(shareReplay({bufferSize: 1, refCount: false}));

    this.#menus$.set(key, o$);

    return o$;
  }
}
