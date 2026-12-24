import type {Item} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject} from '@angular/core';
import {ItemFields, ItemListOptions, ItemsRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {catchError, debounceTime, map, of, switchMap} from 'rxjs';

import {ToastsService} from '../toasts/toasts.service';

export function createItemTypeahead() {
  const itemsClient = inject(ItemsClient);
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

        const params = new ItemsRequest({
          fields: new ItemFields({nameHtml: true, nameText: true}),
          language: languageService.language,
          limit: 10,
          skipPaginator: true,
        });
        const options = new ItemListOptions();
        if (trimmed.startsWith('#')) {
          const id = trimmed.slice(1);
          if (!/^[1-9]\d{0,18}$/u.test(id) || BigInt(id) > 9223372036854775807n) return of([]);
          options.id = id;
        } else {
          options.name = '%' + trimmed + '%';
        }
        params.options = options;

        return itemsClient.list(params).pipe(
          map((response) => response.items ?? []),
          catchError((err: unknown) => {
            toastService.handleError(err);
            return of([]);
          }),
        );
      }),
    );
}
