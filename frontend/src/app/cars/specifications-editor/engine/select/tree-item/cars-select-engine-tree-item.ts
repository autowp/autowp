import type {ItemParent} from '@grpc/models';

import {ChangeDetectionStrategy, Component, inject, input, linkedSignal, output} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {ItemListOptions, ItemParentType, ItemType} from '@grpc/models';
import {ItemChildren} from '@services/item-children';
import {ResourceStatus} from '@utils/resource-status/resource-status';

@Component({
  selector: 'app-cars-select-engine-tree-item',
  imports: [ResourceStatus],
  standalone: true,
  templateUrl: './cars-select-engine-tree-item.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CarsSelectEngineTreeItem {
  readonly #children = inject(ItemChildren);

  readonly item = input.required<ItemParent>();
  readonly selected = output<string>();

  protected readonly open = linkedSignal({
    source: () => this.item().itemId,
    computation: (): boolean | undefined => undefined, // First expansion starts the request.
  });
  protected readonly childsResource = rxResource({
    params: () => (this.open() !== undefined && this.item().item?.childsCount ? this.item().itemId : undefined),
    stream: ({params: id}) => this.#children.list(id, ItemListOptions.create({typeId: ItemType.ITEM_TYPE_ENGINE})),
  });

  protected readonly ItemParentType = ItemParentType;

  protected selectEngine(engineId: string) {
    this.selected.emit(engineId);
    return false;
  }

  protected toggle(): boolean {
    this.open.set(!this.open());

    return false;
  }
}
