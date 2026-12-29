import type {Item} from '@grpc/models';

import {ChangeDetectionStrategy, Component, inject, input, output} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemsRequest,
  ItemType,
} from '@grpc/models';
import {ItemParentsApi} from '@services/item-parents-api';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {map, of, tap} from 'rxjs';

import {chunk} from '../../../../../chunk';
import {Paginator} from '../../../../../paginator/paginator/paginator';
import {ToastsService} from '../../../../../toasts/toasts.service';
import {parentSearch} from '../parent-search';
import {ModerItemsItemSelectParentTreeItem} from '../tree-item/moder-items-item-select-parent-tree-item';

@Component({
  selector: 'app-moder-items-item-select-parent-catalogue',
  imports: [ResourceStatus, RouterLink, Paginator, ModerItemsItemSelectParentTreeItem],
  templateUrl: './moder-items-item-select-parent-catalogue.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemSelectParentCatalogue {
  readonly #route = inject(ActivatedRoute);
  readonly #toastService = inject(ToastsService);
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);
  protected readonly doSearch = parentSearch();

  readonly selected = output<string>();

  readonly itemID = input.required<string>();

  readonly itemTypeID = input.required<ItemType>();
  protected readonly query = toSignal(this.#route.queryParamMap, {requireSync: true});
  protected readonly catalogueBrandsResource = rxResource({
    params: () =>
      this.query().get('brand_id')
        ? null
        : {
            id: this.itemID(),
            itemTypeID: this.itemTypeID(),
            search: this.query().get('search')?.trim() ?? '',
            page: pageNumber(this.query().getAll('page')),
          },
    stream: ({params}) =>
      params === null
        ? of(undefined)
        : this.#itemsApi
            .list(
              ItemsRequest.create({
                fields: ItemFields.create({nameHtml: true}),
                language: this.#languageService.language,
                limit: 500,
                options: ItemListOptions.create({
                  child: ItemParentListOptions.create({
                    item: ItemListOptions.create({
                      isGroup: true,
                      excludeSelfAndChilds: params.id,
                      typeId: params.itemTypeID || undefined,
                    }),
                  }),
                  name: params.search ? '%' + params.search + '%' : undefined,
                  typeId: ItemType.ITEM_TYPE_BRAND,
                }),
                order: ItemsRequest.Order.NAME,
                page: params.page,
              }),
            )
            .pipe(
              tap({
                error: (error: unknown) => {
                  this.#toastService.handleError(error);
                },
              }),
              map((response) => ({brands: chunk<Item>(response.items, 6), paginator: response.paginator})),
            ),
  });

  protected readonly catalogueItemsResource = rxResource({
    params: () => {
      const brandID = this.query().get('brand_id');
      return brandID
        ? {
            brandID,
            id: this.itemID(),
            itemTypeID: this.itemTypeID(),
            page: pageNumber(this.query().getAll('page')),
          }
        : null;
    },
    stream: ({params}) =>
      params === null
        ? of(undefined)
        : this.#parentsApi.getItemParents(
            ItemParentsRequest.create({
              fields: ItemParentFields.create({
                item: ItemFields.create({
                  childsCount: true,
                  childGroupsFor: params.itemTypeID,
                  childGroupsExclude: params.id,
                  nameHtml: true,
                }),
              }),
              language: this.#languageService.language,
              limit: 100,
              options: ItemParentListOptions.create({
                item: ItemListOptions.create({
                  isGroup: true,
                  excludeSelfAndChilds: params.id,
                  typeId: params.itemTypeID || undefined,
                }),
                parentId: params.brandID,
              }),
              order: ItemParentsRequest.Order.AUTO,
              page: params.page,
            }),
          ),
  });

  protected readonly ItemParentsRequest = ItemParentsRequest;

  protected onSelect(itemID: string) {
    this.selected.emit(itemID);
    return false;
  }
}
