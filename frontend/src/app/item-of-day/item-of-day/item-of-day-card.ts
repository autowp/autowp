import type {Item, User} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ItemType} from '@grpc/spec.pb';

import {UserLink} from '../../user/user/user-link';

@Component({
  selector: 'app-item-of-day',
  imports: [UserLink, RouterLink],
  templateUrl: './item-of-day-card.html',
  styleUrl: './item-of-day-card.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ItemOfDayCard {
  readonly item = input.required<Item | null>();
  readonly user = input<null | User.AsProtobufJSON>(null);

  protected readonly itemOfDayPictures = computed(() => {
    const item = this.item();
    if (!item) {
      return null;
    }
    const pictures = (item.itemOfDayPictures ?? []).filter((picture) => picture.thumb).slice(0, 5);
    return {
      first: pictures.slice(0, 1),
      others: pictures.slice(1),
      hasMore: item.acceptedPicturesCount > pictures.length,
    };
  });

  protected readonly ItemType = ItemType;
}
