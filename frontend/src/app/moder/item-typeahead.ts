import type {Item} from '@grpc/models';
import type {Observable} from 'rxjs';

import {inject} from '@angular/core';
import {ItemFields, ItemListOptions, ItemsRequest} from '@grpc/models';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {catchError, debounceTime, map, of, switchMap} from 'rxjs';

import {ToastsService} from '../toasts/toasts.service';

export function createItemTypeahead() {
  const itemsApi = inject(ItemsApi);
  const languageService = inject(LanguageService);
  const toastService = inject(ToastsService);
  return (text$: Observable<string>): Observable<Item[]> =>
    text$.pipe(
      debounceTime(200),
      switchMap((query) => {
        const trimmed = query.trim();
        if (trimmed === '') {
          return of([] as Item[]);
        }

        const params = ItemsRequest.create({
          fields: ItemFields.create({nameHtml: true, nameText: true}),
          language: languageService.language,
          limit: 10,
          skipPaginator: true,
        });
        const options = ItemListOptions.create();
        if (trimmed.startsWith('#')) {
          const id = trimmed.slice(1);
          if (!/^[1-9]\d{0,18}$/u.test(id) || BigInt(id) > 9223372036854775807n) return of([]);
          options.id = id;
        } else {
          options.name = '%' + trimmed + '%';
        }
        params.options = options;

        return itemsApi.list(params).pipe(
          map((response) => response.items),
          catchError((err: unknown) => {
            toastService.handleError(err);
            return of([]);
          }),
        );
      }),
    );
}
