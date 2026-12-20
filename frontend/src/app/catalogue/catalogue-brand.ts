import type {Signal} from '@angular/core';
import type {Item} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {ItemFields, ItemListOptions, ItemsRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {isNotFoundError, notFoundError} from 'app/grpc';
import {map, of, switchMap} from 'rxjs';

export function createCatalogueBrand(
  section: 'cars' | 'concepts' | 'engines' | 'mixed' | 'mixed-gallery' | 'mixed-picture' | 'mosts' | 'recent',
  perspective?: string,
  identity?: Signal<null | string>,
) {
  const route = inject(ActivatedRoute);
  const notFound = inject(NotFoundService);
  const itemsClient = inject(ItemsClient);
  const languageService = inject(LanguageService);
  const catname = toSignal(route.paramMap.pipe(map((params) => params.get('brand'))), {
    requireSync: true,
  });

  const nameOnly = section === 'cars' || section === 'concepts' || section === 'engines';
  const prefix = 'catalogue-' + section + '-brand-' + (perspective ? perspective + '-' : '');
  // Keep each brand's SSR data separate during navigation before hydration finishes.
  const brandResource = rxResource({
    id: prefix + (catname() ?? ''),
    params: () => ({name: catname(), picture: identity?.()}),
    stream: ({params: {name, picture}}): Observable<Item> => {
      if (!name || (identity && !picture)) {
        return notFoundError();
      }
      return itemsClient
        .list(
          new ItemsRequest({
            fields: new ItemFields({
              nameHtml: true,
              nameOnly: nameOnly || section === 'recent',
              nameText: !nameOnly,
            }),
            language: languageService.language,
            limit: 1,
            options: new ItemListOptions({
              catname: name,
            }),
          }),
        )
        .pipe(
          switchMap((response) => {
            const first = response.items?.[0];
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
