import type {Item} from '@grpc/models';
import type {Observable} from 'rxjs';

import {computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {ItemFields, ItemListOptions, ItemsRequest, ItemType} from '@grpc/models';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {isNotFoundError, notFoundError} from 'app/api-error';
import {map, of, switchMap} from 'rxjs';

export function createCatalogueBrand(
  section:
    'cars' | 'concepts' | 'cutaway' | 'engines' | 'mixed' | 'mixed-gallery' | 'mixed-picture' | 'mosts' | 'recent',
  perspective?: string,
) {
  const route = inject(ActivatedRoute);
  const notFound = inject(NotFoundService);
  const itemsApi = inject(ItemsApi);
  const languageService = inject(LanguageService);
  const catname = toSignal(route.paramMap.pipe(map((params) => params.get('brand'))), {
    requireSync: true,
  });

  const nameOnly = section === 'cars' || section === 'concepts' || section === 'engines';
  const prefix = 'catalogue-' + section + '-brand-' + (perspective ? perspective + '-' : '');
  // Keep each brand's SSR data separate during navigation before hydration finishes.
  const brandResource = rxResource({
    id: prefix + (catname() ?? ''),
    params: () => catname(),
    stream: ({params: name}): Observable<Item> => {
      if (!name) {
        return notFoundError();
      }
      return itemsApi
        .list(
          ItemsRequest.create({
            fields: ItemFields.create({
              nameHtml: true,
              nameOnly: nameOnly || section === 'recent',
              nameText: !nameOnly,
            }),
            language: languageService.language,
            limit: 1,
            skipPaginator: true,
            options: ItemListOptions.create({
              catname: name,
              typeId: ItemType.ITEM_TYPE_BRAND,
            }),
          }),
        )
        .pipe(
          switchMap((response) => {
            const first = response.items[0];
            if (!first) {
              return notFoundError();
            }
            return of(first);
          }),
        );
    },
  });

  effect(() => {
    if (isNotFoundError(brandResource.error())) notFound.report();
  });
  const brandData = computed(() => (brandResource.hasValue() ? brandResource.value() : undefined));
  return {brandData, brandResource, catname};
}
