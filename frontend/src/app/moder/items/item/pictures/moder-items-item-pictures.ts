import type {Item} from '@grpc/models';

import {ChangeDetectionStrategy, Component, computed, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {
  DfDistanceRequest,
  ItemListOptions,
  ItemType,
  PictureFields,
  PictureItemListOptions,
  PictureItemsRequest,
  PictureListOptions,
  PicturesRequest,
} from '@grpc/models';
import {LanguageService} from '@services/language';
import {PicturesApi} from '@services/pictures-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {map} from 'rxjs';

import {chunkBy} from '../../../../chunk';
import {Thumbnail} from '../../../../thumbnail/thumbnail/thumbnail';
@Component({
  selector: 'app-moder-items-item-pictures',
  imports: [ResourceStatus, RouterLink, Thumbnail],
  templateUrl: './moder-items-item-pictures.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemPictures {
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);

  readonly item = input.required<Item>();

  protected readonly canUseTurboGroupCreator = computed(() =>
    ([ItemType.ITEM_TYPE_ENGINE, ItemType.ITEM_TYPE_VEHICLE] as ItemType[]).includes(this.item().itemTypeId),
  );

  protected readonly picturesChunksResource = rxResource({
    params: () => this.item(),
    stream: ({params: item}) =>
      this.#picturesApi
        .getPictures(
          PicturesRequest.create({
            fields: PictureFields.create({
              commentsCount: true,
              dfDistance: DfDistanceRequest.create({limit: 1}),
              moderVote: true,
              nameHtml: true,
              nameText: true,
              pictureItem: PictureItemsRequest.create({
                options: PictureItemListOptions.create({
                  item: ItemListOptions.create({typeIds: [ItemType.ITEM_TYPE_VEHICLE, ItemType.ITEM_TYPE_BRAND]}),
                }),
              }),
              thumbMedium: true,
              views: true,
              votes: true,
            }),
            language: this.#languageService.language,
            limit: 500,
            options: PictureListOptions.create({
              pictureItem: PictureItemListOptions.create({itemId: item.id}),
            }),
            order: PicturesRequest.Order.ORDER_STATUS,
          }),
        )
        .pipe(map((response) => chunkBy(response.items, 6))),
  });
}
