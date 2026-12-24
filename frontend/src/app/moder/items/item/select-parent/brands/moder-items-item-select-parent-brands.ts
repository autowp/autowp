import type {Item} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, input, output} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {ItemFields, ItemListOptions, ItemsRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {pageNumber} from '@utils/route-param';
import {errorMessage} from 'app/grpc';
import {map} from 'rxjs';

import {chunk} from '../../../../../chunk';
import {Paginator} from '../../../../../paginator/paginator/paginator';
import {parentSearch} from '../parent-search';

@Component({
  selector: 'app-moder-items-item-select-parent-brands',
  imports: [Paginator],
  templateUrl: './moder-items-item-select-parent-brands.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemSelectParentBrands {
  readonly #route = inject(ActivatedRoute);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  protected readonly doSearch = parentSearch();

  readonly itemID = input.required<string>();
  readonly selected = output<string>();

  readonly #page = toSignal(this.#route.queryParamMap.pipe(map((params) => pageNumber(params.getAll('page')))), {
    requireSync: true,
  });

  protected readonly search = toSignal(this.#route.queryParamMap.pipe(map((params) => params.get('search'))), {
    requireSync: true,
  });

  protected readonly brandsResource = rxResource({
    // Only one select-parent tab is rendered at a time; seeds status as resolved from
    // TransferState on hydration, avoiding a loading-state blink.
    id: 'moder-select-parent-brands',
    params: () => ({itemID: this.itemID(), page: this.#page(), search: this.search()}),
    stream: ({params: {itemID, page, search}}) => {
      const trimmed = search?.trim() ?? '';

      return this.#itemsClient
        .list(
          new ItemsRequest({
            fields: new ItemFields({nameHtml: true}),
            language: this.#languageService.language,
            limit: 500,
            options: new ItemListOptions({
              isGroup: true,
              excludeSelfAndChilds: itemID,
              name: trimmed ? '%' + trimmed + '%' : undefined,
              typeId: ItemType.ITEM_TYPE_BRAND,
            }),
            page,
          }),
        )
        .pipe(
          map((response) => ({
            items: chunk<Item>(response.items ?? [], 6),
            paginator: response.paginator,
          })),
        );
    },
  });

  protected readonly errorMessage = errorMessage;
}
