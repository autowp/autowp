import type {Item} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {shareReplay} from 'rxjs';

// Not autoProvided/root-scoped: provided by CarsAttrsChangeLog so its cache lives only
// for that page visit, shared by every CarsAttrsChangeLogRow underneath it - the change
// log commonly lists many rows for the same item (e.g. filtered to one item_id), and each row
// resourcing its own item fetch independently would otherwise refetch that same item N times.
@Service({autoProvided: false})
export class CarsAttrsChangeLogItemCacheService {
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);

  readonly #cache = new Map<string, Observable<Item>>();

  getItem$(id: string): Observable<Item> {
    let o$ = this.#cache.get(id);
    if (!o$) {
      o$ = this.#itemsApi
        .item({fields: {nameHtml: true}, id, language: this.#languageService.language})
        .pipe(shareReplay({bufferSize: 1, refCount: false}));
      this.#cache.set(id, o$);
    }

    return o$;
  }
}
