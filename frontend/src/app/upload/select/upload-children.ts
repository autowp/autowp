import type {ItemListOptions} from '@grpc/spec.pb';

import {inject, Service} from '@angular/core';
import {ItemFields, ItemParentFields, ItemParentListOptions, ItemParentsRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {EMPTY, expand, map, toArray} from 'rxjs';

@Service()
export class UploadChildren {
  readonly #items = inject(ItemsClient);
  readonly #language = inject(LanguageService);

  list(parentId: string, filter?: ItemListOptions) {
    const page = (number: number) =>
      this.#items.getItemParents(
        new ItemParentsRequest({
          fields: new ItemParentFields({item: new ItemFields({childsCount: true, nameHtml: true})}),
          language: this.#language.language,
          limit: 500,
          options: new ItemParentListOptions({item: filter, parentId}),
          order: ItemParentsRequest.Order.AUTO,
          page: number,
        }),
      );

    return page(1).pipe(
      expand(({paginator}) =>
        paginator && paginator.current < paginator.pageCount ? page(paginator.current + 1) : EMPTY,
      ),
      toArray(),
      map((pages) => pages.flatMap((response) => response.items ?? [])),
    );
  }
}
