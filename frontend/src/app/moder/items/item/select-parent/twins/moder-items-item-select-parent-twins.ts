import type {Item} from '@grpc/models';

import {ChangeDetectionStrategy, Component, inject, input, output} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemsRequest,
  ItemType,
} from '@grpc/models';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {pageNumber} from '@utils/route-param';
import {errorMessage} from 'app/api-error';
import {map, of} from 'rxjs';

import {chunk} from '../../../../../chunk';
import {Paginator} from '../../../../../paginator/paginator/paginator';
import {ModerItemsItemSelectParentTreeItem} from '../tree-item/moder-items-item-select-parent-tree-item';

@Component({
  selector: 'app-moder-items-item-select-parent-twins',
  imports: [RouterLink, Paginator, ModerItemsItemSelectParentTreeItem],
  templateUrl: './moder-items-item-select-parent-twins.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemSelectParentTwins {
  readonly #route = inject(ActivatedRoute);
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);

  readonly selected = output<string>();

  readonly itemTypeID = input.required<ItemType>();
  readonly itemID = input.required<string>();

  protected readonly brandID = toSignal(this.#route.queryParamMap.pipe(map((params) => params.get('brand_id'))), {
    requireSync: true,
  });

  protected readonly page = toSignal(
    this.#route.queryParamMap.pipe(map((params) => pageNumber(params.getAll('page')))),
    {requireSync: true},
  );

  protected readonly twinsBrandsResource = rxResource({
    // Only one select-parent tab is rendered at a time; seeds status as resolved from
    // TransferState on hydration, avoiding a loading-state blink. Suffixed with `page` read once
    // at construction time - a static id would let a second instance of this component, created
    // by navigating away and back with a different `?page=` before Angular's whenStable() ever
    // resolves, match TransferState's still-present entry from the first page and seed itself
    // with the wrong data.
    id: `moder-select-parent-twins-brands-${this.page()}`,
    params: () => ({brandID: this.brandID(), page: this.page()}),
    stream: ({params: {brandID, page}}) => {
      if (brandID) {
        return of(null);
      }
      return this.#itemsApi
        .list(
          ItemsRequest.create({
            fields: ItemFields.create({nameHtml: true}),
            language: this.#languageService.language,
            limit: 500,
            options: ItemListOptions.create({
              descendant: ItemParentCacheListOptions.create({
                itemParentByItemId: ItemParentListOptions.create({
                  parent: ItemListOptions.create({
                    typeId: ItemType.ITEM_TYPE_TWINS,
                  }),
                }),
              }),
              typeId: ItemType.ITEM_TYPE_BRAND,
            }),
            order: ItemsRequest.Order.NAME,
            page,
          }),
        )
        .pipe(
          map((response) => ({
            brands: chunk<Item>(response.items, 6),
            paginator: response.paginator,
          })),
        );
    },
  });

  protected readonly twinsResource = rxResource({
    // Only one select-parent tab is rendered at a time; seeds status as resolved from
    // TransferState on hydration, avoiding a loading-state blink. Suffixed with brandID/page read
    // once at construction time - see the identical note on twinsBrandsResource above.
    id: `moder-select-parent-twins-${this.brandID() ?? ''}-${this.page()}`,
    params: () => ({id: this.itemID(), type: this.itemTypeID(), brandID: this.brandID(), page: this.page()}),
    stream: ({params: {id, type, brandID, page}}) => {
      if (!brandID) {
        return of(null);
      }
      return this.#itemsApi.list(
        ItemsRequest.create({
          fields: ItemFields.create({nameHtml: true, childsCount: true, childGroupsFor: type, childGroupsExclude: id}),
          language: this.#languageService.language,
          limit: 100,
          options: ItemListOptions.create({
            isGroup: true,
            excludeSelfAndChilds: id,
            descendant: ItemParentCacheListOptions.create({
              itemParentByItemId: ItemParentListOptions.create({
                parentId: brandID,
              }),
            }),
            typeId: ItemType.ITEM_TYPE_TWINS,
          }),
          order: ItemsRequest.Order.NAME,
          page,
        }),
      );
    },
  });

  protected readonly ItemParentsRequest = ItemParentsRequest;
  protected readonly errorMessage = errorMessage;

  protected onSelect(itemID: string) {
    this.selected.emit(itemID);
    return false;
  }
}
