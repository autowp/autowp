import type {TreeItem} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ItemParentType} from '@grpc/spec.pb';

@Component({
  selector: 'app-moder-items-item-tree',
  imports: [RouterLink],
  templateUrl: './moder-items-item-tree.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemTree {
  readonly item = input.required<TreeItem.AsProtobufJSON>();

  protected readonly tuning = ItemParentType[ItemParentType.ITEM_TYPE_TUNING];
  protected readonly design = ItemParentType[ItemParentType.ITEM_TYPE_DESIGN];
  protected readonly sport = ItemParentType[ItemParentType.ITEM_TYPE_SPORT];
}
