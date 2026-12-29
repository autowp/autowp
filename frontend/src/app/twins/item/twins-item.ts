import type {Item} from '@grpc/models';

import {ChangeDetectionStrategy, Component, computed, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ItemHeading} from '@utils/item-header/item-heading';
import {canHavePhoto} from 'app/item/can-have-photo';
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

  protected readonly canHavePhoto = computed(() => canHavePhoto(this.item().itemTypeId));

  protected havePhoto(item: Item) {
    return item.previewPictures?.pictures.some((slot) => !!slot.picture?.thumbMedium) ?? false;
  }
}
