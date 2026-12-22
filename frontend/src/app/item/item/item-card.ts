import type {Item} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ItemType} from '@grpc/spec.pb';
import {ItemHeading} from '@utils/item-header/item-heading';
import {ItemLinks} from 'app/item/item-links';
import {RemarkModule} from 'ngx-remark';

@Component({
  selector: 'app-item',
  imports: [ItemLinks, ItemHeading, RouterLink, RemarkModule],
  templateUrl: './item-card.html',
  styleUrl: './item-card.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ItemCard {
  readonly item = input.required<Item>();

  readonly disableTitle = input(false);
  readonly disableDescription = input(false);

  protected readonly ItemType = ItemType;

  protected havePhoto(item: Item) {
    return (
      item.previewPictures?.pictures?.some(({picture}) => !!(picture?.thumbMedium ?? picture?.thumbLarge)) ?? false
    );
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

  protected thumbnailColClass() {
    if ((this.item().previewPictures?.pictures ?? []).length === 3) {
      return 'col-sm-4';
    }

    return 'col-6 col-lg-3';
  }
}
