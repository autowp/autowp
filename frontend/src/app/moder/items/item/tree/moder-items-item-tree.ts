import type {TreeItem} from '@grpc/models';

import {ChangeDetectionStrategy, Component, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ItemParentType} from '@grpc/models';

@Component({
  selector: 'app-moder-items-item-tree',
  imports: [RouterLink],
  templateUrl: './moder-items-item-tree.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemTree {
  readonly item = input.required<TreeItem>();

  protected readonly tuning = ItemParentType.ITEM_TYPE_TUNING;
  protected readonly design = ItemParentType.ITEM_TYPE_DESIGN;
  protected readonly sport = ItemParentType.ITEM_TYPE_SPORT;
}
