import type {Item, ItemType} from '@grpc/models';

import {ChangeDetectionStrategy, Component, computed, inject, input, output, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {
  ItemFields,
  ItemListOptions,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemParentType,
} from '@grpc/models';
import {NgbPagination} from '@ng-bootstrap/ng-bootstrap';
import {ItemParentsApi} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {ResourceStatus} from '@utils/resource-status/resource-status';

@Component({
  selector: 'app-moder-items-item-select-parent-tree-item',
  imports: [ResourceStatus, NgbPagination],
  templateUrl: './moder-items-item-select-parent-tree-item.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemSelectParentTreeItem {
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #languageService = inject(LanguageService);

  readonly itemTypeID = input.required<ItemType>();
  readonly item = input.required<Item>();

  readonly order = input.required<ItemParentsRequest.Order>();

  readonly disableItemID = input.required<string>();
  readonly typeID = input<ItemParentType>(ItemParentType.ITEM_TYPE_DEFAULT);
  readonly selected = output<string>();

  protected readonly open = signal(false);

  protected readonly page = signal(0);
  protected readonly pageSize = 50;
  protected readonly childsResource = rxResource({
    params: () =>
      this.page() === 0
        ? undefined
        : {
            page: this.page(),
            id: this.item().id,
            type: this.itemTypeID(),
            exclude: this.disableItemID(),
            order: this.order(),
          },
    stream: ({params}) =>
      this.#parentsApi.getItemParents(
        ItemParentsRequest.create({
          fields: ItemParentFields.create({
            item: ItemFields.create({
              childsCount: true,
              nameHtml: true,
              childGroupsFor: params.type,
              childGroupsExclude: params.exclude,
            }),
          }),
          language: this.#languageService.language,
          options: ItemParentListOptions.create({
            item: ItemListOptions.create({
              isGroup: true,
              parentTypesOf: params.type,
              excludeSelfAndChilds: params.exclude,
            }),
            parentId: params.id,
          }),
          limit: this.pageSize,
          page: params.page,
          order: params.order,
        }),
      ),
  });

  protected readonly isDisabled = computed(() => this.item().id === this.disableItemID());

  protected readonly ItemParentType = ItemParentType;
  protected readonly ItemParentsRequest = ItemParentsRequest;

  protected onSelect(itemID: string) {
    this.selected.emit(itemID);
  }

  protected toggle(): void {
    if (this.page() === 0) this.page.set(1);
    this.open.set(!this.open());
  }
}
