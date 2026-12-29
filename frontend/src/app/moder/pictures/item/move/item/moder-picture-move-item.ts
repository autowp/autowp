import type {ItemParent} from '@grpc/models';

import {ChangeDetectionStrategy, Component, inject, input, linkedSignal, output} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {
  ItemFields,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemParentType,
  PictureItemType,
} from '@grpc/models';
import {ItemParentsApi} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {map, of} from 'rxjs';

import type {PictureItemMoveSelection} from '../moder-pictures-item-move';
interface ListItem {
  expanded: boolean;
  row: ItemParent;
}

@Component({
  selector: 'app-moder-picture-move-item',
  imports: [ResourceStatus],
  templateUrl: './moder-picture-move-item.html',
  styles: `
    :host {
      display: block;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPictureMoveItem {
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #languageService = inject(LanguageService);

  readonly item = input.required<ItemParent>();
  protected readonly row = linkedSignal<ListItem>(() => ({expanded: false, row: this.item()}));

  readonly selected = output<PictureItemMoveSelection>();

  protected readonly childsResource = rxResource({
    params: () => (this.row().expanded ? this.row().row : null),
    stream: ({params: item}) =>
      item === null
        ? of(undefined)
        : this.#parentsApi
            .getItemParents(
              ItemParentsRequest.create({
                fields: ItemParentFields.create({
                  item: ItemFields.create({
                    childsCount: true,
                    nameHtml: true,
                  }),
                }),
                language: this.#languageService.language,
                limit: 500,
                options: ItemParentListOptions.create({
                  parentId: item.itemId,
                }),
                order: ItemParentsRequest.Order.AUTO,
              }),
            )
            .pipe(map((response) => response.items)),
  });

  protected readonly PictureItemType = PictureItemType;
  protected readonly ItemParentType = ItemParentType;

  protected toggleItem() {
    this.row.update((item) => ({...item, expanded: !item.expanded}));
    return false;
  }

  protected selectItem(selection: PictureItemMoveSelection) {
    this.selected.emit(selection);
    return false;
  }
}
