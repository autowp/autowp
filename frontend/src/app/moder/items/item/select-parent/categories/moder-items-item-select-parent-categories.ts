import {ChangeDetectionStrategy, Component, inject, input, output} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {ItemFields, ItemListOptions, ItemParentsRequest, ItemsRequest, ItemType} from '@grpc/models';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {pageNumber} from '@utils/route-param';
import {errorMessage} from 'app/api-error';
import {map} from 'rxjs';

import {Paginator} from '../../../../../paginator/paginator/paginator';
import {ModerItemsItemSelectParentTreeItem} from '../tree-item/moder-items-item-select-parent-tree-item';

@Component({
  selector: 'app-moder-items-item-select-parent-categories',
  imports: [ModerItemsItemSelectParentTreeItem, Paginator],
  templateUrl: './moder-items-item-select-parent-categories.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemSelectParentCategories {
  readonly #route = inject(ActivatedRoute);
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);

  readonly selected = output<string>();

  readonly itemTypeID = input.required<ItemType>();
  readonly itemID = input.required<string>();

  readonly #page = toSignal(this.#route.queryParamMap.pipe(map((params) => pageNumber(params.getAll('page')))), {
    requireSync: true,
  });

  protected readonly categoriesResource = rxResource({
    // Only one select-parent tab is rendered at a time; seeds status as resolved from
    // TransferState on hydration, avoiding a loading-state blink.
    id: 'moder-select-parent-categories',
    params: () => ({page: this.#page(), type: this.itemTypeID(), id: this.itemID()}),
    stream: ({params: {page, type, id}}) =>
      this.#itemsApi.list(
        ItemsRequest.create({
          fields: ItemFields.create({childGroupsFor: type, childGroupsExclude: id, childsCount: true, nameHtml: true}),
          language: this.#languageService.language,
          limit: 100,
          options: ItemListOptions.create({
            isGroup: true,
            excludeSelfAndChilds: id,
            noParent: true,
            typeId: ItemType.ITEM_TYPE_CATEGORY,
          }),
          page,
        }),
      ),
  });

  protected readonly ItemParentsRequest = ItemParentsRequest;
  protected readonly errorMessage = errorMessage;

  protected onSelect(itemID: string) {
    this.selected.emit(itemID);
    return false;
  }
}
