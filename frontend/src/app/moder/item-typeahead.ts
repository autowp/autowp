import type {Item} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject} from '@angular/core';
import {ItemFields, ItemListOptions, ItemsRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {catchError, debounceTime, EMPTY, map, of, switchMap} from 'rxjs';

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
        });
        const options = new ItemListOptions();
        if (trimmed.startsWith('#')) {
          options.id = trimmed.substring(1);
        } else {
          options.name = '%' + trimmed + '%';
        }
        params.options = options;

        return itemsClient.list(params).pipe(
          catchError((err: unknown) => {
            toastService.handleError(err);
            return EMPTY;
          }),
          map((response) => response.items ?? []),
        );
      }),
    );
}
