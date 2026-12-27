import type {ItemParent} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {ItemParentType, ItemType} from '@grpc/spec.pb';
import {ItemParentsApi} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {loadVehicles} from '../vehicles';

@Component({
  selector: 'app-donate-vod-select-item',
  imports: [ResourceStatus, RouterLink],
  templateUrl: './donate-vod-select-item.html',
  styleUrl: './donate-vod-select-item.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DonateVodSelectItem {
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #languageService = inject(LanguageService);

  readonly itemParent = input.required<ItemParent>();
  protected readonly expanded = signal(false);

  protected readonly childsResource = rxResource({
    params: () => (this.expanded() ? this.itemParent().itemId : undefined),
    stream: ({params}) =>
      loadVehicles(this.#parentsApi, this.#languageService.language, params, ItemType.ITEM_TYPE_VEHICLE),
  });

  protected readonly ItemParentType = ItemParentType;

  protected toggleItem() {
    this.expanded.set(!this.expanded());

    return false;
  }
}
