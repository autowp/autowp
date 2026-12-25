import type {ItemListOptions} from '@grpc/spec.pb';

import {inject, Service} from '@angular/core';
import {ItemFields, ItemParentFields, ItemParentListOptions, ItemParentsRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {EMPTY, expand, map, toArray} from 'rxjs';

@Service()
export class ItemChildren {
  readonly #items = inject(ItemsClient);
  readonly #language = inject(LanguageService);

  page(parentId: string, number: number, filter?: ItemListOptions) {
    return this.#items.getItemParents(
      new ItemParentsRequest({
        fields: new ItemParentFields({item: new ItemFields({childsCount: true, nameHtml: true})}),
        language: this.#language.language,
        limit: 500,
        options: new ItemParentListOptions({item: filter, parentId}),
        order: ItemParentsRequest.Order.AUTO,
        page: number,
      }),
    );
  }

  list(parentId: string, filter?: ItemListOptions) {
    return this.page(parentId, 1, filter).pipe(
      expand(({paginator}) =>
        paginator && paginator.current < paginator.pageCount
          ? this.page(parentId, paginator.current + 1, filter)
          : EMPTY,
      ),
      toArray(),
      map((pages) => pages.flatMap((response) => response.items ?? [])),
    );
  }
}
