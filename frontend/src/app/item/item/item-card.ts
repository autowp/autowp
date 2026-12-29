import type {Item} from '@grpc/models';

import {ChangeDetectionStrategy, Component, computed, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ItemType} from '@grpc/models';
import {ItemHeading} from '@utils/item-header/item-heading';
import {canHavePhoto} from 'app/item/can-have-photo';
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
    return item.previewPictures?.pictures.some(({picture}) => !!(picture?.thumbMedium ?? picture?.thumbLarge)) ?? false;
  }

  protected readonly canHavePhoto = computed(() => canHavePhoto(this.item().itemTypeId));

  protected thumbnailColClass() {
    if ((this.item().previewPictures?.pictures ?? []).length === 3) {
      return 'col-sm-4';
    }

    return 'col-6 col-lg-3';
  }
}
