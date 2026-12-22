import type {Item} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ItemType} from '@grpc/spec.pb';
import {ItemHeading} from '@utils/item-header/item-heading';
import {ItemLinks} from 'app/item/item-links';
import {RemarkModule} from 'ngx-remark';
@Component({
  selector: 'app-twins-item',
  imports: [ItemLinks, ItemHeading, RouterLink, RemarkModule],
  templateUrl: './twins-item.html',
  styleUrl: './twins-item.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsItem {
  readonly groupId = input.required<string>();
  readonly item = input.required<Item>();

  protected havePhoto(item: Item) {
    return item.previewPictures?.pictures?.some((slot) => !!slot.picture?.thumbMedium) ?? false;
  }

  protected canHavePhoto(item: Item) {
    return [
      ItemType.ITEM_TYPE_BRAND,
      ItemType.ITEM_TYPE_ENGINE,
      ItemType.ITEM_TYPE_FACTORY,
      ItemType.ITEM_TYPE_MUSEUM,
      ItemType.ITEM_TYPE_VEHICLE,
    ].includes(item.itemTypeId);
  }
}
